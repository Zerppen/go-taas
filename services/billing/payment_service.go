package billing

import (
	"context"
	"strings"

	"google.golang.org/grpc"

	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
	commonv1 "github.com/go-taas/go-taas/proto/taas/common/v1"

	"github.com/go-taas/go-taas/pkg/config"
	"github.com/go-taas/go-taas/pkg/database"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/server"
)

// paymentRepository lazily wires and returns the payment repository.
func (s *Service) paymentRepository() (*PaymentRepository, error) {
	if s.paymentRepo != nil {
		return s.paymentRepo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.paymentRepo = NewPaymentRepository(db)
	return s.paymentRepo, nil
}

// invoiceRepository lazily wires and returns the invoice repository.
func (s *Service) invoiceRepository() (*InvoiceRepository, error) {
	if s.invoiceRepo != nil {
		return s.invoiceRepo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.invoiceRepo = NewInvoiceRepository(db)
	return s.invoiceRepo, nil
}

// CreatePaymentChannel registers a payment channel (feature-14 FR1.1).
func (s *Service) CreatePaymentChannel(ctx context.Context, req *billingv1.CreatePaymentChannelRequest) (*billingv1.CreatePaymentChannelResponse, error) {
	if err := requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	repo, err := s.paymentRepository()
	if err != nil {
		return nil, err
	}
	ch := &PaymentChannel{
		ID:          strings.TrimSpace(req.GetChannelId()),
		Type:        strings.TrimSpace(req.GetType()),
		DisplayName: strings.TrimSpace(req.GetDisplayName()),
		Enabled:     true,
	}
	if ch.ID == "" || ch.Type == "" || ch.DisplayName == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	switch ch.Type {
	case paymentChannelTypeMock:
		// The mock adapter has no provider configuration.
	case paymentChannelTypeStripe:
		encoded, err := s.encodeStripeChannelConfig(req.GetStripe())
		if err != nil {
			if apierrors.CodeOf(err) != 0 {
				return nil, err
			}
			return nil, apierrors.Wrap(apierrors.CodeInternal, err, "billing: encrypt payment channel config")
		}
		ch.Config = encoded
	case paymentChannelTypeWeChat:
		encoded, err := s.encodeWeChatChannelConfig(req.GetWechat())
		if err != nil {
			if apierrors.CodeOf(err) != 0 {
				return nil, err
			}
			return nil, apierrors.Wrap(apierrors.CodeInternal, err, "billing: encrypt payment channel config")
		}
		ch.Config = encoded
	case paymentChannelTypeAlipay:
		encoded, err := s.encodeAlipayChannelConfig(req.GetAlipay())
		if err != nil {
			if apierrors.CodeOf(err) != 0 {
				return nil, err
			}
			return nil, apierrors.Wrap(apierrors.CodeInternal, err, "billing: encrypt payment channel config")
		}
		ch.Config = encoded
	default:
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	if err := repo.CreateChannel(ctx, ch); err != nil {
		return nil, err
	}
	return &billingv1.CreatePaymentChannelResponse{
		Response: okResponse(),
		Channel:  summarizeChannel(ch),
	}, nil
}

// ListPaymentChannels returns the channel registry (feature-14 FR1.1).
func (s *Service) ListPaymentChannels(ctx context.Context, req *billingv1.ListPaymentChannelsRequest) (*billingv1.ListPaymentChannelsResponse, error) {
	if err := requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	repo, err := s.paymentRepository()
	if err != nil {
		return nil, err
	}
	offset, limit := normalizePagination(req.GetPage())
	rows, total, err := repo.ListChannels(ctx, offset, limit)
	if err != nil {
		return nil, err
	}
	channels := make([]*billingv1.PaymentChannel, 0, len(rows))
	for _, row := range rows {
		channels = append(channels, summarizeChannel(row))
	}
	return &billingv1.ListPaymentChannelsResponse{
		Response: okResponse(),
		Channels: channels,
		PageMeta: &commonv1.PageMeta{Total: total, Offset: int64(offset), Limit: clampInt32(limit)},
	}, nil
}

// EnablePaymentChannel activates a channel (feature-14 FR1.1).
func (s *Service) EnablePaymentChannel(ctx context.Context, req *billingv1.EnablePaymentChannelRequest) (*billingv1.EnablePaymentChannelResponse, error) {
	if err := requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	repo, err := s.paymentRepository()
	if err != nil {
		return nil, err
	}
	ch, err := repo.SetChannelEnabled(ctx, req.GetChannelId(), true)
	if err != nil {
		return nil, err
	}
	return &billingv1.EnablePaymentChannelResponse{Response: okResponse(), Channel: summarizeChannel(ch)}, nil
}

// DisablePaymentChannel pauses a channel (feature-14 FR1.1).
func (s *Service) DisablePaymentChannel(ctx context.Context, req *billingv1.DisablePaymentChannelRequest) (*billingv1.DisablePaymentChannelResponse, error) {
	if err := requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	repo, err := s.paymentRepository()
	if err != nil {
		return nil, err
	}
	ch, err := repo.SetChannelEnabled(ctx, req.GetChannelId(), false)
	if err != nil {
		return nil, err
	}
	return &billingv1.DisablePaymentChannelResponse{Response: okResponse(), Channel: summarizeChannel(ch)}, nil
}

// CreatePaymentIntent creates a payment intent for a prepaid account
// (feature-14 FR1.2).
func (s *Service) CreatePaymentIntent(ctx context.Context, req *billingv1.CreatePaymentIntentRequest) (*billingv1.CreatePaymentIntentResponse, error) {
	if err := requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	amount := req.GetAmountCents()
	if amount <= 0 {
		return nil, apierrors.New(apierrors.CodePaymentIntentInvalid)
	}
	channel := strings.TrimSpace(req.GetChannel())
	if channel == "" {
		return nil, apierrors.New(apierrors.CodePaymentIntentInvalid)
	}
	key := strings.TrimSpace(req.GetIdempotencyKey())
	if key == "" {
		return nil, apierrors.New(apierrors.CodePaymentIntentInvalid)
	}
	payRepo, err := s.paymentRepository()
	if err != nil {
		return nil, err
	}
	channelRow, err := payRepo.FindChannel(ctx, channel)
	if err != nil {
		return nil, err
	}
	if channelRow == nil || !channelRow.Enabled || (channelRow.Type == paymentChannelTypeMock && !s.mockPaymentsEnabled()) {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	switch channelRow.Type {
	case paymentChannelTypeMock, paymentChannelTypeStripe, paymentChannelTypeWeChat, paymentChannelTypeAlipay:
	default:
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	accountRepo, err := s.accountRepository()
	if err != nil {
		return nil, err
	}
	account, err := accountRepo.FindByID(ctx, req.GetAccountId())
	if err != nil {
		return nil, err
	}
	if account == nil {
		return nil, apierrors.New(apierrors.CodeAccountNotFound)
	}
	if account.Mode != AccountModePrepaid {
		return nil, apierrors.New(apierrors.CodePaymentIntentInvalid)
	}
	currency, err := paymentIntentCurrency(account)
	if err != nil {
		return nil, err
	}
	// Idempotent replay: the same key returns the original intent when the
	// request matches, and is rejected when it tries to reuse the key for a
	// different payment. The unique index closes the concurrent-create race.
	intent := &PaymentIntent{
		AccountID:      account.ID,
		AmountCents:    amount,
		Channel:        channel,
		Currency:       currency,
		IdempotencyKey: key,
		Reference:      strings.TrimSpace(req.GetReference()),
	}
	if existing, err := payRepo.FindIntentByIdempotencyKey(ctx, key); err != nil {
		return nil, err
	} else if existing != nil {
		return s.replayPaymentIntent(ctx, channelRow, existing, intent)
	}
	if err := payRepo.CreateIntent(ctx, intent); err != nil {
		if existing, lookupErr := payRepo.FindIntentByIdempotencyKey(ctx, key); lookupErr == nil && existing != nil {
			return s.replayPaymentIntent(ctx, channelRow, existing, intent)
		}
		return nil, err
	}
	if channelRow.Type == paymentChannelTypeMock {
		intent.PayURL = mockPaymentIntentPayURL(intent.ID)
		if err := payRepo.UpdateIntentCheckout(ctx, intent.ID, intent.PayURL, ""); err != nil {
			return nil, err
		}
	} else if err := s.startProviderCheckout(ctx, channelRow, intent); err != nil {
		// Keep the pending row. Retrying the same idempotency key reuses the
		// same intent id and therefore sends the provider the identical checkout
		// parameters, so the provider's idempotency layer can converge on the
		// session of an ambiguous network failure.
		return nil, err
	}
	return &billingv1.CreatePaymentIntentResponse{
		Response: okResponse(),
		Intent:   summarizeIntent(intent),
	}, nil
}

// replayPaymentIntent covers an idempotent create for a real PSP as well. A
// pending row without a checkout URL is the residue of a response lost after
// the provider call; recreate the session with the same idempotency key and
// store the provider's answer. The provider's idempotency layer makes this
// converge on the original session.
func (s *Service) replayPaymentIntent(ctx context.Context, channel *PaymentChannel, existing, requested *PaymentIntent) (*billingv1.CreatePaymentIntentResponse, error) {
	if existing.AccountID != requested.AccountID ||
		existing.AmountCents != requested.AmountCents ||
		existing.Channel != requested.Channel ||
		existing.Reference != requested.Reference {
		return nil, apierrors.New(apierrors.CodePaymentIntentInvalid)
	}
	if channel.Type == paymentChannelTypeMock {
		if existing.PayURL == "" {
			existing.PayURL = mockPaymentIntentPayURL(existing.ID)
			if err := s.paymentRepo.UpdateIntentCheckout(ctx, existing.ID, existing.PayURL, ""); err != nil {
				return nil, err
			}
		}
	} else if existing.Status == IntentStatusPending && existing.PayURL == "" {
		if err := s.startProviderCheckout(ctx, channel, existing); err != nil {
			return nil, err
		}
	}
	return &billingv1.CreatePaymentIntentResponse{
		Response: okResponse(),
		Intent:   summarizeIntent(existing),
	}, nil
}

// startProviderCheckout creates the hosted-checkout session for a pending
// real-channel intent and persists its URL and provider reference.
func (s *Service) startProviderCheckout(ctx context.Context, channel *PaymentChannel, intent *PaymentIntent) error {
	payRepo, err := s.paymentRepository()
	if err != nil {
		return err
	}
	cfg, err := s.runtimeForChannel(channel)
	if err != nil {
		return err
	}
	provider, err := s.providerFor(channel.Type)
	if err != nil {
		return err
	}
	checkout, err := provider.createCheckout(ctx, cfg, &paymentCheckoutRequest{
		IntentID:       intent.ID,
		ChannelID:      channel.ID,
		AmountCents:    intent.AmountCents,
		Currency:       intent.Currency,
		IdempotencyKey: intent.IdempotencyKey,
		Reference:      intent.Reference,
	})
	if err != nil {
		if apierrors.CodeOf(err) != 0 {
			return err
		}
		return apierrors.Wrap(apierrors.CodePaymentProviderError, err, "billing: create payment checkout")
	}
	intent.PayURL = checkout.PayURL
	intent.ProviderRef = checkout.ProviderRef
	return payRepo.UpdateIntentCheckout(ctx, intent.ID, intent.PayURL, intent.ProviderRef)
}

// paymentIntentCurrency picks the currency used to create the provider
// session. The account already carries the platform currency at creation; a
// missing value falls back to the configured platform currency.
func paymentIntentCurrency(account *Account) (string, error) {
	currency := strings.ToUpper(strings.TrimSpace(account.Currency))
	if currency == "" {
		if cfg := config.GetConfig(); cfg != nil {
			currency = strings.ToUpper(strings.TrimSpace(cfg.Billing.Currency))
		}
	}
	if currency == "" {
		return "", apierrors.New(apierrors.CodePaymentIntentInvalid)
	}
	return currency, nil
}

func mockPaymentIntentPayURL(intentID string) string {
	return "/api/v1/admin/billing/payment-intents/" + intentID + ":pay"
}

// PayPaymentIntent completes a payment intent via the mock channel and
// credits the account exactly once (feature-14 FR1.3, AC2). The status
// transition and the ledger credit share one database transaction.
func (s *Service) PayPaymentIntent(ctx context.Context, req *billingv1.PayPaymentIntentRequest) (*billingv1.PayPaymentIntentResponse, error) {
	if err := requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	return s.completePaymentIntent(ctx, req.GetIntentId(), MoneyMovement{Source: SourcePayment})
}

// completePaymentIntent is the shared payment implementation. The movement source
// distinguishes a console/API payment from an auto-recharge top-up.
func (s *Service) completePaymentIntent(ctx context.Context, intentID string, movement MoneyMovement) (*billingv1.PayPaymentIntentResponse, error) {
	payRepo, err := s.paymentRepository()
	if err != nil {
		return nil, err
	}
	intent, err := payRepo.FindIntentByID(ctx, intentID)
	if err != nil {
		return nil, err
	}
	if intent == nil {
		return nil, apierrors.New(apierrors.CodePaymentIntentInvalid)
	}
	channel, err := payRepo.FindChannel(ctx, intent.Channel)
	if err != nil {
		return nil, err
	}
	if channel == nil || !channel.Enabled || channel.Type != paymentChannelTypeMock || !s.mockPaymentsEnabled() {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	paid, err := s.creditPaymentIntent(ctx, intent, movement, false)
	if err != nil {
		return nil, err
	}
	// billing.invoice_paid is reserved for an invoice transitioning to paid;
	// a prepaid top-up is not an invoice, so it publishes no invoice event.
	return &billingv1.PayPaymentIntentResponse{Response: okResponse(), Intent: summarizeIntent(paid)}, nil
}

// creditPaymentIntent marks the intent paid and credits the account with the
// payment-scoped idempotency key in one transaction. provider is true for a
// real PSP callback, whose signed success event may arrive after the intent
// was marked failed/expired; the mock path retains the pending-only rule.
func (s *Service) creditPaymentIntent(ctx context.Context, intent *PaymentIntent, movement MoneyMovement, provider bool) (*PaymentIntent, error) {
	payRepo, err := s.paymentRepository()
	if err != nil {
		return nil, err
	}
	accountRepo, err := s.accountRepository()
	if err != nil {
		return nil, err
	}
	account, err := accountRepo.FindByID(ctx, intent.AccountID)
	if err != nil {
		return nil, err
	}
	if account == nil {
		return nil, apierrors.New(apierrors.CodeAccountNotFound)
	}
	if movement.Note == "" {
		movement.Note = "payment intent " + intent.ID
	}
	var paid *PaymentIntent
	err = database.NewManager(payRepo.db).WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		if provider {
			paid, _, txErr = payRepo.MarkIntentPaidAtomicFromProvider(txCtx, intent)
		} else {
			paid, _, txErr = payRepo.MarkIntentPaidAtomic(txCtx, intent)
		}
		if txErr != nil {
			return txErr
		}
		// Credit with a payment-scoped idempotency key. Running it for a
		// replay converges on the existing ledger row; running it inside the
		// same transaction means a crash can never leave a paid intent
		// without its credit.
		_, _, txErr = accountRepo.Recharge(txCtx, account, intent.AmountCents,
			"payment:"+intent.ID, movement, TransactionTypeRecharge)
		return txErr
	})
	if err != nil {
		return nil, err
	}
	return paid, nil
}

// ListPaymentIntents returns payment intents (feature-14 FR1).
func (s *Service) ListPaymentIntents(ctx context.Context, req *billingv1.ListPaymentIntentsRequest) (*billingv1.ListPaymentIntentsResponse, error) {
	if err := requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	payRepo, err := s.paymentRepository()
	if err != nil {
		return nil, err
	}
	offset, limit := normalizePagination(req.GetPage())
	rows, total, err := payRepo.ListIntents(ctx, req.GetAccountId(), req.GetStatus(), offset, limit)
	if err != nil {
		return nil, err
	}
	intents := make([]*billingv1.PaymentIntent, 0, len(rows))
	for _, row := range rows {
		intents = append(intents, summarizeIntent(row))
	}
	return &billingv1.ListPaymentIntentsResponse{
		Response: okResponse(),
		Intents:  intents,
		PageMeta: &commonv1.PageMeta{Total: total, Offset: int64(offset), Limit: clampInt32(limit)},
	}, nil
}

// summarizeChannel maps a channel row to the proto summary.
func summarizeChannel(ch *PaymentChannel) *billingv1.PaymentChannel {
	webhookPath := ""
	if ch.Type != paymentChannelTypeMock {
		webhookPath = paymentChannelWebhookPath(ch.ID)
	}
	return &billingv1.PaymentChannel{
		ChannelId:   ch.ID,
		Type:        ch.Type,
		DisplayName: ch.DisplayName,
		Enabled:     ch.Enabled,
		CreatedAt:   ch.CreatedAt.Unix(),
		WebhookPath: webhookPath,
	}
}

// summarizeIntent maps an intent row to the proto summary.
func summarizeIntent(in *PaymentIntent) *billingv1.PaymentIntent {
	paidAt := int64(0)
	if in.PaidAt != nil {
		paidAt = in.PaidAt.Unix()
	}
	payURL := ""
	if in.PayURL != "" {
		payURL = in.PayURL
	} else if in.Channel == mockChannelID {
		payURL = mockPaymentIntentPayURL(in.ID)
	}
	return &billingv1.PaymentIntent{
		IntentId:       in.ID,
		AccountId:      in.AccountID,
		AmountCents:    in.AmountCents,
		Channel:        in.Channel,
		Status:         in.Status,
		IdempotencyKey: in.IdempotencyKey,
		Reference:      in.Reference,
		CreatedAt:      in.CreatedAt.Unix(),
		PaidAt:         paidAt,
		PayUrl:         payURL,
		Currency:       in.Currency,
		ProviderRef:    in.ProviderRef,
	}
}

// accountRepository lazily wires and returns the account repository.
func (s *Service) accountRepository() (*AccountRepository, error) {
	if s.accounts != nil {
		return s.accounts, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.accounts = NewAccountRepository(db)
	return s.accounts, nil
}

// AttachToServer implements server.Service (feature-14 adds no new
// gRPC server registration; the RPCs are on BillingService).
var _ = grpc.Server{}
var _ = server.Service(nil)
