package billing

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"

	"github.com/go-taas/go-taas/pkg/authctx"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
)

func usageAdminCtx() context.Context {
	return metadata.NewIncomingContext(context.Background(),
		metadata.Pairs("x-request-path", "/api/v1/admin/usage/overview"))
}

func usageUserCtx() context.Context {
	return metadata.NewIncomingContext(context.Background(),
		metadata.Pairs("x-request-path", "/api/v1/usage"))
}

// TestUsageOverviewRangeContract pins the one-year reporting window (the cost
// analytics page keeps its own 92-day investigation window).
func TestUsageOverviewRangeContract(t *testing.T) {
	svc := newBillingTestService(t)
	now := time.Now().Unix()
	for _, tc := range []struct {
		since, until int64
		ok           bool
	}{
		{now, now - 100, false},         // inverted
		{now - 367*24*3600, now, false}, // over a year
		{now - 366*24*3600, now, true},  // a full year fits
		{now - 90*24*3600, now, true},   // quarter
	} {
		_, err := svc.GetUsageOverview(usageAdminCtx(), &billingv1.GetUsageOverviewRequest{Since: tc.since, Until: tc.until})
		if tc.ok {
			require.NoError(t, err, "range %d..%d must be accepted", tc.since, tc.until)
		} else {
			require.Error(t, err)
			assert.Equal(t, 10404, int(apierrors.CodeOf(err)))
		}
	}
}

func TestUsageOverviewAdminOnly(t *testing.T) {
	svc := newBillingTestService(t)
	now := time.Now().Unix()
	_, err := svc.GetUsageOverview(usageUserCtx(), &billingv1.GetUsageOverviewRequest{Since: now - 3600, Until: now})
	require.Error(t, err)
	assert.Equal(t, int(apierrors.CodeForbidden), int(apierrors.CodeOf(err)))
}

func TestUsageOverviewInvalidDimension(t *testing.T) {
	svc := newBillingTestService(t)
	now := time.Now().Unix()
	_, err := svc.GetUsageOverview(usageAdminCtx(), &billingv1.GetUsageOverviewRequest{
		Since: now - 3600, Until: now, Dimension: "api_key",
	})
	require.Error(t, err)
	assert.Equal(t, 11301, int(apierrors.CodeOf(err)))
}

// TestUsageOverviewTotalsAndDistributions covers the dashboard contract:
// platform totals, request counts, and the organization/model distributions
// with cost shares.
func TestUsageOverviewTotalsAndDistributions(t *testing.T) {
	svc := newBillingTestService(t)
	db := svc.repo.db.DB(context.Background())
	now := time.Now().Unix()
	seedCostCharge(t, db, "org-a", "k1", "m1", now, 1.5, 10, 20)
	seedCostCharge(t, db, "org-a", "k2", "m2", now, 2.5, 5, 10)
	seedCostCharge(t, db, "org-b", "k3", "m1", now, 6.0, 10, 10)
	rangeReq := func(dim string) *billingv1.GetUsageOverviewRequest {
		return &billingv1.GetUsageOverviewRequest{Since: now - 3600, Until: now + 3600, Dimension: dim}
	}

	resp, err := svc.GetUsageOverview(usageAdminCtx(), rangeReq("organization"))
	require.NoError(t, err)
	require.NotNil(t, resp.Cards)
	assert.EqualValues(t, 10_000_000, resp.Cards.TotalCostMicros, "1.5+2.5+6.0 currency units")
	assert.EqualValues(t, 65, resp.Cards.TotalTokens)
	assert.EqualValues(t, 3, resp.Cards.RequestCount)
	require.Len(t, resp.Breakdown, 2)
	assert.Equal(t, "org-b", resp.Breakdown[0].DimensionValue, "sorted by cost")
	assert.EqualValues(t, 6_000_000, resp.Breakdown[0].TotalCostMicros)
	assert.EqualValues(t, 1, resp.Breakdown[0].RequestCount)
	assert.EqualValues(t, 60, resp.Breakdown[0].SharePct)
	require.NotEmpty(t, resp.Series)
	var seriesRequests int64
	for _, p := range resp.Series {
		seriesRequests += p.RequestCount
	}
	assert.EqualValues(t, 3, seriesRequests)

	// Model distribution is a different aggregation over the same records.
	resp, err = svc.GetUsageOverview(usageAdminCtx(), rangeReq("model"))
	require.NoError(t, err)
	require.Len(t, resp.Breakdown, 2)
	assert.Equal(t, "m1", resp.Breakdown[0].DimensionValue)
	assert.EqualValues(t, 7_500_000, resp.Breakdown[0].TotalCostMicros)
	assert.EqualValues(t, 2, resp.Breakdown[0].RequestCount)
	assert.EqualValues(t, 75, resp.Breakdown[0].SharePct)
}

