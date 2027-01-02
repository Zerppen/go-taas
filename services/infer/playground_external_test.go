package infer

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/services/model"
)

// fakeExternalProxy records the external proxy call (feature #48, AD14).
type fakeExternalProxy struct {
	resp       []byte
	err        error
	calls      int
	gotModelID string
	gotOrg     string
	gotKeyID   string
	gotBody    []byte
}

func (f *fakeExternalProxy) ProxyExternalChat(_ context.Context, modelID, orgID, apiKeyID string, body []byte) ([]byte, error) {
	f.calls++
	f.gotModelID, f.gotOrg, f.gotKeyID, f.gotBody = modelID, orgID, apiKeyID, body
	return f.resp, f.err
}

// acceptingKeyVerifier stands in for the auth module's key check and
// returns the key identity the metering event must carry.
type acceptingKeyVerifier struct {
	keyID string
	err   error
	calls int
	model string
}

func (v *acceptingKeyVerifier) VerifyPlaygroundKey(_ context.Context, _ string, model, _ string) (string, error) {
	v.calls++
	v.model = model
	if v.err != nil {
		return "", v.err
	}
	return v.keyID, nil
}

// TestPlaygroundModelExternal covers AC9/AC10 at the unit level: the
// external branch delegates to the injected proxy, maps the OpenAI response
// and passes the catalog model id, org and the verified api key id through.
func TestPlaygroundModelExternal(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)

	id := uuid.NewString()
	require.NoError(t, db.Create(&model.Model{
		ID: id, Name: "ext-model", External: true, Published: true,
		ProviderID: "prov-1", UpstreamModelID: "gpt-4o",
	}).Error)

	proxy := &fakeExternalProxy{resp: []byte(`{"choices":[{"message":{"content":"hi there"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)}
	svc.SetExternalModelProxy(proxy)
	verifier := &acceptingKeyVerifier{keyID: "key-verified"}
	svc.SetPlaygroundKeyVerifier(verifier)

	resp, err := svc.PlaygroundModel(orgContext("org-a"), &inferv1.PlaygroundModelRequest{
		ModelId: id, ApiKey: "sk-caller", Prompt: "hello", Temperature: 0.5, MaxTokens: 32,
	})
	require.NoError(t, err)
	assert.Equal(t, "hi there", resp.GetCompletion())
	assert.EqualValues(t, 3, resp.GetPromptTokens())
	assert.EqualValues(t, 2, resp.GetCompletionTokens())
	assert.Equal(t, id, proxy.gotModelID)
	assert.Equal(t, "org-a", proxy.gotOrg)
	assert.Equal(t, "key-verified", proxy.gotKeyID,
		"the metered key id must come from the verified key, not the request field")
	assert.Equal(t, "ext-model", verifier.model)
	assert.Equal(t, 1, verifier.calls)

	var body map[string]any
	require.NoError(t, json.Unmarshal(proxy.gotBody, &body))
	messages, _ := body["messages"].([]any)
	require.Len(t, messages, 1)
	assert.Equal(t, "hello", messages[0].(map[string]any)["content"])

	// A proxy failure passes through unchanged (the resolver's fail-closed
	// code).
	proxy.err = apierrors.New(apierrors.CodeProviderDisabled)
	_, err = svc.PlaygroundModel(orgContext("org-a"), &inferv1.PlaygroundModelRequest{
		ModelId: id, ApiKey: "sk-caller", Prompt: "hello",
	})
	require.Error(t, err)
	assert.Equal(t, apierrors.CodeProviderDisabled, apierrors.CodeOf(err))
}

// TestPlaygroundModelExternalRejectsKeyIDMismatch verifies that a caller
// cannot select one key identity while presenting another key's plaintext:
// the audit/metering trail must name the key that actually authorized the
// call.
func TestPlaygroundModelExternalRejectsKeyIDMismatch(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	id := uuid.NewString()
	require.NoError(t, db.Create(&model.Model{
		ID: id, Name: "ext-model", External: true, Published: true,
		ProviderID: "prov-1", UpstreamModelID: "gpt-4o",
	}).Error)

	proxy := &fakeExternalProxy{resp: []byte(`{"choices":[{"message":{"content":"hi"}}]}`)}
	svc.SetExternalModelProxy(proxy)
	svc.SetPlaygroundKeyVerifier(&acceptingKeyVerifier{keyID: "key-verified"})

	_, err := svc.PlaygroundModel(orgContext("org-a"), &inferv1.PlaygroundModelRequest{
		ModelId: id, ApiKeyId: "key-selected", ApiKey: "sk-caller", Prompt: "hello",
	})
	require.Error(t, err)
	assert.Equal(t, apierrors.CodeAPIKeyNotFound, apierrors.CodeOf(err))
	assert.Zero(t, proxy.calls, "a mismatched key must not reach the provider")
}

// TestPlaygroundModelExternalRequiresCallerKey covers the AC19 gap: an
// external trial must be attributable to the caller's key. Without a key
// the metering event has no api_key_id and the metering/billing consumers
// drop it, so the call must fail before any upstream request.
func TestPlaygroundModelExternalRequiresCallerKey(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)

	id := uuid.NewString()
	require.NoError(t, db.Create(&model.Model{
		ID: id, Name: "ext-model", External: true, Published: true,
		ProviderID: "prov-1", UpstreamModelID: "gpt-4o",
	}).Error)

	proxy := &fakeExternalProxy{resp: []byte(`{"choices":[{"message":{"content":"hi"}}]}`)}
	svc.SetExternalModelProxy(proxy)
	verifier := &acceptingKeyVerifier{keyID: "key-1"}
	svc.SetPlaygroundKeyVerifier(verifier)

	// A missing key is rejected before the upstream call and before any
	// metering event could be emitted with an empty key id.
	_, err := svc.PlaygroundModel(orgContext("org-a"), &inferv1.PlaygroundModelRequest{
		ModelId: id, Prompt: "hello",
	})
	require.Error(t, err)
	assert.Equal(t, apierrors.CodePlaygroundKeyMissing, apierrors.CodeOf(err))
	assert.Zero(t, proxy.calls)
	assert.Zero(t, verifier.calls)

	// A rejected key is also stopped before the upstream call.
	verifier.err = apierrors.New(apierrors.CodeAPIKeyInvalid)
	_, err = svc.PlaygroundModel(orgContext("org-a"), &inferv1.PlaygroundModelRequest{
		ModelId: id, ApiKey: "sk-bogus", Prompt: "hello",
	})
	require.Error(t, err)
	assert.Equal(t, apierrors.CodeAPIKeyInvalid, apierrors.CodeOf(err))
	assert.Zero(t, proxy.calls)
}

// TestPlaygroundModelExternalUnwiredFailsClosed asserts an external model
// with no proxy wired fails closed.
func TestPlaygroundModelExternalUnwiredFailsClosed(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	id := uuid.NewString()
	require.NoError(t, db.Create(&model.Model{
		ID: id, Name: "ext-2", External: true, Published: true, ProviderID: "p",
	}).Error)

	_, err := svc.PlaygroundModel(orgContext("org-a"), &inferv1.PlaygroundModelRequest{ModelId: id, Prompt: "hello"})
	require.Error(t, err)
	assert.Equal(t, apierrors.CodeInferServiceNotFound, apierrors.CodeOf(err))
}

// TestParseChatCompletion covers the best-effort response parsing.
func TestParseChatCompletion(t *testing.T) {
	completion, pt, ct := parseChatCompletion([]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":5,"completion_tokens":7}}`))
	assert.Equal(t, "ok", completion)
	assert.EqualValues(t, 5, pt)
	assert.EqualValues(t, 7, ct)

	completion, pt, ct = parseChatCompletion([]byte("not-json"))
	assert.Empty(t, completion)
	assert.Zero(t, pt)
	assert.Zero(t, ct)
}
