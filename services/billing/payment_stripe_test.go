package billing

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-taas/go-taas/pkg/authctx"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
)

const (
	stripeTestSecretKey     = "sk_test_fake_taas_secret"
	stripeTestWebhookSecret = "whsec_fake_taas_webhook"
)

type paymentAdminRoles struct{}

func (paymentAdminRoles) SessionRoles(context.Context) ([]string, error) {
	return []string{authctx.PlatformAdminRole}, nil
}

func paymentAdminContext() context.Context {
	return authctx.WithResolver(context.Background(), paymentAdminRoles{})
}

type capturedStripeRequest struct {
	path   string
	header http.Header
	form   url.Values
}

func newFakeStripeAPI(t *testing.T) (*httptest.Server, *[]capturedStripeRequest) {
	t.Helper()
	var requests []capturedStripeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		requests = append(requests, capturedStripeRequest{
			path:   r.URL.Path,
			header: r.Header.Clone(),
			form:   r.Form,
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"cs_test_fake","url":"https://checkout.stripe.com/c/pay/cs_test_fake","status":"open","payment_status":"unpaid","amount_total":500,"currency":"usd"}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func stripeConfig() *billingv1.StripeChannelConfig {
	return &billingv1.StripeChannelConfig{
		SecretKey:     stripeTestSecretKey,
		WebhookSecret: stripeTestWebhookSecret,
		SuccessUrl:    "https://console.example/admin/billing/payments?checkout=success&session_id={CHECKOUT_SESSION_ID}",
		CancelUrl:     "https://console.example/admin/billing/payments?checkout=cancel",
	}
}

func createStripeChannel(t *testing.T, svc *Service, channelID string) *billingv1.PaymentChannel {
	t.Helper()
	resp, err := svc.CreatePaymentChannel(paymentAdminContext(), &billingv1.CreatePaymentChannelRequest{
		ChannelId:   channelID,
		Type:        paymentChannelTypeStripe,
		DisplayName: "Stripe",
		Stripe:      stripeConfig(),
	})
	require.NoError(t, err)
	return resp.GetChannel()
}

func stripeSignatureHeader(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d.%s", timestamp, string(body))
	return fmt.Sprintf("t=%d,v1=%s", timestamp, hex.EncodeToString(mac.Sum(nil)))
}

func stripeEventBody(eventID, eventType, sessionID, paymentStatus string, amount int64, currency, intentID, channelID string) []byte {
	event := map[string]any{
		"id":   eventID,
		"type": eventType,
		"data": map[string]any{"object": map[string]any{
			"id":                  sessionID,
			"object":              "checkout.session",
			"status":              "complete",
			"payment_status":      paymentStatus,
			"amount_total":        amount,
			"currency":            currency,
			"client_reference_id": intentID,
			"metadata": map[string]any{
				"taas_intent_id":  intentID,
				"taas_channel_id": channelID,
			},
		}},
	}
	body, err := json.Marshal(event)
	if err != nil {
		panic(err)
	}
	return body
}

func postStripeCallback(svc *Service, channelID, signature string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/billing/payment-callbacks/"+channelID, bytes.NewReader(body))
	req.Header.Set("Stripe-Signature", signature)
	rec := httptest.NewRecorder()
	for _, route := range svc.HTTPRoutes() {
		route.Handler.ServeHTTP(rec, req)
	}
	return rec
}

func TestStripeProviderCreateCheckout(t *testing.T) {
	srv, requests := newFakeStripeAPI(t)
	now := time.Now()
	p := newStripeProvider(srv.URL, srv.Client(), func() time.Time { return now })

	checkout, err := p.createCheckout(context.Background(), &paymentChannelRuntime{Stripe: &stripeRuntimeConfig{
		SecretKey:     stripeTestSecretKey,
		WebhookSecret: stripeTestWebhookSecret,
		SuccessURL:    "https://console.example/success",
		CancelURL:     "https://console.example/cancel",
	}}, &paymentCheckoutRequest{
		IntentID:       "intent-1",
		ChannelID:      "stripe-main",
		AmountCents:    500,
		Currency:       "USD",
		IdempotencyKey: "idem-1",
		Reference:      "order-1",
	})
	require.NoError(t, err)
	assert.Equal(t, "cs_test_fake", checkout.ProviderRef)
	assert.Equal(t, "https://checkout.stripe.com/c/pay/cs_test_fake", checkout.PayURL)
	require.Len(t, *requests, 1)

	captured := (*requests)[0]
	assert.Equal(t, "/v1/checkout/sessions", captured.path)
	user, pass, ok := basicAuth(captured.header.Get("Authorization"))
	require.True(t, ok)
	assert.Equal(t, stripeTestSecretKey, user)
	assert.Empty(t, pass)
	assert.Equal(t, "idem-1", captured.header.Get("Idempotency-Key"))
	assert.Equal(t, stripeAPIVersion, captured.header.Get("Stripe-Version"))
	assert.Contains(t, captured.header.Get("Content-Type"), "application/x-www-form-urlencoded")
	assert.Equal(t, "payment", captured.form.Get("mode"))
	assert.Equal(t, "https://console.example/success", captured.form.Get("success_url"))
	assert.Equal(t, "https://console.example/cancel", captured.form.Get("cancel_url"))
	assert.Equal(t, "intent-1", captured.form.Get("client_reference_id"))
	assert.Equal(t, "intent-1", captured.form.Get("metadata[taas_intent_id]"))
	assert.Equal(t, "stripe-main", captured.form.Get("metadata[taas_channel_id]"))
	assert.Equal(t, "usd", captured.form.Get("line_items[0][price_data][currency]"))
	assert.Equal(t, "500", captured.form.Get("line_items[0][price_data][unit_amount]"))
	assert.Equal(t, "1", captured.form.Get("line_items[0][quantity]"))
	assert.NotEmpty(t, captured.form.Get("line_items[0][price_data][product_data][name]"))
}

func TestStripeProviderCreateCheckoutFailureIsWrapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"Invalid API Key provided: sk_test_fake_taas_secret"}}`)
	}))
	t.Cleanup(srv.Close)
	p := newStripeProvider(srv.URL, srv.Client(), time.Now)

	_, err := p.createCheckout(context.Background(), &paymentChannelRuntime{Stripe: &stripeRuntimeConfig{SecretKey: stripeTestSecretKey, SuccessURL: "https://console.example/success"}}, &paymentCheckoutRequest{
		IntentID: "intent-1", AmountCents: 500, Currency: "USD", IdempotencyKey: "idem-1",
	})
	require.Error(t, err)
	assert.EqualValues(t, apierrors.CodePaymentProviderError, apierrors.CodeOf(err))
	assert.NotContains(t, err.Error(), stripeTestSecretKey)
}

func TestStripeProviderRejectsMismatchedCheckoutAmount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"cs_test_bad","url":"https://checkout.stripe.com/c/pay/cs_test_bad","amount_total":499,"currency":"usd"}`)
	}))
	t.Cleanup(srv.Close)
	p := newStripeProvider(srv.URL, srv.Client(), time.Now)

	_, err := p.createCheckout(context.Background(), &paymentChannelRuntime{Stripe: &stripeRuntimeConfig{SecretKey: stripeTestSecretKey, SuccessURL: "https://console.example/success"}}, &paymentCheckoutRequest{
		IntentID: "intent-1", AmountCents: 500, Currency: "USD", IdempotencyKey: "idem-1",
	})
	require.Error(t, err)
	assert.EqualValues(t, apierrors.CodePaymentProviderError, apierrors.CodeOf(err))
}

