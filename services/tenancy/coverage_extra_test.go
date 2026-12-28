package tenancy

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tenancyv1 "github.com/go-taas/go-taas/proto/taas/tenancy/v1"

	"github.com/go-taas/go-taas/pkg/mq"
)

func TestMembershipResolverRemovesUserRows(t *testing.T) {
	svc := newMembershipService(t)
	ctx := context.Background()
	seedOrg(t, svc, "org-a")
	seedMember(t, svc, "org-a", "u-2", RoleMember)
	seedProject(t, svc, "proj-a", "org-a")
	seedProjectMember(t, svc, "proj-a", "u-2", RoleMember)

	resolver := NewMembershipResolver(svc.repo.db.DB(ctx))
	require.NoError(t, resolver.RemoveUserMemberships(ctx, "u-2"))
	repo := NewMembershipRepository(svc.repo.db.DB(ctx))
	member, err := repo.FindMember(ctx, "org-a", "u-2")
	require.NoError(t, err)
	assert.Nil(t, member)
	projectMember, err := repo.FindProjectMember(ctx, "proj-a", "u-2")
	require.NoError(t, err)
	assert.Nil(t, projectMember)
}

func TestListMyJoinRequests(t *testing.T) {
	svc := newMembershipService(t)
	ctx := context.Background()
	seedOrg(t, svc, "org-b")
	_, err := svc.CreateJoinRequest(ctx, &tenancyv1.CreateJoinRequestRequest{
		TargetType: JoinTargetOrganization, TargetId: "org-b",
	})
	require.NoError(t, err)

	resp, err := svc.ListMyJoinRequests(ctx, &tenancyv1.ListMyJoinRequestsRequest{})
	require.NoError(t, err)
	require.Len(t, resp.GetRequests(), 1)
	assert.Equal(t, "org-b", resp.GetRequests()[0].GetTargetId())
}

func TestRequireProjectAdminSeam(t *testing.T) {
	svc := newMembershipService(t)
	ctx := context.Background()
	seedOrg(t, svc, "org-a")
	seedMember(t, svc, "org-a", "u-admin", RoleAdmin)
	seedProject(t, svc, "proj-a", "org-a")

	require.NoError(t, svc.RequireProjectAdmin(ctx, "proj-a"))
	err := svc.RequireProjectAdmin(ctx, "missing")
	require.Error(t, err)
}

func TestRoleGuardIsOwner(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	require.NoError(t, NewMembershipRepository(db).AddMember(ctx, &OrgMember{
		OrganizationID: "org-a", UserID: "u-owner", Role: RoleOwner, JoinedAt: time.Now().UTC(),
	}))
	require.NoError(t, NewMembershipRepository(db).AddMember(ctx, &OrgMember{
		OrganizationID: "org-a", UserID: "u-member", Role: RoleMember, JoinedAt: time.Now().UTC(),
	}))
	guard := NewRoleGuard(db)
	owner, err := guard.IsOwner(ctx, "org-a", "u-owner")
	require.NoError(t, err)
	assert.True(t, owner)
	owner, err = guard.IsOwner(ctx, "org-a", "u-member")
	require.NoError(t, err)
	assert.False(t, owner)
}

func TestSetConcurrencyConsumer(t *testing.T) {
	svc := NewForFVT(nil)
	consumer := NewConcurrencyConsumer(mq.NewFake(), 0)
	svc.SetConcurrencyConsumer(consumer)
	assert.Same(t, consumer, svc.concurrency)
}

func TestUpdateProjectQuotaAllDimensions(t *testing.T) {
	svc := newMembershipService(t)
	ctx := context.Background()
	seedOrg(t, svc, "org-a")
	seedMember(t, svc, "org-a", "u-admin", RoleAdmin)
	seedProject(t, svc, "proj-a", "org-a")

	conc, batch, out, tpm, input, spend := int64(5), int64(6), int64(1024), int64(2000), int64(500), int64(1000)
	resp, err := svc.UpdateProjectQuota(ctx, &tenancyv1.UpdateProjectQuotaRequest{
		ProjectId:                 "proj-a",
		MaxConcurrentRequests:     &conc,
		MaxBatchJobsPerDay:        &batch,
		MaxOutputTokensPerRequest: &out,
		MaxTokensPerMinute:        &tpm,
		MaxInputTokens:            &input,
		MonthlySpendLimitCents:    &spend,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 5, resp.GetQuota().GetMaxConcurrentRequests())
	assert.EqualValues(t, 2000, resp.GetQuota().GetMaxTokensPerMinute())
	assert.EqualValues(t, 500, resp.GetQuota().GetMaxInputTokens())
	assert.EqualValues(t, 1000, resp.GetQuota().GetMonthlySpendLimitCents())
}

func TestUpdateProjectMemberQuotaAllDimensions(t *testing.T) {
	svc := newMembershipService(t)
	ctx := context.Background()
	seedOrg(t, svc, "org-a")
	seedMember(t, svc, "org-a", "u-admin", RoleAdmin)
	seedProject(t, svc, "proj-a", "org-a")
	seedProjectMember(t, svc, "proj-a", "u-2", RoleMember)

	conc, batch, out, tpm, input, spend := int64(2), int64(3), int64(512), int64(700), int64(300), int64(400)
	resp, err := svc.UpdateProjectMemberQuota(ctx, &tenancyv1.UpdateProjectMemberQuotaRequest{
		ProjectId:                 "proj-a",
		UserId:                    "u-2",
		MaxConcurrentRequests:     &conc,
		MaxBatchJobsPerDay:        &batch,
		MaxOutputTokensPerRequest: &out,
		MaxTokensPerMinute:        &tpm,
		MaxInputTokens:            &input,
		MonthlySpendLimitCents:    &spend,
	})
	require.NoError(t, err)
	assert.EqualValues(t, 2, resp.GetQuota().GetMaxConcurrentRequests())
	assert.EqualValues(t, 700, resp.GetQuota().GetMaxTokensPerMinute())
	assert.EqualValues(t, 300, resp.GetQuota().GetMaxInputTokens())
	assert.EqualValues(t, 400, resp.GetQuota().GetMonthlySpendLimitCents())
}

func TestUpdateUserQuotaAllDimensions(t *testing.T) {
	svc := NewForFVT(newUserQuotaServiceDB(t))
	resp, err := svc.UpdateUserQuota(context.Background(), &tenancyv1.UpdateUserQuotaRequest{
		OrganizationId:            "org-a",
		UserId:                    "11111111-1111-4111-8111-111111111111",
		MaxTokensPerMinute:        i64ptr(800),
		MaxInputTokens:            i64ptr(300),
		MaxOutputTokensPerRequest: i64ptr(1024),
	})
	require.NoError(t, err)
	assert.EqualValues(t, 800, resp.GetQuota().GetMaxTokensPerMinute())
	assert.EqualValues(t, 300, resp.GetQuota().GetMaxInputTokens())
}

func TestSmallTenancyHelpers(t *testing.T) {
	assert.Equal(t, QuotaLimits{}, orgQuotaLimits(nil))
	assert.Equal(t, int32(math.MaxInt32), clampInt32(math.MaxInt32+1))
	assert.Equal(t, int32(math.MinInt32), clampInt32(math.MinInt32-1))
}
