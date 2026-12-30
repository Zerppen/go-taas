package billing

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
)

// A platform administrator is also a member of their own active
// organization. Operating on another tenant's account must still use the
// account id as the tenant scope, not be rejected because the session's
// active org differs.
func TestPlatformAdminCanManageAccountsOutsideActiveOrg(t *testing.T) {
	svc := newBillingTestService(t)
	ownAccount := createTestAccount(t, svc, "org-1", AccountModePrepaid, 1000, 0)
	otherAccount := createTestAccount(t, svc, "org-2", AccountModePrepaid, 2000, 0)
	// The administrator is a member of org-1; their session therefore has
	// an active organization, the condition that caused cross-org account
	// ids to be rejected.
	svc.SetSessionOrgResolver(fakeSessionOrgResolver{org: "org-1"})
	ctx := billingPlatformAdminCtx()

	got, err := svc.GetAccount(ctx, &billingv1.GetAccountRequest{AccountId: otherAccount})
	require.NoError(t, err)
	assert.Equal(t, otherAccount, got.GetAccount().GetAccountId())

	updated, err := svc.UpdateAccount(ctx, &billingv1.UpdateAccountRequest{
		AccountId: otherAccount, Mode: AccountModePrepaid, MonthlyQuotaCents: 5000,
		OverdrawPolicy: OverdrawBlock,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(5000), updated.GetAccount().GetMonthlyQuotaCents())

	recharged, err := svc.Recharge(ctx, &billingv1.RechargeRequest{
		AccountId: otherAccount, AmountCents: 300, IdempotencyKey: "admin-cross-org",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2300), recharged.GetAccount().GetBalanceCents())

	ledger, err := svc.ListTransactions(ctx, &billingv1.ListTransactionsRequest{AccountId: otherAccount})
	require.NoError(t, err)
	assert.Len(t, ledger.GetTransactions(), 2, "opening balance and admin recharge")

	// The ordinary tenant remains isolated from both accounts.
	_, err = svc.GetAccount(withOrg("org-1"), &billingv1.GetAccountRequest{AccountId: otherAccount})
	assert.Error(t, err)
	_, err = svc.Recharge(withOrg("org-1"), &billingv1.RechargeRequest{
		AccountId: otherAccount, AmountCents: 1, IdempotencyKey: "tenant-cross-org",
	})
	assert.Error(t, err)

	// The admin's own account remains addressable too.
	_, err = svc.GetAccount(ctx, &billingv1.GetAccountRequest{AccountId: ownAccount})
	require.NoError(t, err)
}
