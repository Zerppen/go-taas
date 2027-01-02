package infer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
)

// fakeCompareCost returns a fixed cost for a comparison pane.
type fakeCompareCost struct {
	cents int64
	err   error
}

func (f fakeCompareCost) EstimatePromptCost(context.Context, string, int64, int64) (int64, error) {
	return f.cents, f.err
}

// compareGateway is a stand-in for the data-plane inference gateway: it
// answers one OpenAI-compatible chat completion and records the bearer key.
type compareGateway struct {
	server *httptest.Server
	auth   string
}

func newCompareGateway(t *testing.T) *compareGateway {
	t.Helper()
	g := &compareGateway{}
	g.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		g.auth = r.Header.Get("Authorization")
		// Keep the response slow enough that latency_ms is non-zero.
		time.Sleep(2 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello from gateway"}}],"usage":{"prompt_tokens":11,"completion_tokens":7}}`))
	}))
	t.Cleanup(g.server.Close)
	return g
}

// TestCompareModels verifies the happy path: each model is inferred through
// the real PlaygroundModel path (the same path a single trial uses) with the
// caller's key, and the response carries the real completion, tokens,
// latency and the priced cost (feature #35, AC1/AC3).
func TestCompareModels(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	modelA := seedModel(t, db, "qwen-3b", "v1")
	modelB := seedModel(t, db, "qwen-7b", "v1")

	// Create running services for both models.
	repo, err := svc.repository()
	require.NoError(t, err)
	for _, m := range []struct{ id, name string }{{modelA, "svc-a"}, {modelB, "svc-b"}} {
		require.NoError(t, repo.Create(context.Background(), &InferenceService{
			ID:             NewServiceID(),
			OrganizationID: "org-a",
			Name:           m.name,
			ModelID:        m.id,
			ModelVersion:   "v1",
			State:          StateRunning,
			Endpoints:      []string{"http://e"},
			UpdatedAt:      time.Now(),
		}))
	}

	gateway := newCompareGateway(t)
	svc.SetGatewayResolver(fakeGatewayResolver{url: gateway.server.URL})
	svc.SetPlaygroundKeyVerifier(&acceptingKeyVerifier{keyID: "key-1"})
	svc.SetCompareCostEstimator(fakeCompareCost{cents: 9})

	resp, err := svc.CompareModels(orgContext("org-a"), &inferv1.CompareModelsRequest{
		ModelIds: []string{modelA, modelB},
		ApiKeyId: "key-1",
		ApiKey:   "sk-caller",
		Prompt:   "hello world",
	})
	require.NoError(t, err)
	require.Len(t, resp.GetResults(), 2)
	for _, r := range resp.GetResults() {
		assert.NotEmpty(t, r.GetModelId())
		assert.NotEmpty(t, r.GetModelName())
		assert.Equal(t, "hello from gateway", r.GetCompletion())
		assert.Greater(t, r.GetLatencyMs(), int64(0))
		assert.EqualValues(t, 11, r.GetInputTokens())
		assert.EqualValues(t, 7, r.GetOutputTokens())
		assert.EqualValues(t, 9, r.GetCost())
		assert.Empty(t, r.GetError())
	}
	assert.Equal(t, "Bearer sk-caller", gateway.auth,
		"the comparison must authenticate with the caller's key, not the provider's")
}

