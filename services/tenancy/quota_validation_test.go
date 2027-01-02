package tenancy

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tenancyv1 "github.com/go-taas/go-taas/proto/taas/tenancy/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
)

// TestUpdateProjectQuotaRejectsInvalidValues verifies every project quota
// dimension is validated with the documented ranges. Value 0 remains
// unlimited; a negative or out-of-range value is rejected instead of being
// silently clamped (which would turn the field into "unlimited").
func TestUpdateProjectQuotaRejectsInvalidValues(t *testing.T) {
	svc := newMembershipService(t)
	ctx := context.Background()
	seedOrg(t, svc, "org-a")
	seedMember(t, svc, "org-a", "u-admin", RoleAdmin)
	seedProject(t, svc, "proj-a", "org-a")

	cases := []struct {
		name string
		req  *tenancyv1.UpdateProjectQuotaRequest
	}{
		{
			name: "concurrent above max",
			req:  &tenancyv1.UpdateProjectQuotaRequest{ProjectId: "proj-a", MaxConcurrentRequests: ptrInt64(10001)},
		},
		{
			name: "batch above max",
			req:  &tenancyv1.UpdateProjectQuotaRequest{ProjectId: "proj-a", MaxBatchJobsPerDay: ptrInt64(10001)},
		},
		{
			name: "output tokens below min",
			req:  &tenancyv1.UpdateProjectQuotaRequest{ProjectId: "proj-a", MaxOutputTokensPerRequest: ptrInt64(1)},
		},
		{
			name: "output tokens above max",
			req:  &tenancyv1.UpdateProjectQuotaRequest{ProjectId: "proj-a", MaxOutputTokensPerRequest: ptrInt64(32769)},
		},
		{
			name: "tpm above max",
			req:  &tenancyv1.UpdateProjectQuotaRequest{ProjectId: "proj-a", MaxTokensPerMinute: ptrInt64(10000001)},
		},
		{
			name: "input tokens above max",
			req:  &tenancyv1.UpdateProjectQuotaRequest{ProjectId: "proj-a", MaxInputTokens: ptrInt64(1000001)},
		},
		{
			name: "monthly spend negative",
			req:  &tenancyv1.UpdateProjectQuotaRequest{ProjectId: "proj-a", MonthlySpendLimitCents: ptrInt64(-1)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.UpdateProjectQuota(ctx, tc.req)
			require.Error(t, err)
			assert.EqualValues(t, apierrors.CodeQuotaInvalid, apierrors.CodeOf(err))
		})
	}

	// Boundary values, including 0 (unlimited), remain accepted.
	conc, batch, out, tpm, input, spend := int64(10000), int64(10000), int64(64), int64(10000000), int64(1000000), int64(0)
	_, err := svc.UpdateProjectQuota(ctx, &tenancyv1.UpdateProjectQuotaRequest{
		ProjectId:                 "proj-a",
		MaxConcurrentRequests:     &conc,
		MaxBatchJobsPerDay:        &batch,
		MaxOutputTokensPerRequest: &out,
		MaxTokensPerMinute:        &tpm,
		MaxInputTokens:            &input,
		MonthlySpendLimitCents:    &spend,
	})
	require.NoError(t, err)
}

// TestUpdateProjectMemberQuotaRejectsInvalidValues verifies member quotas
// share the same validation, including the monthly cap which previously
// clamped negative values to 0.
func TestUpdateProjectMemberQuotaRejectsInvalidValues(t *testing.T) {
	svc := newMembershipService(t)
	ctx := context.Background()
	seedOrg(t, svc, "org-a")
	seedMember(t, svc, "org-a", "u-admin", RoleAdmin)
	seedProject(t, svc, "proj-a", "org-a")
	seedProjectMember(t, svc, "proj-a", "u-member", RoleMember)

	cases := []struct {
		name string
		req  *tenancyv1.UpdateProjectMemberQuotaRequest
	}{
		{
			name: "concurrent above max",
			req:  &tenancyv1.UpdateProjectMemberQuotaRequest{ProjectId: "proj-a", UserId: "u-member", MaxConcurrentRequests: ptrInt64(10001)},
		},
		{
			name: "output tokens below min",
			req:  &tenancyv1.UpdateProjectMemberQuotaRequest{ProjectId: "proj-a", UserId: "u-member", MaxOutputTokensPerRequest: ptrInt64(63)},
		},
		{
			name: "tpm above max",
			req:  &tenancyv1.UpdateProjectMemberQuotaRequest{ProjectId: "proj-a", UserId: "u-member", MaxTokensPerMinute: ptrInt64(10000001)},
		},
		{
			name: "input tokens above max",
			req:  &tenancyv1.UpdateProjectMemberQuotaRequest{ProjectId: "proj-a", UserId: "u-member", MaxInputTokens: ptrInt64(1000001)},
		},
		{
			name: "monthly spend negative",
			req:  &tenancyv1.UpdateProjectMemberQuotaRequest{ProjectId: "proj-a", UserId: "u-member", MonthlySpendLimitCents: ptrInt64(-1)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.UpdateProjectMemberQuota(ctx, tc.req)
			require.Error(t, err)
			assert.EqualValues(t, apierrors.CodeQuotaInvalid, apierrors.CodeOf(err))
		})
	}
}
