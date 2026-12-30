package tenancy

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMonthlySpendLimitReaders(t *testing.T) {
	db := newQuotaTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.Create(&Project{
		ID: "p1", OrganizationID: "org-a", DisplayName: "P", State: StateActive,
		MonthlySpendLimitCents: 900,
	}).Error)
	require.NoError(t, db.Create(&ProjectMember{
		ProjectID: "p1", UserID: "u1", Role: RoleMember, JoinedAt: time.Now().UTC(),
		MonthlySpendLimitCents: 500,
	}).Error)
	require.NoError(t, db.Create(&UserQuota{
		OrganizationID: "org-a", UserID: "u1", MonthlySpendLimitCents: 700,
	}).Error)

	svc := NewForFVT(db)
	project, err := svc.ProjectMonthlySpendLimitCents(ctx, "p1")
	require.NoError(t, err)
	assert.EqualValues(t, 900, project)
	user, err := svc.UserMonthlySpendLimitCents(ctx, "org-a", "u1")
	require.NoError(t, err)
	assert.EqualValues(t, 700, user)
	member, err := svc.ProjectMemberMonthlySpendLimitCents(ctx, "p1", "u1")
	require.NoError(t, err)
	assert.EqualValues(t, 500, member)

	for _, tc := range []struct {
		name string
		get  func() (int64, error)
	}{
		{"empty project", func() (int64, error) { return svc.ProjectMonthlySpendLimitCents(ctx, "") }},
		{"empty user", func() (int64, error) {
			return svc.UserMonthlySpendLimitCents(ctx, "org-a", "")
		}},
		{"empty member", func() (int64, error) {
			return svc.ProjectMemberMonthlySpendLimitCents(ctx, "p1", "")
		}},
	} {
		got, err := tc.get()
		require.NoError(t, err, tc.name)
		assert.Zero(t, got, tc.name)
	}
}