// TestCompareModelsValidation verifies the validation matrix (feature
// #35, AC2): model count, unknown model, missing/mismatched key, empty
// prompt. Model validation runs before key validation so an unknown model
// keeps its specific 10101 code.
func TestCompareModelsValidation(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	modelA := seedModel(t, db, "qwen-3b", "v1")
	modelB := seedModel(t, db, "qwen-7b", "v1")

	// Fewer than 2 models → 10404.
	_, err := svc.CompareModels(orgContext("org-a"), &inferv1.CompareModelsRequest{
		ModelIds: []string{modelA}, ApiKeyId: "key-1", Prompt: "hi",
	})
	require.Error(t, err)
	assert.EqualValues(t, apierrors.CodeMeteringRangeInvalid, apierrors.CodeOf(err))

	// More than 5 models → 10404.
	_, err = svc.CompareModels(orgContext("org-a"), &inferv1.CompareModelsRequest{
		ModelIds: []string{"a", "b", "c", "d", "e", "f"}, ApiKeyId: "key-1", Prompt: "hi",
	})
	require.Error(t, err)
	assert.EqualValues(t, apierrors.CodeMeteringRangeInvalid, apierrors.CodeOf(err))

	// Unknown model → 10101.
	_, err = svc.CompareModels(orgContext("org-a"), &inferv1.CompareModelsRequest{
		ModelIds: []string{modelA, "does-not-exist"}, ApiKeyId: "key-1", Prompt: "hi",
	})
	require.Error(t, err)
	assert.EqualValues(t, apierrors.CodeModelNotFound, apierrors.CodeOf(err))

	// The key is stored hashed: without the caller's plaintext key there
	// is nothing to verify or meter, so the request fails closed.
	_, err = svc.CompareModels(orgContext("org-a"), &inferv1.CompareModelsRequest{
		ModelIds: []string{modelA, modelB}, ApiKeyId: "key-1", Prompt: "hi",
	})
	require.Error(t, err)
	assert.EqualValues(t, apierrors.CodePlaygroundKeyMissing, apierrors.CodeOf(err))

	// A plaintext key that does not match the selected key identity is
	// refused instead of silently spending a different key.
	svc.SetPlaygroundKeyVerifier(&acceptingKeyVerifier{keyID: "key-1"})
	_, err = svc.CompareModels(orgContext("org-a"), &inferv1.CompareModelsRequest{
		ModelIds: []string{modelA, modelB}, ApiKeyId: "key-other", ApiKey: "sk-caller", Prompt: "hi",
	})
	require.Error(t, err)
	assert.EqualValues(t, apierrors.CodeAPIKeyNotFound, apierrors.CodeOf(err))

	// Empty prompt → error.
	_, err = svc.CompareModels(orgContext("org-a"), &inferv1.CompareModelsRequest{
		ModelIds: []string{modelA, modelB}, ApiKeyId: "key-1", ApiKey: "sk-caller", Prompt: "",
	})
	require.Error(t, err)
}

// TestCompareModelsNoReadyService verifies a model without a ready
// service carries an error marker rather than failing the comparison
// (feature #35, §5.5).
func TestCompareModelsNoReadyService(t *testing.T) {
	seedImageRegistry(t)
	svc, _, db := newInferTestService(t)
	modelA := seedModel(t, db, "qwen-3b", "v1")
	modelB := seedModel(t, db, "qwen-7b", "v1")

	// Only modelA has a running service.
	repo, err := svc.repository()
	require.NoError(t, err)
	require.NoError(t, repo.Create(context.Background(), &InferenceService{
		ID:             NewServiceID(),
		OrganizationID: "org-a",
		Name:           "svc-a",
		ModelID:        modelA,
		ModelVersion:   "v1",
		State:          StateRunning,
		Endpoints:      []string{"http://e"},
		UpdatedAt:      time.Now(),
	}))

	gateway := newCompareGateway(t)
	svc.SetGatewayResolver(fakeGatewayResolver{url: gateway.server.URL})
	svc.SetPlaygroundKeyVerifier(&acceptingKeyVerifier{keyID: "key-1"})

	resp, err := svc.CompareModels(orgContext("org-a"), &inferv1.CompareModelsRequest{
		ModelIds: []string{modelA, modelB}, ApiKeyId: "key-1", ApiKey: "sk-caller", Prompt: "hi",
	})
	require.NoError(t, err)
	require.Len(t, resp.GetResults(), 2)
	byID := map[string]*inferv1.CompareModelResult{}
	for _, r := range resp.GetResults() {
		byID[r.GetModelId()] = r
	}
	assert.Empty(t, byID[modelA].GetError())
	assert.Contains(t, byID[modelB].GetError(), "no ready inference service")
}