func TestStripeProviderVerifyCallback(t *testing.T) {
	now := time.Now()
	p := newStripeProvider("http://stripe.invalid", nil, func() time.Time { return now })
	cfg := &paymentChannelRuntime{Stripe: &stripeRuntimeConfig{SecretKey: stripeTestSecretKey, WebhookSecret: stripeTestWebhookSecret}}
	body := stripeEventBody("evt-1", "checkout.session.completed", "cs_test_fake", "paid", 500, "usd", "intent-1", "stripe-main")

	header := http.Header{"Stripe-Signature": []string{stripeSignatureHeader(stripeTestWebhookSecret, now.Unix(), body)}}
	event, err := p.parseCallback(cfg, header, body)
	require.NoError(t, err)
	assert.Equal(t, "evt-1", event.ID)
	assert.Equal(t, paymentCallbackPaid, event.Kind)
	assert.Equal(t, "cs_test_fake", event.ProviderRef)
	assert.Equal(t, "intent-1", event.IntentID)
	assert.Equal(t, "stripe-main", event.ChannelID)
	assert.Equal(t, int64(500), event.AmountCents)
	assert.Equal(t, "USD", event.Currency)

	// Multiple signatures and debug entries are allowed as long as one v1
	// signature matches. v0 is never accepted as proof.
	header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s,v1=%s,v0=deadbeef,secret=whsec_redacted",
		now.Unix(), strings.Repeat("0", 64), stripeSignatureHeader(stripeTestWebhookSecret, now.Unix(), body)[len(fmt.Sprintf("t=%d,v1=", now.Unix())):]))
	_, err = p.parseCallback(cfg, header, body)
	assert.NoError(t, err)

	// Missing or wrong signatures fail.
	_, err = p.parseCallback(cfg, http.Header{}, body)
	assert.Error(t, err)
	header.Set("Stripe-Signature", stripeSignatureHeader("whsec_wrong", now.Unix(), body))
	_, err = p.parseCallback(cfg, header, body)
	assert.Error(t, err)

	// Timestamps outside the five-minute tolerance fail even with a valid
	// signature.
	header.Set("Stripe-Signature", stripeSignatureHeader(stripeTestWebhookSecret, now.Add(-10*time.Minute).Unix(), body))
	_, err = p.parseCallback(cfg, header, body)
	assert.Error(t, err)

	// A completed session whose payment is still processing is not paid yet.
	unpaid := stripeEventBody("evt-2", "checkout.session.completed", "cs_test_fake", "unpaid", 500, "usd", "intent-1", "stripe-main")
	header.Set("Stripe-Signature", stripeSignatureHeader(stripeTestWebhookSecret, now.Unix(), unpaid))
	event, err = p.parseCallback(cfg, header, unpaid)
	require.NoError(t, err)
	assert.Equal(t, paymentCallbackIgnored, event.Kind)

	asyncPaid := stripeEventBody("evt-3", "checkout.session.async_payment_succeeded", "cs_test_fake", "paid", 500, "usd", "intent-1", "stripe-main")
	header.Set("Stripe-Signature", stripeSignatureHeader(stripeTestWebhookSecret, now.Unix(), asyncPaid))
	event, err = p.parseCallback(cfg, header, asyncPaid)
	require.NoError(t, err)
	assert.Equal(t, paymentCallbackPaid, event.Kind)

	asyncFailed := stripeEventBody("evt-4", "checkout.session.async_payment_failed", "cs_test_fake", "unpaid", 500, "usd", "intent-1", "stripe-main")
	header.Set("Stripe-Signature", stripeSignatureHeader(stripeTestWebhookSecret, now.Unix(), asyncFailed))
	event, err = p.parseCallback(cfg, header, asyncFailed)
	require.NoError(t, err)
	assert.Equal(t, paymentCallbackFailed, event.Kind)

	expired := stripeEventBody("evt-5", "checkout.session.expired", "cs_test_fake", "unpaid", 500, "usd", "intent-1", "stripe-main")
	header.Set("Stripe-Signature", stripeSignatureHeader(stripeTestWebhookSecret, now.Unix(), expired))
	event, err = p.parseCallback(cfg, header, expired)
	require.NoError(t, err)
	assert.Equal(t, paymentCallbackExpired, event.Kind)

	other := []byte(`{"id":"evt-6","type":"payment_intent.succeeded","data":{"object":{"id":"pi_1"}}}`)
	header.Set("Stripe-Signature", stripeSignatureHeader(stripeTestWebhookSecret, now.Unix(), other))
	event, err = p.parseCallback(cfg, header, other)
	require.NoError(t, err)
	assert.Equal(t, paymentCallbackIgnored, event.Kind)

	wrongObject := []byte(`{"id":"evt-7","type":"checkout.session.completed","data":{"object":{"id":"pi_1","object":"payment_intent","payment_status":"paid","amount_total":500,"currency":"usd"}}}`)
	header.Set("Stripe-Signature", stripeSignatureHeader(stripeTestWebhookSecret, now.Unix(), wrongObject))
	_, err = p.parseCallback(cfg, header, wrongObject)
	assert.Error(t, err)
}

