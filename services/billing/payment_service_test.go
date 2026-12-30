package billing

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"

	"github.com/go-taas/go-taas/pkg/config"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/mq"
	"github.com/go-taas/go-taas/services/webhook"
)

// newPaymentTestService wires a billing service against a disposable
// database with the feature-14 tables.
func newPaymentTestService(t *testing.T) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Account{}, &Transaction{}, &PaymentChannel{}, &PaymentIntent{}, &Invoice{}, &ChargeRecord{}))
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})
	cfg := &config.Configuration{}
	cfg.Billing.Payment.MockEnabled = true
	config.SetConfigForTest(cfg)
	t.Cleanup(func() { config.SetConfigForTest(&config.Configuration{}) })
	svc := NewForFVT(db, nil)
	svc.accounts = NewAccountRepository(db)
	svc.paymentRepo = NewPaymentRepository(db)
	svc.invoiceRepo = NewInvoiceRepository(db)
	require.NoError(t, svc.paymentRepo.SeedMockChannel(context.Background()))
	return svc
}

// seedPrepaidAccount creates a prepaid account and returns its id.
func seedPrepaidAccount(t *testing.T, svc *Service, orgID string, balance int64) string {
	t.Helper()
	acc := &Account{
		ID:             "acc-" + orgID,
		OrganizationID: orgID,
		Mode:           AccountModePrepaid,
		BalanceCents:   balance,
		Currency:       "USD",
	}
	require.NoError(t, svc.accounts.db.Create(acc).Error)
	return acc.ID
}

// TestCreatePaymentIntent covers AC1: an intent is created pending and
// the account is not yet credited.
func TestCreatePaymentIntent(t *testing.T) {
	svc := newPaymentTestService(t)
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)

	resp, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: mockChannelID, IdempotencyKey: "k1",
	})
	require.NoError(t, err)
	assert.Equal(t, IntentStatusPending, resp.GetIntent().GetStatus())
	assert.Equal(t, int64(500), resp.GetIntent().GetAmountCents())

	// The account is not yet credited.
	acc, err := svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), acc.BalanceCents, "AC1: account not credited yet")

	// Non-positive amount → 10512.
	_, err = svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 0, Channel: mockChannelID, IdempotencyKey: "k2",
	})
	assert.EqualValues(t, apierrors.CodePaymentIntentInvalid, apierrors.CodeOf(err))
}

// TestPayPaymentIntent covers AC2/AC3: paying credits exactly once and a
// retried callback is idempotent.
func TestPayPaymentIntent(t *testing.T) {
	svc := newPaymentTestService(t)
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)

	resp, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: mockChannelID, IdempotencyKey: "k1",
	})
	require.NoError(t, err)
	intentID := resp.GetIntent().GetIntentId()

	// Pay it.
	paid, err := svc.PayPaymentIntent(paymentAdminContext(), &billingv1.PayPaymentIntentRequest{IntentId: intentID})
	require.NoError(t, err)
	assert.Equal(t, IntentStatusPaid, paid.GetIntent().GetStatus())

	// The account is credited once.
	acc, err := svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1500), acc.BalanceCents, "AC2: credited exactly once")

	// Retry the callback: idempotent, no double credit (AC3).
	_, err = svc.PayPaymentIntent(paymentAdminContext(), &billingv1.PayPaymentIntentRequest{IntentId: intentID})
	require.NoError(t, err)
	acc, err = svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1500), acc.BalanceCents, "AC3: no double credit")
}

