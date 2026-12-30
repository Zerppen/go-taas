package registry

import (
	"context"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseProgressBytes(t *testing.T) {
	cases := []struct {
		value, unit string
		want        int64
	}{
		{"29.2", "MiB", 30618419},
		{"1.0", "GiB", 1073741824},
		{"512", "KiB", 524288},
		{"42", "b", 42},
	}
	for _, tc := range cases {
		t.Run(tc.value+tc.unit, func(t *testing.T) {
			assert.Equal(t, tc.want, parseProgressBytes(tc.value, tc.unit))
		})
	}
}

func TestSkopeoProgressParser(t *testing.T) {
	var reports [][2]int64
	parser := newSkopeoProgress(8*1024*1024, func(done, total int64) {
		reports = append(reports, [2]int64{done, total})
	})
	stream := "Getting image source signatures\r" +
		"\x1b[1A\x1b[JCopying blob baa9 [==>-----] 1.0MiB / 4.0MiB\r" +
		"\x1b[1A\x1b[JCopying blob baa9 [========] 4.0MiB / 4.0MiB\r" +
		"\x1b[1A\x1b[JCopying blob baa9 done\r" +
		"\x1b[1A\x1b[JCopying blob 0974 [==>-----] 2.0MiB / 4.0MiB\r" +
		"\x1b[2A\x1b[JCopying blob 0974 [========] 4.0MiB / 4.0MiB\r"
	_, _ = parser.Write([]byte(stream))
	require.NotEmpty(t, reports)
	last := reports[len(reports)-1]
	assert.EqualValues(t, 8*1024*1024, last[0])
	assert.EqualValues(t, 8*1024*1024, last[1])

	parser.finish()
	last = reports[len(reports)-1]
	assert.EqualValues(t, 8*1024*1024, last[0])
	assert.EqualValues(t, 8*1024*1024, last[1])
}

func TestSkopeoProgressCommandUsesPseudoTerminal(t *testing.T) {
	args := skopeoProgressCommand([]string{"copy", "docker://src", "docker://dst"})
	require.Len(t, args, 5)
	assert.Equal(t, "/dev/null", args[4])
	assert.Contains(t, args[3], "stty cols 200")
	assert.Contains(t, args[3], "'copy'")
}

func TestImportWithProgressReports(t *testing.T) {
	rawManifest := []byte(`{"layers":[{"size":4194304},{"size":4194304}]}`)
	var progressCalls [][2]int64
	imp := &SkopeoImporter{
		Runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
			assert.Equal(t, "skopeo", name)
			require.NotEmpty(t, args)
			assert.Equal(t, "inspect", args[0])
			return rawManifest, nil
		},
		ProgressRunner: func(_ context.Context, name string, _ []string, stdout io.Writer) error {
			assert.Equal(t, "script", name)
			_, _ = stdout.Write([]byte("Copying blob baa9 [==] 1.0MiB / 4.0MiB\r" +
				"Copying blob 0974 [==] 2.0MiB / 4.0MiB\r"))
			return nil
		},
	}
	err := imp.ImportWithProgress(context.Background(), "src:1", nil, "dst:1", nil, func(done, total int64) {
		progressCalls = append(progressCalls, [2]int64{done, total})
	})
	require.NoError(t, err)
	require.NotEmpty(t, progressCalls)
	assert.EqualValues(t, 0, progressCalls[0][0])
	assert.EqualValues(t, 8*1024*1024, progressCalls[0][1])
	last := progressCalls[len(progressCalls)-1]
	assert.EqualValues(t, 8*1024*1024, last[0])
	assert.EqualValues(t, 8*1024*1024, last[1])
}