func TestStripeChannelPaymentFlow(t *testing.T) {
	svc := newPaymentTestService(t)
	srv, requests := newFakeStripeAPI(t)
	svc.SetStripeAPIBaseURL(srv.URL)
	channel := createStripeChannel(t, svc, "stripe-flow")
	assert.Equal(t, "/api/v1/billing/payment-callbacks/stripe-flow", channel.GetWebhookPath())

	var stored PaymentChannel
	require.NoError(t, svc.paymentRepo.db.Where("id = ?", "stripe-flow").First(&stored).Error)
	assert.NotContains(t, stored.Config, stripeTestSecretKey)
	assert.NotContains(t, stored.Config, stripeTestWebhookSecret)

	accID := seedPrepaidAccount(t, svc, "org-1", 1000)
	created, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: "stripe-flow", IdempotencyKey: "stripe-key-1", Reference: "order-1",
	})
	require.NoError(t, err)
	assert.Equal(t, IntentStatusPending, created.GetIntent().GetStatus())
	assert.Equal(t, "USD", created.GetIntent().GetCurrency())
	assert.Equal(t, "https://checkout.stripe.com/c/pay/cs_test_fake", created.GetIntent().GetPayUrl())
	assert.Equal(t, "cs_test_fake", created.GetIntent().GetProviderRef())
	require.Len(t, *requests, 1)

	// Replaying the create key returns the stored intent without creating a
	// second Checkout Session.
	again, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: "stripe-flow", IdempotencyKey: "stripe-key-1", Reference: "order-1",
	})
	require.NoError(t, err)
	assert.Equal(t, created.GetIntent().GetIntentId(), again.GetIntent().GetIntentId())
	assert.Len(t, *requests, 1)

	acc, err := svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), acc.BalanceCents, "creating a real intent must not credit the account")

	// Disabling the channel stops new intents but must not reject the payment
	// callback of an intent that was already created.
	_, err = svc.DisablePaymentChannel(paymentAdminContext(), &billingv1.DisablePaymentChannelRequest{ChannelId: "stripe-flow"})
	require.NoError(t, err)

	body := stripeEventBody("evt-flow-1", "checkout.session.completed", "cs_test_fake", "paid", 500, "usd", created.GetIntent().GetIntentId(), "stripe-flow")
	rec := postStripeCallback(svc, "stripe-flow", stripeSignatureHeader(stripeTestWebhookSecret, time.Now().Unix(), body), body)
	assert.Equal(t, http.StatusOK, rec.Code)

	acc, err = svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1500), acc.BalanceCents)
	intent, err := svc.paymentRepo.FindIntentByID(context.Background(), created.GetIntent().GetIntentId())
	require.NoError(t, err)
	assert.Equal(t, IntentStatusPaid, intent.Status)

	// Duplicate delivery is idempotent.
	rec = postStripeCallback(svc, "stripe-flow", stripeSignatureHeader(stripeTestWebhookSecret, time.Now().Unix(), body), body)
	assert.Equal(t, http.StatusOK, rec.Code)
	acc, err = svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1500), acc.BalanceCents)

	// PayPaymentIntent cannot be used to self-pay a real-channel intent.
	_, err = svc.PayPaymentIntent(paymentAdminContext(), &billingv1.PayPaymentIntentRequest{IntentId: created.GetIntent().GetIntentId()})
	assert.EqualValues(t, apierrors.CodePaymentChannelInvalid, apierrors.CodeOf(err))
}

