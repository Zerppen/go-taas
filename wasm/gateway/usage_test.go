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

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Usage extraction keeps the gross prompt count and reports cache hits as a
// subset. Billing subtracts that subset at pricing time, so the gateway and
// the provider proxy must emit the same shape.
func TestExtractUsageKeepsGrossPromptForNestedCacheHits(t *testing.T) {
	usage, ok := extractUsage(`{"usage":{"prompt_tokens":2006,"completion_tokens":300,` +
		`"prompt_tokens_details":{"cached_tokens":1920}}}`)

	require.True(t, ok)
	assert.Equal(t, int64(2006), usage.prompt)
	assert.Equal(t, int64(1920), usage.cached)
	assert.Equal(t, int64(300), usage.completion)
}

func TestExtractUsageKeepsGrossPromptForTopLevelCacheHits(t *testing.T) {
	usage, ok := extractUsage(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"cached_tokens":4}}`)

	require.True(t, ok)
	assert.Equal(t, int64(10), usage.prompt)
	assert.Equal(t, int64(4), usage.cached)
	assert.Equal(t, int64(5), usage.completion)
}

// OpenAI-compatible engines include reasoning in completion_tokens. The
// gateway splits them so billing's completion+reasoning terms charge each
// generated token once.
func TestExtractUsageSplitsReasoningOutOfCompletion(t *testing.T) {
	usage, ok := extractUsage(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"reasoning_tokens":2}}`)

	require.True(t, ok)
	assert.Equal(t, int64(3), usage.completion)
	assert.Equal(t, int64(2), usage.reasoning)
}

func TestExtractUsageClampsOversizedReasoningToCompletion(t *testing.T) {
	usage, ok := extractUsage(`{"usage":{"prompt_tokens":10,"completion_tokens":2,"reasoning_tokens":9}}`)

	require.True(t, ok)
	assert.Equal(t, int64(0), usage.completion)
	assert.Equal(t, int64(2), usage.reasoning)
}

// The output cap must apply to every accepted spelling and to requests that
// omit the field entirely; otherwise a caller can simply not send max_tokens.
func TestClampMaxTokensCoversMissingAndModernFields(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		cap      int64
		wantBody string
		changed  bool
	}{
		{
			name:     "missing field gets a cap",
			body:     `{"model":"m"}`,
			cap:      512,
			wantBody: `{"max_tokens":512,"model":"m"}`,
			changed:  true,
		},
		{
			name:     "empty object gets a cap",
			body:     `{}`,
			cap:      64,
			wantBody: `{"max_tokens":64}`,
			changed:  true,
		},
		{
			name:     "modern field is clamped",
			body:     `{"model":"m","max_completion_tokens":4000}`,
			cap:      512,
			wantBody: `{"model":"m","max_completion_tokens":512}`,
			changed:  true,
		},
		{
			name:     "both fields are clamped",
			body:     `{"max_tokens":4000,"max_completion_tokens":3000}`,
			cap:      512,
			wantBody: `{"max_tokens":512,"max_completion_tokens":512}`,
			changed:  true,
		},
		{
			name:     "nested text is not the top-level field",
			body:     `{"model":"m","messages":[{"role":"user","content":"\"max_tokens\":99999"}],"max_tokens":4000}`,
			cap:      512,
			wantBody: `{"model":"m","messages":[{"role":"user","content":"\"max_tokens\":99999"}],"max_tokens":512}`,
			changed:  true,
		},
		{
			name:     "within cap is untouched",
			body:     `{"model":"m","max_tokens":100}`,
			cap:      512,
			wantBody: `{"model":"m","max_tokens":100}`,
			changed:  false,
		},
	}
	for _, tc := range cases {
		got, changed, ok := clampMaxTokens(tc.body, tc.cap)
		require.True(t, ok, tc.name)
		assert.Equal(t, tc.changed, changed, tc.name)
		assert.Equal(t, tc.wantBody, got, tc.name)
	}
}

func TestRequestIdentityReadsBothOutputFields(t *testing.T) {
	model, maxTokens, ok := requestIdentity(`{"model":"m","max_completion_tokens":2048}`)
	require.True(t, ok)
	assert.Equal(t, "m", model)
	assert.EqualValues(t, 2048, maxTokens)

	_, maxTokens, ok = requestIdentity(`{"model":"m","max_tokens":100,"max_completion_tokens":200}`)
	require.True(t, ok)
	assert.EqualValues(t, 200, maxTokens)
}