// TestGenerateInvoice covers AC4/AC5: an invoice is generated from a
// bill and download returns a document.
func TestGenerateInvoice(t *testing.T) {
	svc := newPaymentTestService(t)
	// Seed a charge record so the bill has a total.
	require.NoError(t, svc.accounts.db.Create(&ChargeRecord{
		ID: "charge-1", OrganizationID: "org-1", APIKeyID: "k", ModelID: "m",
		AcceleratorType: "A800", PeriodStart: 1700000000, PeriodEnd: 1700003600,
		Amount: 1.5, Currency: "USD", Priced: true,
	}).Error)

	resp, err := svc.GenerateInvoice(context.Background(), &billingv1.GenerateInvoiceRequest{
		OrganizationId: "org-1", PeriodStart: 1700000000,
	})
	require.NoError(t, err)
	assert.Equal(t, "org-1", resp.GetInvoice().GetOrganizationId())
	assert.Equal(t, int64(150), resp.GetInvoice().GetTotalCents(), "AC4: total in cents")
	assert.Equal(t, "org-1:1698796800", resp.GetInvoice().GetBillId(),
		"AC4: bill id is the org and UTC month start, stored as text")
	var stored Invoice
	require.NoError(t, svc.accounts.db.Where("bill_id = ?", "org-1:1698796800").First(&stored).Error,
		"AC4: the colon-separated bill id must round-trip through the database")

	// Idempotent: a second call returns the same invoice.
	resp2, err := svc.GenerateInvoice(context.Background(), &billingv1.GenerateInvoiceRequest{
		OrganizationId: "org-1", PeriodStart: 1700000000,
	})
	require.NoError(t, err)
	assert.Equal(t, resp.GetInvoice().GetInvoiceId(), resp2.GetInvoice().GetInvoiceId(), "AC4: idempotent")

	// Download returns a document (AC5).
	dl, err := svc.DownloadInvoice(context.Background(), &billingv1.DownloadInvoiceRequest{
		InvoiceId: resp.GetInvoice().GetInvoiceId(),
	})
	require.NoError(t, err)
	assert.Contains(t, dl.GetContent(), "org-1", "AC5: download contains the org")
}

// TestGenerateInvoicePublishesWebhookEvent verifies the
// billing.invoice_created webhook event is published (feature #23,
// AD10).
func TestGenerateInvoicePublishesWebhookEvent(t *testing.T) {
	svc := newPaymentTestService(t)
	client := mq.NewFake()
	svc.publisher = client
	require.NoError(t, svc.accounts.db.Create(&ChargeRecord{
		ID: "charge-1", OrganizationID: "org-1", APIKeyID: "k", ModelID: "m",
		AcceleratorType: "A800", PeriodStart: 1700000000, PeriodEnd: 1700003600,
		Amount: 1.5, Currency: "USD", Priced: true,
	}).Error)
	_, err := svc.GenerateInvoice(context.Background(), &billingv1.GenerateInvoiceRequest{
		OrganizationId: "org-1", PeriodStart: 1700000000,
	})
	require.NoError(t, err)
	// The event was published on webhook.events.
	require.NoError(t, client.Subscribe(context.Background(), mq.DefaultSubjects().WebhookEvents, func(msg mq.Message) error {
		assert.Equal(t, "org-1", msg.Headers["organization_id"])
		assert.Equal(t, webhook.EventInvoiceCreated, msg.Headers["event_type"])
		return nil
	}))
}

// TestMarkInvoicePaidPublishesWebhookEvent verifies billing.invoice_paid is
// published when an invoice transitions to paid, not when a prepaid balance
// is topped up (feature #23, AD10).
func TestMarkInvoicePaidPublishesWebhookEvent(t *testing.T) {
	svc := newPaymentTestService(t)
	client := mq.NewFake()
	svc.publisher = client
	events := map[string]bool{}
	require.NoError(t, client.Subscribe(context.Background(), mq.DefaultSubjects().WebhookEvents, func(msg mq.Message) error {
		events[msg.Headers["event_type"]] = true
		if msg.Headers["event_type"] == webhook.EventInvoicePaid {
			assert.Equal(t, "org-1", msg.Headers["organization_id"])
		}
		return nil
	}))
	require.NoError(t, svc.accounts.db.Create(&ChargeRecord{
		ID: "charge-1", OrganizationID: "org-1", APIKeyID: "k", ModelID: "m",
		AcceleratorType: "A800", PeriodStart: 1700000000, PeriodEnd: 1700003600,
		Amount: 1.5, Currency: "USD", Priced: true,
	}).Error)
	gen, err := svc.GenerateInvoice(context.Background(), &billingv1.GenerateInvoiceRequest{
		OrganizationId: "org-1", PeriodStart: 1700000000,
	})
	require.NoError(t, err)
	_, err = svc.MarkInvoicePaid(context.Background(), &billingv1.MarkInvoicePaidRequest{
		InvoiceId: gen.GetInvoice().GetInvoiceId(),
	})
	require.NoError(t, err)
	assert.True(t, events[webhook.EventInvoiceCreated], "invoice creation event")
	assert.True(t, events[webhook.EventInvoicePaid], "billing.invoice_paid must be published on invoice payment")
}