func TestStripeCallbackRejectsBadSignatureAndMismatchedPayment(t *testing.T) {
	svc := newPaymentTestService(t)
	srv, _ := newFakeStripeAPI(t)
	svc.SetStripeAPIBaseURL(srv.URL)
	createStripeChannel(t, svc, "stripe-check")
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)
	created, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: "stripe-check", IdempotencyKey: "stripe-check-key",
	})
	require.NoError(t, err)
	intentID := created.GetIntent().GetIntentId()
	body := stripeEventBody("evt-check", "checkout.session.completed", "cs_test_fake", "paid", 500, "usd", intentID, "stripe-check")

	bad := postStripeCallback(svc, "stripe-check", stripeSignatureHeader("whsec_wrong", time.Now().Unix(), body), body)
	assert.Equal(t, http.StatusBadRequest, bad.Code)
	acc, err := svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), acc.BalanceCents)

	wrongAmount := stripeEventBody("evt-check", "checkout.session.completed", "cs_test_fake", "paid", 400, "usd", intentID, "stripe-check")
	rec := postStripeCallback(svc, "stripe-check", stripeSignatureHeader(stripeTestWebhookSecret, time.Now().Unix(), wrongAmount), wrongAmount)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	acc, err = svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), acc.BalanceCents)

	rec = postStripeCallback(svc, "stripe-check", stripeSignatureHeader(stripeTestWebhookSecret, time.Now().Unix(), body), body)
	assert.Equal(t, http.StatusOK, rec.Code)
	acc, err = svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1500), acc.BalanceCents)
}

