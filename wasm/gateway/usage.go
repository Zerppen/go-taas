// Copyright 2025 The go-taas Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

// The metering half of the plugin's contract.
//
// Usage comes from the engine's own `usage` object, never from a gateway
// tokenizer (architecture Section 3.4): a gateway that tokenizes on its own
// is affected by chat templates, tool-call framing and multimodal input, so
// its count drifts from what the engine actually computed. The gateway's job
// is to *find* the number and forward it.

import "strings"

// tokenUsage is the four-class breakdown the ledger prices separately.
type tokenUsage struct {
	prompt     int64
	completion int64
	cached     int64
	reasoning  int64
}

// empty reports whether nothing was measured.
func (u tokenUsage) empty() bool {
	return u.prompt == 0 && u.completion == 0 && u.cached == 0 && u.reasoning == 0
}

// usageReport is one request's completed measurement.
type usageReport struct {
	requestID      string
	organizationID string
	keyID          string
	ownerUserID    string
	projectID      string
	model          string
	usage          tokenUsage
	status         string
	errMessage     string
	completedAt    int64
	latencyMs      int64
	ttftMs         int64
	generationMs   int64
}

// extractUsage pulls the engine's usage out of a response body.
//
// Two shapes matter:
//
//   - a non-streaming JSON response, where `usage` is a top-level member;
//   - a streaming (SSE) response, which is a sequence of `data:` lines and
//     is not JSON at all.
//
// For the streaming case the final chunk carries `usage` (vLLM emits it on
// the last chunk before `[DONE]`), so scanning for the last balanced object
// reaches it. Some engines send usage in a separate final event; both land in
// the same place.
func extractUsage(body string) (tokenUsage, bool) {
	root, ok := lastJSONObject(body)
	if !ok {
		return tokenUsage{}, false
	}
	node := root.get("usage")
	if node == nil || node.kind != jsonObject {
		return tokenUsage{}, false
	}
	u := tokenUsage{
		prompt:     node.intOr("prompt_tokens"),
		completion: node.intOr("completion_tokens"),
		cached:     node.intOr("cached_tokens"),
		reasoning:  node.intOr("reasoning_tokens"),
	}
	if node.get("cached_tokens") == nil {
		// OpenAI-compatible engines report cache hits under details.
		if details := node.get("prompt_tokens_details"); details != nil {
			u.cached = details.intOr("cached_tokens")
		}
	}
	if u.empty() {
		return tokenUsage{}, false
	}
	// OpenAI-compatible engines report reasoning inside completion tokens,
	// while billing prices completion and reasoning as separate generated
	// token classes. Split them here so the same token is never billed twice.
	if u.completion > 0 && u.reasoning > 0 {
		if u.reasoning > u.completion {
			u.reasoning = u.completion
		}
		u.completion -= u.reasoning
	}
	return u, true
}

// requestIdentity pulls the model name and the requested output cap out of a
// request body. OpenAI's current field is max_completion_tokens; older
// clients still send max_tokens. Both are recognized so neither spelling can
// bypass the platform's per-request output cap.
//
// The model names what the platform authorizes; the output field is what it
// may have to clamp. Both are read from the same parse so the request is
// walked once.
func requestIdentity(body string) (model string, maxTokens int64, ok bool) {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return "", 0, false
	}
	maxTokens = root.intOr("max_tokens")
	if alt := root.intOr("max_completion_tokens"); alt > maxTokens {
		maxTokens = alt
	}
	return root.stringOr("model"), maxTokens, true
}

// imageTokenReserve is the prompt budget charged for one image part. Image
// tokenization is model-specific, so a fixed conservative reserve is safer
// than ignoring the part.
const imageTokenReserve = 1024

// estimatePromptTokens sizes the token-rate reservation and the input cap
// from the request body. The gateway has no tokenizer (and adding one would
// drift from the engine's chat template), so it uses a conservative byte
// bound: for UTF-8 BPE tokenizers a token spans at least three bytes on
// average, so bytes/3 is at least the real count for normal prompts. Tool
// definitions, tool calls and images are counted too; ignoring them was an
// undercount for agent traffic.
//
// The estimate only ever over-charges the caller's budget, never under-charges
// it, which is the safe direction for an admission control: the engine's own
// context limit remains the authoritative prompt-size check.
func estimatePromptTokens(body string) int64 {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return 0
	}
	bytes := 0
	if prompt := root.stringOr("prompt"); prompt != "" {
		bytes += len(prompt)
	}
	if system := root.stringOr("system"); system != "" {
		bytes += len(system)
	}
	images := int64(0)
	if messages := root.get("messages"); messages != nil {
		if messages.kind == jsonArray {
			for _, message := range messages.array {
				if message.kind != jsonObject {
					continue
				}
				bytes += contentBytes(message.get("content"))
				bytes += structuredBytes(message.get("tool_calls"))
				bytes += structuredBytes(message.get("function_call"))
				images += imageParts(message.get("content"))
			}
		}
	}
	bytes += structuredBytes(root.get("tools"))
	bytes += structuredBytes(root.get("functions"))
	if bytes == 0 {
		return images * imageTokenReserve
	}
	return int64((bytes+2)/3) + images*imageTokenReserve
}