// TestPaymentIntentDoesNotPublishInvoicePaid makes sure a prepaid top-up is
// not mislabeled as a paid invoice.
func TestPaymentIntentDoesNotPublishInvoicePaid(t *testing.T) {
	svc := newPaymentTestService(t)
	client := mq.NewFake()
	svc.publisher = client
	var events []string
	require.NoError(t, client.Subscribe(context.Background(), mq.DefaultSubjects().WebhookEvents, func(msg mq.Message) error {
		events = append(events, msg.Headers["event_type"])
		return nil
	}))
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)
	resp, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: mockChannelID, IdempotencyKey: "k1",
	})
	require.NoError(t, err)
	_, err = svc.PayPaymentIntent(paymentAdminContext(), &billingv1.PayPaymentIntentRequest{IntentId: resp.GetIntent().GetIntentId()})
	require.NoError(t, err)
	assert.NotContains(t, events, webhook.EventInvoicePaid)
}

// TestAutoRechargeCandidates covers AC6: the runner finds prepaid
// accounts below the threshold.
func TestAutoRechargeCandidates(t *testing.T) {
	svc := newPaymentTestService(t)
	// Below threshold.
	require.NoError(t, svc.accounts.db.Create(&Account{
		ID: "acc-low", OrganizationID: "org-low", Mode: AccountModePrepaid,
		BalanceCents: 5, AutoRechargeEnabled: true,
		AutoRechargeThresholdCents: 100, AutoRechargeTopupCents: 500,
		Currency: "USD",
	}).Error)
	// Above threshold.
	require.NoError(t, svc.accounts.db.Create(&Account{
		ID: "acc-ok", OrganizationID: "org-ok", Mode: AccountModePrepaid,
		BalanceCents: 200, AutoRechargeEnabled: true,
		AutoRechargeThresholdCents: 100, AutoRechargeTopupCents: 500,
		Currency: "USD",
	}).Error)

	cands, err := svc.autoRechargeCandidates(context.Background())
	require.NoError(t, err)
	require.Len(t, cands, 1)
	assert.Equal(t, "acc-low", cands[0].ID, "AC6: only the below-threshold account")
}

// TestCreatePaymentIntentRejectsUnknownOrDisabledChannel ensures an intent
// can only target an enabled registered channel, and that the mock channel
// itself is rejected when its production gate is off.
func TestCreatePaymentIntentRejectsUnknownOrDisabledChannel(t *testing.T) {
	svc := newPaymentTestService(t)
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)

	_, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 100, Channel: "no-such-channel", IdempotencyKey: "k1",
	})
	assert.EqualValues(t, apierrors.CodePaymentChannelInvalid, apierrors.CodeOf(err))

	require.NoError(t, svc.paymentRepo.CreateChannel(context.Background(), &PaymentChannel{
		ID: "disabled", Type: "mock", DisplayName: "Disabled",
	}))
	_, err = svc.paymentRepo.SetChannelEnabled(context.Background(), "disabled", false)
	require.NoError(t, err)
	_, err = svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 100, Channel: "disabled", IdempotencyKey: "k2",
	})
	assert.EqualValues(t, apierrors.CodePaymentChannelInvalid, apierrors.CodeOf(err))

	// With the mock gate off, even the seeded mock channel is not payable.
	cfg := config.GetConfig()
	cfg.Billing.Payment.MockEnabled = false
	_, err = svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 100, Channel: mockChannelID, IdempotencyKey: "k3",
	})
	assert.EqualValues(t, apierrors.CodePaymentChannelInvalid, apierrors.CodeOf(err))
}

