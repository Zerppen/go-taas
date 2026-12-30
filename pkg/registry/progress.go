package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// ProgressRunner runs a command and streams its combined output to stdout.
// It is the seam tests use to exercise the progress parser without a real
// skopeo process. The default implementation joins stdout and stderr.
type ProgressRunner func(ctx context.Context, name string, args []string, stdout io.Writer) error

// DefaultProgressRunner runs the command with stdout and stderr joined.
func DefaultProgressRunner(ctx context.Context, name string, args []string, stdout io.Writer) error {
	//nolint:gosec // name is the local skopeo/script binary chosen by the caller.
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stdout
	return cmd.Run()
}

// sourceManifest is the subset of an OCI/Docker manifest the import progress
// needs. A multi-arch image is an index; the selected platform's manifest is
// inspected separately.
type sourceManifest struct {
	Layers []struct {
		Size int64 `json:"size"`
	} `json:"layers"`
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
		} `json:"platform"`
	} `json:"manifests"`
}

// sourceTotalBytes sums the compressed layer sizes in the source manifest.
// It returns 0 when the manifest is unavailable; the progress parser then
// derives the denominator from the blob bars as they arrive.
func (s *SkopeoImporter) sourceTotalBytes(ctx context.Context, srcRef string, srcCreds *Credentials) int64 {
	runner := s.Runner
	if runner == nil {
		runner = DefaultCommandRunner
	}
	args := []string{"inspect", "--raw"}
	if srcCreds != nil && srcCreds.Username != "" {
		args = append(args, "--creds", srcCreds.Username+":"+srcCreds.Password)
	}
	args = append(args, "docker://"+srcRef)
	raw, err := runner(ctx, "skopeo", args...)
	if err != nil {
		return 0
	}
	total, digest := manifestLayerBytes(raw)
	if total > 0 {
		return total
	}
	if digest == "" {
		return 0
	}
	// Index: resolve the manifest for this host and inspect it. A source
	// that is already a single manifest needs no second request.
	host, repo, _, err := ParseReference(srcRef)
	if err != nil {
		return 0
	}
	digestRef := repo
	if host != "" {
		digestRef = host + "/" + repo
	}
	args = []string{"inspect", "--raw"}
	if srcCreds != nil && srcCreds.Username != "" {
		args = append(args, "--creds", srcCreds.Username+":"+srcCreds.Password)
	}
	args = append(args, "docker://"+digestRef+"@"+digest)
	raw, err = runner(ctx, "skopeo", args...)
	if err != nil {
		return 0
	}
	total, _ = manifestLayerBytes(raw)
	return total
}

// manifestLayerBytes returns the sum of one manifest's layer sizes, or the
// digest of the platform manifest when the payload is an index.
func manifestLayerBytes(raw []byte) (int64, string) {
	var manifest sourceManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return 0, ""
	}
	var total int64
	for _, layer := range manifest.Layers {
		if layer.Size > 0 {
			total += layer.Size
		}
	}
	if total > 0 {
		return total, ""
	}
	if len(manifest.Manifests) == 0 {
		return 0, ""
	}
	for _, entry := range manifest.Manifests {
		if entry.Platform.OS == runtime.GOOS && entry.Platform.Architecture == runtime.GOARCH {
			return 0, entry.Digest
		}
	}
	return 0, manifest.Manifests[0].Digest
}

// skopeoProgress parses skopeo's terminal progress bars into source bytes.
// The bars identify the blob being copied and the bytes copied so far, so
// summing the maximum seen per blob gives an overall percentage even when
// several layers copy in parallel.
type skopeoProgress struct {
	mu            sync.Mutex
	manifestTotal int64
	done          map[string]int64
	totals        map[string]int64
	pending       []byte
	report        func(done, total int64)
	lastDone      int64
	lastTotal     int64
	emitted       bool
}

var (
	blobProgressRE = regexp.MustCompile(`Copying blob ([0-9a-f]+) \[[^\]]*\]\s*([0-9.]+)\s*([A-Za-z]+)\s*/\s*([0-9.]+)\s*([A-Za-z]+)`)
	blobDoneRE     = regexp.MustCompile(`Copying blob ([0-9a-f]+) done`)
)

func newSkopeoProgress(total int64, report func(done, total int64)) *skopeoProgress {
	return &skopeoProgress{
		manifestTotal: total,
		done:          map[string]int64{},
		totals:        map[string]int64{},
		report:        report,
	}
}