// contentBytes sums the UTF-8 bytes of message content: a plain string, or a
// multimodal array whose text parts count. Roles and type tags are framing, not
// prompt tokens, so they are deliberately excluded (the byte/3 bound already
// leaves headroom).
func contentBytes(v *jsonValue) int {
	if v == nil {
		return 0
	}
	switch v.kind {
	case jsonString:
		return len(v.str)
	case jsonArray:
		total := 0
		for _, item := range v.array {
			if item.kind == jsonObject {
				if text := item.get("text"); text != nil && text.kind == jsonString {
					total += len(text.str)
				}
				continue
			}
			total += contentBytes(item)
		}
		return total
	}
	return 0
}

// structuredBytes counts the text fields of a structured value (tools,
// tool_calls, function_call). Keys and scalar tokens are part of the prompt
// the engine sees, so they are charged as well.
func structuredBytes(v *jsonValue) int {
	if v == nil {
		return 0
	}
	switch v.kind {
	case jsonString:
		return len(v.str)
	case jsonNumber, jsonBool:
		return 4
	case jsonArray:
		total := 0
		for _, item := range v.array {
			total += structuredBytes(item)
		}
		return total
	case jsonObject:
		total := 0
		for key, item := range v.object {
			total += len(key) + 1 + structuredBytes(item)
		}
		return total
	}
	return 0
}

// imageParts counts image inputs in a message content value so a fixed
// token reserve can be added for each one.
func imageParts(v *jsonValue) int64 {
	if v == nil {
		return 0
	}
	switch v.kind {
	case jsonArray:
		total := int64(0)
		for _, item := range v.array {
			total += imageParts(item)
		}
		return total
	case jsonObject:
		if v.get("image_url") != nil {
			return 1
		}
		t := v.stringOr("type")
		if t == "image" || t == "input_image" {
			return 1
		}
	}
	return 0
}

// clampMaxTokens rewrites the requested output cap down to cap, returning the
// new body. It handles both max_tokens and max_completion_tokens; when the
// request carries neither it inserts max_tokens, so omitting the field cannot
// escape the cap.
//
// The cap is the organization's per-request output limit. Clamping rather
// than rejecting keeps a caller whose only mistake was asking for too much
// served, which is what the contract in VerifyAPIKeyResponse promises
// ("the gateway validates or clamps"). When the body cannot be rewritten
// safely, the caller is told instead of being silently ignored.
func clampMaxTokens(body string, capTokens int64) (string, bool, bool) {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return body, false, false
	}
	if capTokens <= 0 {
		return body, false, true
	}
	changed := false
	for _, field := range []string{"max_tokens", "max_completion_tokens"} {
		start, end, value, found, numeric := topLevelIntSpan(body, field)
		if !found || !numeric {
			continue
		}
		if value <= 0 || value > capTokens {
			body = body[:start] + formatInt(capTokens) + body[end:]
			changed = true
		}
	}
	if root.get("max_tokens") == nil && root.get("max_completion_tokens") == nil {
		if rewritten, ok := insertJSONInt(body, "max_tokens", capTokens); ok {
			body = rewritten
			changed = true
		}
	}
	return body, changed, true
}

// topLevelIntSpan locates a top-level numeric member. It walks the object
// instead of searching the raw text, so a string or nested object that
// happens to contain the field name cannot be rewritten by mistake.
func topLevelIntSpan(body, key string) (start, end int, value int64, found, numeric bool) {
	p := &jsonParser{src: body}
	p.skipSpace()
	if p.pos >= len(body) || body[p.pos] != '{' {
		return 0, 0, 0, false, false
	}
	p.pos++
	p.skipSpace()
	if p.pos < len(body) && body[p.pos] == '}' {
		return 0, 0, 0, false, false
	}
	for {
		p.skipSpace()
		k, ok := p.parseString()
		if !ok {
			return 0, 0, 0, false, false
		}
		p.skipSpace()
		if p.pos >= len(body) || body[p.pos] != ':' {
			return 0, 0, 0, false, false
		}
		p.pos++
		p.skipSpace()
		valStart := p.pos
		v, ok := p.parseValue()
		if !ok {
			return 0, 0, 0, false, false
		}
		valEnd := p.pos
		if k == key {
			if v.kind != jsonNumber {
				return valStart, valEnd, 0, true, false
			}
			return valStart, valEnd, int64(v.num), true, true
		}
		p.skipSpace()
		if p.pos >= len(body) {
			return 0, 0, 0, false, false
		}
		switch body[p.pos] {
		case ',':
			p.pos++
		case '}':
			return 0, 0, 0, false, false
		default:
			return 0, 0, 0, false, false
		}
	}
}