// TestCreatePaymentIntentIdempotencyReplay verifies that a retried create
// returns the original intent, and that reusing the key with different
// parameters is rejected.
func TestCreatePaymentIntentIdempotencyReplay(t *testing.T) {
	svc := newPaymentTestService(t)
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)

	first, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: mockChannelID, IdempotencyKey: "same-key", Reference: "order-1",
	})
	require.NoError(t, err)
	again, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: mockChannelID, IdempotencyKey: "same-key", Reference: "order-1",
	})
	require.NoError(t, err)
	assert.Equal(t, first.GetIntent().GetIntentId(), again.GetIntent().GetIntentId())

	_, err = svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 501, Channel: mockChannelID, IdempotencyKey: "same-key", Reference: "order-1",
	})
	assert.EqualValues(t, apierrors.CodePaymentIntentInvalid, apierrors.CodeOf(err))
}

// TestPayPaymentIntentRollsBackOnCreditFailure proves the status change and
// balance credit are atomic: if the ledger write fails, the intent stays
// pending and the balance is unchanged, so a retry can still settle it.
func TestPayPaymentIntentRollsBackOnCreditFailure(t *testing.T) {
	svc := newPaymentTestService(t)
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)

	created, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: mockChannelID, IdempotencyKey: "k1",
	})
	require.NoError(t, err)
	intentID := created.GetIntent().GetIntentId()

	// Pre-insert a conflicting ledger row for the payment's idempotency key
	// with a different amount, which makes the credit step fail.
	require.NoError(t, svc.accounts.db.Create(&Transaction{
		ID: "conflict", AccountID: accID, Type: TransactionTypeRecharge,
		AmountCents: 999, BalanceAfterCents: 1000,
		IdempotencyKey: "payment:" + intentID, CreatedAt: time.Now().UTC(),
	}).Error)

	_, err = svc.PayPaymentIntent(paymentAdminContext(), &billingv1.PayPaymentIntentRequest{IntentId: intentID})
	require.Error(t, err)

	stored, err := svc.paymentRepo.FindIntentByID(context.Background(), intentID)
	require.NoError(t, err)
	assert.Equal(t, IntentStatusPending, stored.Status, "failed credit must roll back the paid transition")
	acc, err := svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), acc.BalanceCents, "balance must not change when the transaction rolls back")
}

// TestAutoRechargeRespectsDailyCap verifies the runner clamps a top-up to the
// remaining UTC-day allowance and skips once the cap is reached.
func TestAutoRechargeRespectsDailyCap(t *testing.T) {
	svc := newPaymentTestService(t)
	ctx := context.Background()
	acc := &Account{
		ID: "acc-cap", OrganizationID: "org-cap", Mode: AccountModePrepaid,
		BalanceCents: 5, AutoRechargeEnabled: true,
		AutoRechargeThresholdCents: 100, AutoRechargeTopupCents: 500,
		AutoRechargeDailyCapCents: 500, Currency: "USD",
	}
	require.NoError(t, svc.accounts.db.Create(acc).Error)
	// Today's UTC day already saw 400 cents of auto-recharge.
	now := time.Now().UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	require.NoError(t, svc.accounts.db.Create(&Transaction{
		ID: "prior-auto", AccountID: acc.ID, Type: TransactionTypeRecharge,
		AmountCents: 400, BalanceAfterCents: 405,
		IdempotencyKey: "prior-auto", Source: SourceAutoRecharge,
		CreatedAt: dayStart.Add(time.Minute),
	}).Error)

	require.NoError(t, svc.autoRechargeOne(ctx, acc))

	stored, err := svc.accounts.FindByID(ctx, acc.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(105), stored.BalanceCents, "top-up is clamped to the remaining 100 cents")

	var count int64
	require.NoError(t, svc.accounts.db.Model(&PaymentIntent{}).Where("account_id = ?", acc.ID).Count(&count).Error)
	assert.Equal(t, int64(1), count)

	// Another pass must not exceed the cap now that it is fully used.
	require.NoError(t, svc.autoRechargeOne(ctx, acc))
	stored, err = svc.accounts.FindByID(ctx, acc.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(105), stored.BalanceCents, "cap reached: no further top-up")
}

