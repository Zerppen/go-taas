package billing

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
)

// A quota edit that omits monthly_spend_limit_cents must preserve the cap
// instead of clearing it to zero.
func TestUpdateAccountOmittingSpendLimitPreservesIt(t *testing.T) {
	svc := newBillingTestService(t)
	accountID := createTestAccount(t, svc, "org-1", AccountModePostpaid, 0, 1000)

	set, err := svc.UpdateAccount(withOrg("org-1"), &billingv1.UpdateAccountRequest{
		AccountId: accountID, Mode: AccountModePostpaid, MonthlyQuotaCents: 2000,
		OverdrawPolicy: OverdrawBlock, MonthlySpendLimitCents: ptrInt64(5000),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(5000), set.GetAccount().GetMonthlySpendLimitCents())

	// Edit only the quota and overdraw policy.
	preserved, err := svc.UpdateAccount(withOrg("org-1"), &billingv1.UpdateAccountRequest{
		AccountId: accountID, Mode: AccountModePostpaid, MonthlyQuotaCents: 3000,
		OverdrawPolicy: OverdrawWarn,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3000), preserved.GetAccount().GetMonthlyQuotaCents())
	assert.Equal(t, int64(5000), preserved.GetAccount().GetMonthlySpendLimitCents(),
		"omitting the spend limit must not reset it")

	// An explicit zero still clears the limit (0 = unlimited).
	cleared, err := svc.UpdateAccount(withOrg("org-1"), &billingv1.UpdateAccountRequest{
		AccountId: accountID, Mode: AccountModePostpaid, MonthlyQuotaCents: 3000,
		OverdrawPolicy: OverdrawWarn, MonthlySpendLimitCents: ptrInt64(0),
	})
	require.NoError(t, err)
	assert.Zero(t, cleared.GetAccount().GetMonthlySpendLimitCents())

	// A negative explicit value is rejected.
	_, err = svc.UpdateAccount(withOrg("org-1"), &billingv1.UpdateAccountRequest{
		AccountId: accountID, Mode: AccountModePostpaid, MonthlyQuotaCents: 3000,
		OverdrawPolicy: OverdrawWarn, MonthlySpendLimitCents: ptrInt64(-1),
	})
	assert.Error(t, err)
}

func ptrInt64(v int64) *int64 { return &v }