func TestStripeCallbackDelayedPaymentWaitsForSuccess(t *testing.T) {
	svc := newPaymentTestService(t)
	srv, _ := newFakeStripeAPI(t)
	svc.SetStripeAPIBaseURL(srv.URL)
	createStripeChannel(t, svc, "stripe-delayed")
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)
	created, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: "stripe-delayed", IdempotencyKey: "stripe-delayed-key",
	})
	require.NoError(t, err)
	intentID := created.GetIntent().GetIntentId()

	processing := stripeEventBody("evt-delayed-1", "checkout.session.completed", "cs_test_fake", "unpaid", 500, "usd", intentID, "stripe-delayed")
	rec := postStripeCallback(svc, "stripe-delayed", stripeSignatureHeader(stripeTestWebhookSecret, time.Now().Unix(), processing), processing)
	assert.Equal(t, http.StatusOK, rec.Code)
	intent, err := svc.paymentRepo.FindIntentByID(context.Background(), intentID)
	require.NoError(t, err)
	assert.Equal(t, IntentStatusPending, intent.Status)
	acc, err := svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), acc.BalanceCents)

	paid := stripeEventBody("evt-delayed-2", "checkout.session.async_payment_succeeded", "cs_test_fake", "paid", 500, "usd", intentID, "stripe-delayed")
	rec = postStripeCallback(svc, "stripe-delayed", stripeSignatureHeader(stripeTestWebhookSecret, time.Now().Unix(), paid), paid)
	assert.Equal(t, http.StatusOK, rec.Code)
	acc, err = svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1500), acc.BalanceCents)
}