// TestUsageOverviewOrganizationFilter pins the organization console: an
// explicit organization_id narrows totals, breakdown and trend to that tenant
// only. Without it the dashboard is the platform fleet view.
func TestUsageOverviewOrganizationFilter(t *testing.T) {
	svc := newBillingTestService(t)
	db := svc.repo.db.DB(context.Background())
	now := time.Now().Unix()
	seedCostCharge(t, db, "org-a", "k1", "m1", now, 1.5, 10, 20)
	seedCostCharge(t, db, "org-a", "k2", "m2", now, 2.5, 5, 10)
	seedCostCharge(t, db, "org-b", "k3", "m1", now, 6.0, 10, 10)

	resp, err := svc.GetUsageOverview(usageAdminCtx(), &billingv1.GetUsageOverviewRequest{
		Since:          now - 3600,
		Until:          now + 3600,
		Dimension:      "organization",
		OrganizationId: "org-a",
	})
	require.NoError(t, err)
	assert.EqualValues(t, 4_000_000, resp.Cards.TotalCostMicros)
	assert.EqualValues(t, 45, resp.Cards.TotalTokens)
	assert.EqualValues(t, 2, resp.Cards.RequestCount)
	require.Len(t, resp.Breakdown, 1, "org-b must not appear in org-a's dashboard")
	assert.Equal(t, "org-a", resp.Breakdown[0].DimensionValue)
}

// TestUsageOverviewTenantCannotWidenToFleet guards the scope boundary: an
// organization administrator may read their own organization, but may not
// omit the organization filter to obtain the platform fleet. A platform
// administrator keeps the fleet view.
func TestUsageOverviewTenantCannotWidenToFleet(t *testing.T) {
	svc := newBillingTestService(t)
	now := time.Now().Unix()
	req := func(org string) *billingv1.GetUsageOverviewRequest {
		return &billingv1.GetUsageOverviewRequest{
			Since: now - 3600, Until: now + 3600, OrganizationId: org,
		}
	}
	svc.SetSessionUserResolver(fakeSessionUserResolver{user: "u-admin"})
	svc.SetRoleGuard(fakeRoleGuard{allowed: true})

	// Organization admin: explicit org allowed, omitted org forbidden.
	_, err := svc.GetUsageOverview(usageAdminCtx(), req("org-a"))
	require.NoError(t, err)
	_, err = svc.GetUsageOverview(usageAdminCtx(), req(""))
	require.Error(t, err)
	assert.Equal(t, int(apierrors.CodeForbidden), int(apierrors.CodeOf(err)))

	// Membership in another organization is refused by the role guard.
	svc.SetRoleGuard(fakeRoleGuard{allowed: false})
	_, err = svc.GetUsageOverview(usageAdminCtx(), req("org-b"))
	require.Error(t, err)
	assert.Equal(t, int(apierrors.CodeForbidden), int(apierrors.CodeOf(err)))

	// A platform administrator is not constrained to one organization.
	platformCtx := authctx.WithResolver(usageAdminCtx(),
		fakeBillingRoles{roles: []string{authctx.PlatformAdminRole}})
	_, err = svc.GetUsageOverview(platformCtx, req(""))
	require.NoError(t, err)
	_, err = svc.GetUsageOverview(platformCtx, req("org-b"))
	require.NoError(t, err)
}
