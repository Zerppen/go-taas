package infer

import (
	"context"
	"strings"

	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
)

// minCompareModels / maxCompareModels bound the model count of a
// comparison (feature #35, AD2).
const (
	minCompareModels = 2
	maxCompareModels = 5
)

// CompareCostEstimator prices one comparison result in integer cents.
// The implementation lives outside the infer module (the billing module
// owns price entries); nil means the result carries no cost rather than
// inventing one.
type CompareCostEstimator interface {
	EstimatePromptCost(ctx context.Context, modelID string, promptTokens, completionTokens int64) (int64, error)
}

// CompareModels runs the same prompt against multiple models and returns
// per-model completion, latency, token usage, and cost in a single call
// (feature #35, AC1). Each model goes through the real PlaygroundModel
// path (AD3): the caller's plaintext key is verified, the call is metered
// and it appears in usage and request logs. A model that cannot serve
// carries an error marker instead of failing the whole comparison.
func (s *Service) CompareModels(ctx context.Context, req *inferv1.CompareModelsRequest) (*inferv1.CompareModelsResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	// The compare RPC is gated by the caller's org role (feature #35,
	// §3.3): a non-member user session receives 10036.
	if err := s.requireMemberRole(ctx, orgID); err != nil {
		return nil, err
	}
	modelIDs := req.GetModelIds()
	if len(modelIDs) < minCompareModels || len(modelIDs) > maxCompareModels {
		return nil, apierrors.New(apierrors.CodeMeteringRangeInvalid)
	}
	prompt := strings.TrimSpace(req.GetPrompt())
	if prompt == "" {
		return nil, apierrors.New(apierrors.CodeInferServiceNotFound)
	}

	modelRepo, err := s.modelRepository()
	if err != nil {
		return nil, err
	}

	// Resolve and authorize every model before touching the key, so a bad
	// model id keeps its specific code even when the caller forgot the key.
	type compareTarget struct{ id, name string }
	targets := make([]compareTarget, 0, len(modelIDs))
	for _, modelID := range modelIDs {
		modelID = strings.TrimSpace(modelID)
		if modelID == "" {
			return nil, apierrors.New(apierrors.CodeModelNotFound)
		}
		m, err := modelRepo.GetModel(ctx, modelID)
		if err != nil {
			return nil, err
		}
		authorized, err := modelRepo.IsModelAuthorized(ctx, modelID, orgID)
		if err != nil {
			return nil, err
		}
		if !authorized {
			return nil, apierrors.New(apierrors.CodeModelUnauthorized)
		}
		targets = append(targets, compareTarget{id: modelID, name: m.Name})
	}

	// Keys are stored hashed, so the caller must present the plaintext key
	// it wants to spend. Verify it once before any inference call so an
	// invalid key fails the whole comparison rather than appearing as a
	// provider error on every pane.
	apiKey := strings.TrimSpace(req.GetApiKey())
	if apiKey == "" {
		return nil, apierrors.Newf(apierrors.CodePlaygroundKeyMissing,
			"playground: send the API key with the request; keys are stored hashed and cannot be read back")
	}
	if s.playgroundKeyVerifier == nil {
		return nil, apierrors.Newf(apierrors.CodePlaygroundKeyMissing,
			"playground: API key verification is not configured")
	}
	verifiedKeyID, err := s.playgroundKeyVerifier.VerifyPlaygroundKey(ctx, apiKey, "", orgID)
	if err != nil {
		return nil, err
	}
	if req.GetApiKeyId() != "" && req.GetApiKeyId() != verifiedKeyID {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyNotFound,
			"playground: the pasted API key does not match the selected key")
	}

	results := make([]*inferv1.CompareModelResult, 0, len(targets))
	for _, target := range targets {
		result := &inferv1.CompareModelResult{ModelId: target.id, ModelName: target.name}
		resp, playErr := s.PlaygroundModel(ctx, &inferv1.PlaygroundModelRequest{
			ModelId: target.id,
			Prompt:  prompt,
			ApiKey:  apiKey,
		})
		if playErr != nil {
			result.Error = compareErrorMessage(playErr)
			results = append(results, result)
			continue
		}
		result.Completion = resp.GetCompletion()
		result.LatencyMs = resp.GetLatencyMs()
		result.InputTokens = resp.GetPromptTokens()
		result.OutputTokens = resp.GetCompletionTokens()
		if s.compareCost != nil {
			if cost, costErr := s.compareCost.EstimatePromptCost(ctx, target.id,
				resp.GetPromptTokens(), resp.GetCompletionTokens()); costErr == nil {
				result.Cost = cost
			}
		}
		results = append(results, result)
	}

	return &inferv1.CompareModelsResponse{
		Response: okResponse(),
		Results:  results,
	}, nil
}

// compareErrorMessage maps an inference failure to the per-pane marker.
// The "no ready service" case keeps the wording the comparison surfaces
// have always shown; other failures carry their client-safe message.
func compareErrorMessage(err error) string {
	switch apierrors.CodeOf(err) {
	case apierrors.CodeInferServiceNotFound, apierrors.CodeInferServiceStateInvalid:
		return "no ready inference service"
	default:
		return apierrors.MessageOf(err)
	}
}