// TestAutoRechargeDisabledWithoutMockGate verifies the runner leaves no
// pending intent behind when the mock payment adapter is disabled.
func TestAutoRechargeDisabledWithoutMockGate(t *testing.T) {
	svc := newPaymentTestService(t)
	config.GetConfig().Billing.Payment.MockEnabled = false
	acc := &Account{
		ID: "acc-nomock", OrganizationID: "org-nomock", Mode: AccountModePrepaid,
		BalanceCents: 5, AutoRechargeEnabled: true,
		AutoRechargeThresholdCents: 100, AutoRechargeTopupCents: 500, Currency: "USD",
	}
	require.NoError(t, svc.accounts.db.Create(acc).Error)

	require.NoError(t, svc.autoRechargeOne(context.Background(), acc))

	var count int64
	require.NoError(t, svc.accounts.db.Model(&PaymentIntent{}).Where("account_id = ?", acc.ID).Count(&count).Error)
	assert.Equal(t, int64(0), count)
}

// TestInvoiceStateTransitions covers the invoice lifecycle: issued can be
// paid or voided, each transition is idempotent, and paid/void states are
// terminal for the other action.
func TestInvoiceStateTransitions(t *testing.T) {
	svc := newPaymentTestService(t)
	invRepo, err := svc.invoiceRepository()
	require.NoError(t, err)
	inv, err := invRepo.GenerateFromBill(context.Background(), "bill-1", "org-1", 1700000000, 1700003600, 150, "USD")
	require.NoError(t, err)

	paid, changed, err := invRepo.MarkPaid(context.Background(), inv.ID)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Equal(t, "paid", paid.Status)
	assert.NotNil(t, paid.PaidAt)

	replay, changed, err := invRepo.MarkPaid(context.Background(), inv.ID)
	require.NoError(t, err)
	assert.False(t, changed, "mark-paid must be idempotent")
	assert.Equal(t, "paid", replay.Status)

	_, err = svc.VoidInvoice(context.Background(), &billingv1.VoidInvoiceRequest{InvoiceId: inv.ID})
	assert.EqualValues(t, apierrors.CodeInvoiceInvalid, apierrors.CodeOf(err))

	void, err := invRepo.GenerateFromBill(context.Background(), "bill-2", "org-1", 1700000000, 1700003600, 250, "USD")
	require.NoError(t, err)
	resp, err := svc.VoidInvoice(context.Background(), &billingv1.VoidInvoiceRequest{InvoiceId: void.ID})
	require.NoError(t, err)
	assert.Equal(t, "void", resp.GetInvoice().GetStatus())
	resp, err = svc.VoidInvoice(context.Background(), &billingv1.VoidInvoiceRequest{InvoiceId: void.ID})
	require.NoError(t, err)
	assert.Equal(t, "void", resp.GetInvoice().GetStatus(), "void must be idempotent")
	_, err = svc.MarkInvoicePaid(context.Background(), &billingv1.MarkInvoicePaidRequest{InvoiceId: void.ID})
	assert.EqualValues(t, apierrors.CodeInvoiceInvalid, apierrors.CodeOf(err))

	_, err = svc.MarkInvoicePaid(context.Background(), &billingv1.MarkInvoicePaidRequest{InvoiceId: "missing"})
	assert.EqualValues(t, apierrors.CodeInvoiceNotFound, apierrors.CodeOf(err))
}