// Write consumes a chunk of skopeo's output and reports the aggregate byte
// progress. It never returns an error: progress output must not fail a copy.
func (p *skopeoProgress) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending = append(p.pending, b...)
	last := -1
	for i, c := range p.pending {
		if c == '\r' || c == '\n' {
			last = i
		}
	}
	if last >= 0 {
		p.consume(p.pending[:last+1])
		p.pending = append([]byte(nil), p.pending[last+1:]...)
	}
	p.emitLocked()
	return len(b), nil
}

func (p *skopeoProgress) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.pending) > 0 {
		p.consume(p.pending)
		p.pending = nil
	}
	// A successful copy is complete even if the last bar was not parsed.
	total := p.totalLocked()
	if total > 0 {
		p.lastDone = total
		p.lastTotal = total
		p.emitted = true
		if p.report != nil {
			p.report(total, total)
		}
	}
}

func (p *skopeoProgress) consume(buf []byte) {
	for _, line := range splitProgressLines(buf) {
		if m := blobProgressRE.FindStringSubmatch(line); len(m) == 5+1 {
			digest := m[1]
			done := parseProgressBytes(m[2], m[3])
			total := parseProgressBytes(m[4], m[5])
			if done > p.done[digest] {
				p.done[digest] = done
			}
			if total > p.totals[digest] {
				p.totals[digest] = total
			}
			continue
		}
		if m := blobDoneRE.FindStringSubmatch(line); len(m) == 2 {
			digest := m[1]
			if total := p.totals[digest]; total > 0 {
				p.done[digest] = total
			}
		}
	}
}

func splitProgressLines(buf []byte) []string {
	raw := strings.FieldsFunc(string(buf), func(r rune) bool { return r == '\r' || r == '\n' })
	return raw
}

func parseProgressBytes(value, unit string) int64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return 0
	}
	var multiplier float64
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "b":
		multiplier = 1
	case "kib":
		multiplier = 1024
	case "mib":
		multiplier = 1024 * 1024
	case "gib":
		multiplier = 1024 * 1024 * 1024
	case "tib":
		multiplier = 1024 * 1024 * 1024 * 1024
	case "kb":
		multiplier = 1000
	case "mb":
		multiplier = 1000 * 1000
	case "gb":
		multiplier = 1000 * 1000 * 1000
	case "tb":
		multiplier = 1000 * 1000 * 1000 * 1000
	default:
		return 0
	}
	return int64(f * multiplier)
}

func (p *skopeoProgress) totalLocked() int64 {
	var total int64
	for _, size := range p.totals {
		total += size
	}
	if p.manifestTotal > total {
		total = p.manifestTotal
	}
	return total
}

func (p *skopeoProgress) emitLocked() {
	var done int64
	for digest, total := range p.totals {
		if p.done[digest] > total {
			done += total
		} else {
			done += p.done[digest]
		}
	}
	total := p.totalLocked()
	if total > 0 && done > total {
		done = total
	}
	if p.emitted && done == p.lastDone && total == p.lastTotal {
		return
	}
	p.lastDone, p.lastTotal, p.emitted = done, total, true
	if p.report != nil {
		p.report(done, total)
	}
}

// shellJoin quotes arguments for the shell command `script -c` runs. Reflect
// values are passed as separate arguments, so no argument is interpreted as
// an option.
func shellJoin(args []string) string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", `'"'"'`)+"'")
	}
	return strings.Join(quoted, " ")
}

// skopeoProgressCommand wraps the skopeo copy in a pseudo-terminal so the
// CLI renders its per-blob progress bars. Without a TTY skopeo prints only
// one line and then goes silent for the whole multi-gigabyte transfer.
func skopeoProgressCommand(copyArgs []string) []string {
	command := "stty cols 200 rows 50; exec skopeo " + shellJoin(copyArgs)
	return []string{"-q", "-e", "-c", command, "/dev/null"}
}

// tailString keeps the diagnostic tail of a long progress stream for an
// error message instead of storing every bar rendered during the copy.
func tailString(raw string, max int) string {
	raw = strings.TrimSpace(raw)
	if len(raw) <= max {
		return raw
	}
	return raw[len(raw)-max:]
}

func shellAvailable() bool {
	_, err := exec.LookPath("script")
	return err == nil
}

// progressError formats a failed copy with the last output line(s).
func progressError(srcRef, dstRef string, err error, captured []byte) error {
	return fmt.Errorf("registry: skopeo copy %s -> %s failed: %w: %s",
		srcRef, dstRef, err, tailString(string(captured), 2048))
}