// insertJSONInt adds a member at the start of a top-level object. The body is
// already known to be valid JSON, and every other byte is preserved.
func insertJSONInt(body, key string, value int64) (string, bool) {
	i := 0
	for i < len(body) && (body[i] == ' ' || body[i] == '\t' || body[i] == '\n' || body[i] == '\r') {
		i++
	}
	if i >= len(body) || body[i] != '{' {
		return body, false
	}
	j := i + 1
	for j < len(body) && (body[j] == ' ' || body[j] == '\t' || body[j] == '\n' || body[j] == '\r') {
		j++
	}
	suffix := ","
	if j < len(body) && body[j] == '}' {
		suffix = ""
	}
	field := `"` + key + `":` + formatInt(value)
	if suffix != "" {
		field += suffix
	}
	return body[:i+1] + field + body[i+1:], true
}

// replaceJSONInt replaces the numeric value of a top-level "key" member,
// preserving every other byte of the body.
//
// Re-serializing the whole body would need a full JSON writer and would
// reorder or reformat the caller's request; a targeted byte splice leaves
// everything the engine needs intact.
func replaceJSONInt(body, key string, value int64) (string, bool) {
	start, end, _, found, numeric := topLevelIntSpan(body, key)
	if !found || !numeric {
		return body, false
	}
	return body[:start] + formatInt(value) + body[end:], true
}

// formatInt renders a non-negative int64 without strconv.
func formatInt(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// usageBody renders the /internal/gateway/usage payload.
func usageBody(rep *usageReport) []byte {
	var b strings.Builder
	b.WriteString(`{"request_id":"`)
	b.WriteString(jsonEscape(rep.requestID))
	b.WriteString(`","organization_id":"`)
	b.WriteString(jsonEscape(rep.organizationID))
	b.WriteString(`","api_key_id":"`)
	b.WriteString(jsonEscape(rep.keyID))
	b.WriteString(`","owner_user_id":"`)
	b.WriteString(jsonEscape(rep.ownerUserID))
	b.WriteString(`","project_id":"`)
	b.WriteString(jsonEscape(rep.projectID))
	b.WriteString(`","model":"`)
	b.WriteString(jsonEscape(rep.model))
	b.WriteString(`","usage":{"prompt_tokens":`)
	b.WriteString(formatInt(rep.usage.prompt))
	b.WriteString(`,"completion_tokens":`)
	b.WriteString(formatInt(rep.usage.completion))
	b.WriteString(`,"cached_tokens":`)
	b.WriteString(formatInt(rep.usage.cached))
	b.WriteString(`,"reasoning_tokens":`)
	b.WriteString(formatInt(rep.usage.reasoning))
	b.WriteString(`},"completed_at":`)
	b.WriteString(formatInt(rep.completedAt))
	b.WriteString(`,"latency_ms":`)
	b.WriteString(formatInt(rep.latencyMs))
	b.WriteString(`,"ttft_ms":`)
	b.WriteString(formatInt(rep.ttftMs))
	b.WriteString(`,"generation_ms":`)
	b.WriteString(formatInt(rep.generationMs))
	b.WriteString(`,"status":"`)
	b.WriteString(jsonEscape(rep.status))
	b.WriteString(`","error":"`)
	b.WriteString(jsonEscape(rep.errMessage))
	b.WriteString(`"}`)
	return []byte(b.String())
}

// ensureStreamUsage completes a streamed request so the engine reports its
// token usage in the final chunk.
//
// OpenAI-compatible engines emit usage on a stream only when the request asks
// with stream_options.include_usage, so a streamed body without the field gets
// it appended. An explicit `include_usage: false` is a different case: the
// caller is asking the gateway not to meter the call. Completing it would mean
// overriding the caller's contract, and honouring it would silently bill zero
// tokens. The caller is rejected instead (streamUsageDisabled), which keeps the
// choice with the caller: omit the field or set it true.
func ensureStreamUsage(body string) (string, bool) {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return body, false
	}
	if !root.boolOr("stream") {
		return body, false
	}
	if root.get("stream_options") != nil {
		return body, false
	}
	return appendStreamUsage(body)
}

// streamUsageDisabled reports whether a streamed body explicitly disabled the
// usage report. It is a rejection reason, not a rewrite: a caller who asks not
// to be metered cannot be metered by changing their request without their
// consent.
func streamUsageDisabled(body string) bool {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject || !root.boolOr("stream") {
		return false
	}
	options := root.get("stream_options")
	if options == nil || options.kind != jsonObject {
		return false
	}
	node := options.get("include_usage")
	return node != nil && node.kind == jsonBool && node.str == "false"
}

// appendStreamUsage adds stream_options to a streamed body that has none.
func appendStreamUsage(body string) (string, bool) {
	trimmed := strings.TrimRight(body, " \t\r\n")
	if len(trimmed) < 2 || trimmed[len(trimmed)-1] != '}' {
		return body, false
	}
	inner := strings.TrimRight(trimmed[:len(trimmed)-1], " \t\r\n")
	var b strings.Builder
	b.WriteString(inner)
	if !strings.HasSuffix(inner, "{") {
		b.WriteString(",")
	}
	b.WriteString(`"stream_options":{"include_usage":true}}`)
	return b.String(), true
}

// wantsStream reports whether the request asked for a streamed response.
func wantsStream(body string) bool {
	root, ok := parseJSON(body)
	if !ok || root.kind != jsonObject {
		return false
	}
	return root.boolOr("stream")
}