func TestStripeIntentRetriesAfterProviderFailure(t *testing.T) {
	svc := newPaymentTestService(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"type":"api_error","message":"stripe unavailable"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"cs_test_retry","url":"https://checkout.stripe.com/c/pay/cs_test_retry"}`)
	}))
	t.Cleanup(srv.Close)
	svc.SetStripeAPIBaseURL(srv.URL)
	createStripeChannel(t, svc, "stripe-retry")
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)

	_, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: "stripe-retry", IdempotencyKey: "stripe-retry-key",
	})
	require.Error(t, err)
	assert.EqualValues(t, apierrors.CodePaymentProviderError, apierrors.CodeOf(err))
	var count int64
	require.NoError(t, svc.paymentRepo.db.Model(&PaymentIntent{}).Where("idempotency_key = ?", "stripe-retry-key").Count(&count).Error)
	assert.EqualValues(t, 1, count, "the pending intent stays retryable with the same idempotency key")
	var pending PaymentIntent
	require.NoError(t, svc.paymentRepo.db.Where("idempotency_key = ?", "stripe-retry-key").First(&pending).Error)
	assert.Equal(t, IntentStatusPending, pending.Status)
	assert.Empty(t, pending.PayURL)
	acc, err := svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1000), acc.BalanceCents)

	retry, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: "stripe-retry", IdempotencyKey: "stripe-retry-key",
	})
	require.NoError(t, err)
	assert.Equal(t, "https://checkout.stripe.com/c/pay/cs_test_retry", retry.GetIntent().GetPayUrl())
	require.NoError(t, svc.paymentRepo.db.Model(&PaymentIntent{}).Where("idempotency_key = ?", "stripe-retry-key").Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestStripeCallbackAllowsPaidAfterProviderFailureStatus(t *testing.T) {
	svc := newPaymentTestService(t)
	srv, _ := newFakeStripeAPI(t)
	svc.SetStripeAPIBaseURL(srv.URL)
	createStripeChannel(t, svc, "stripe-fail-then-paid")
	accID := seedPrepaidAccount(t, svc, "org-1", 1000)
	created, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: accID, AmountCents: 500, Channel: "stripe-fail-then-paid", IdempotencyKey: "stripe-fail-then-paid-key",
	})
	require.NoError(t, err)
	intentID := created.GetIntent().GetIntentId()

	failed := stripeEventBody("evt-fail", "checkout.session.async_payment_failed", "cs_test_fake", "unpaid", 500, "usd", intentID, "stripe-fail-then-paid")
	rec := postStripeCallback(svc, "stripe-fail-then-paid", stripeSignatureHeader(stripeTestWebhookSecret, time.Now().Unix(), failed), failed)
	assert.Equal(t, http.StatusOK, rec.Code)
	intent, err := svc.paymentRepo.FindIntentByID(context.Background(), intentID)
	require.NoError(t, err)
	assert.Equal(t, IntentStatusFailed, intent.Status)

	paid := stripeEventBody("evt-paid", "checkout.session.async_payment_succeeded", "cs_test_fake", "paid", 500, "usd", intentID, "stripe-fail-then-paid")
	rec = postStripeCallback(svc, "stripe-fail-then-paid", stripeSignatureHeader(stripeTestWebhookSecret, time.Now().Unix(), paid), paid)
	assert.Equal(t, http.StatusOK, rec.Code)
	intent, err = svc.paymentRepo.FindIntentByID(context.Background(), intentID)
	require.NoError(t, err)
	assert.Equal(t, IntentStatusPaid, intent.Status)
	acc, err := svc.accounts.FindByID(context.Background(), accID)
	require.NoError(t, err)
	assert.Equal(t, int64(1500), acc.BalanceCents)
}

func TestStripeAmountConversion(t *testing.T) {
	amount, err := stripeMinorAmount("USD", 1234)
	require.NoError(t, err)
	assert.Equal(t, int64(1234), amount)
	assert.Equal(t, int64(1234), stripeCentsFromMinor("USD", 1234))

	// 500.00 JPY in the platform's cents representation is 500 JPY in
	// Stripe's zero-decimal API.
	amount, err = stripeMinorAmount("JPY", 50000)
	require.NoError(t, err)
	assert.Equal(t, int64(500), amount)
	assert.Equal(t, int64(50000), stripeCentsFromMinor("JPY", 500))

	_, err = stripeMinorAmount("JPY", 5050)
	assert.EqualValues(t, apierrors.CodePaymentIntentInvalid, apierrors.CodeOf(err))
}

func TestCreateStripeChannelValidatesConfiguration(t *testing.T) {
	svc := newPaymentTestService(t)
	newRequest := func(channelID string) *billingv1.CreatePaymentChannelRequest {
		return &billingv1.CreatePaymentChannelRequest{
			ChannelId:   channelID,
			Type:        paymentChannelTypeStripe,
			DisplayName: "Stripe",
			Stripe: &billingv1.StripeChannelConfig{
				SecretKey:     stripeTestSecretKey,
				WebhookSecret: stripeTestWebhookSecret,
				SuccessUrl:    "https://console.example/success",
			},
		}
	}
	cases := []struct {
		name string
		mut  func(*billingv1.CreatePaymentChannelRequest)
	}{
		{"missing stripe config", func(r *billingv1.CreatePaymentChannelRequest) { r.Stripe = nil }},
		{"missing secret key", func(r *billingv1.CreatePaymentChannelRequest) { r.Stripe.SecretKey = " " }},
		{"publishable key", func(r *billingv1.CreatePaymentChannelRequest) { r.Stripe.SecretKey = "pk_test_not_a_secret" }},
		{"missing webhook secret", func(r *billingv1.CreatePaymentChannelRequest) { r.Stripe.WebhookSecret = "" }},
		{"invalid webhook secret", func(r *billingv1.CreatePaymentChannelRequest) { r.Stripe.WebhookSecret = "not-a-whsec" }},
		{"missing success url", func(r *billingv1.CreatePaymentChannelRequest) { r.Stripe.SuccessUrl = "" }},
		{"invalid success url", func(r *billingv1.CreatePaymentChannelRequest) { r.Stripe.SuccessUrl = "not-a-url" }},
		{"invalid cancel url", func(r *billingv1.CreatePaymentChannelRequest) { r.Stripe.CancelUrl = "ftp://console.example/cancel" }},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := newRequest(fmt.Sprintf("stripe-bad-%d", i))
			tc.mut(req)
			_, err := svc.CreatePaymentChannel(paymentAdminContext(), req)
			assert.EqualValues(t, apierrors.CodePaymentChannelInvalid, apierrors.CodeOf(err))
		})
	}

	_, err := svc.CreatePaymentChannel(paymentAdminContext(), &billingv1.CreatePaymentChannelRequest{
		ChannelId: "stripe-unknown", Type: "paypal", DisplayName: "PayPal",
	})
	assert.EqualValues(t, apierrors.CodePaymentChannelInvalid, apierrors.CodeOf(err))

	// The mock channel still needs no provider configuration.
	_, err = svc.CreatePaymentChannel(paymentAdminContext(), &billingv1.CreatePaymentChannelRequest{
		ChannelId: "mock-2", Type: paymentChannelTypeMock, DisplayName: "Mock 2",
	})
	require.NoError(t, err)
}

func TestCreateStripeChannelRequiresPlatformAdmin(t *testing.T) {
	svc := newPaymentTestService(t)
	_, err := svc.CreatePaymentChannel(context.Background(), &billingv1.CreatePaymentChannelRequest{
		ChannelId: "stripe-forbidden", Type: paymentChannelTypeStripe, DisplayName: "Stripe", Stripe: stripeConfig(),
	})
	assert.EqualValues(t, apierrors.CodeForbidden, apierrors.CodeOf(err))
}

func basicAuth(header string) (string, string, bool) {
	if !strings.HasPrefix(header, "Basic ") {
		return "", "", false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(header, "Basic "))
	if err != nil {
		return "", "", false
	}
	parts := strings.SplitN(string(raw), ":", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[0], parts[1], true
}
