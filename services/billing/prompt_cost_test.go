package billing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEstimatePromptCost verifies the comparison price seam: it uses the
// model's default-card rate, falls back to a card rate when only specific
// cards are priced, and returns zero rather than inventing a price.
func TestEstimatePromptCost(t *testing.T) {
	svc := newBillingTestService(t)
	repo, err := svc.repository()
	require.NoError(t, err)
	ctx := context.Background()

	_, err = repo.UpsertPrice(ctx, &PriceEntry{
		ModelID: "model-default", AcceleratorType: defaultCardType,
		InputPricePerMillion: 10, OutputPricePerMillion: 20,
		Currency: "USD", EffectiveFrom: 0, TiersJSON: []byte("[]"),
	})
	require.NoError(t, err)
	_, err = repo.UpsertPrice(ctx, &PriceEntry{
		ModelID: "model-card-only", AcceleratorType: "A800",
		InputPricePerMillion: 1, OutputPricePerMillion: 2,
		Currency: "USD", EffectiveFrom: 0, TiersJSON: []byte("[]"),
	})
	require.NoError(t, err)

	// 1M input at 10 + 0.5M output at 20 = 20 currency units = 2000 cents.
	cost, err := svc.EstimatePromptCost(ctx, "model-default", 1_000_000, 500_000)
	require.NoError(t, err)
	assert.Equal(t, int64(2000), cost)

	// No default-card cell: fall back to the most expensive card cell.
	cost, err = svc.EstimatePromptCost(ctx, "model-card-only", 1_000_000, 500_000)
	require.NoError(t, err)
	assert.Equal(t, int64(200), cost)

	// An unpriceable model carries no cost rather than a made-up one.
	cost, err = svc.EstimatePromptCost(ctx, "model-unpriced", 1_000_000, 500_000)
	require.NoError(t, err)
	assert.Zero(t, cost)
}
