package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
)

const (
	stripeAPIBaseURL = "https://api.stripe.com"
	// stripeAPIVersion pins the API version used to create Checkout Sessions
	// (the version documented by Stripe's API reference at implementation
	// time). Event payloads are verified by stable, documented fields.
	stripeAPIVersion       = "2026-12-16.endive"
	stripeWebhookTolerance = 5 * time.Minute
	stripeWebhookMaxBody   = 1 << 20 // 1 MiB; a Checkout event is far smaller.
)

// stripeProvider implements Checkout Sessions and Stripe's documented
// webhook-signature verification.
type stripeProvider struct {
	baseURL string
	client  *http.Client
	now     func() time.Time
}

func newStripeProvider(baseURL string, client *http.Client, now func() time.Time) *stripeProvider {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &stripeProvider{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  client,
		now:     now,
	}
}

type stripeCheckoutSession struct {
	ID            string `json:"id"`
	URL           string `json:"url"`
	Status        string `json:"status"`
	PaymentStatus string `json:"payment_status"`
	AmountTotal   int64  `json:"amount_total"`
	Currency      string `json:"currency"`
}

type stripeAPIError struct {
	Error struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
		Param   string `json:"param"`
	} `json:"error"`
}

// createCheckout calls POST /v1/checkout/sessions in payment mode. The
// caller-supplied idempotency key is sent as Stripe's Idempotency-Key so a
// retried intent creation converges on one Checkout Session.
func (p *stripeProvider) createCheckout(ctx context.Context, cfg *paymentChannelRuntime, req *paymentCheckoutRequest) (*paymentCheckout, error) {
	stripeCfg := cfg.Stripe
	if stripeCfg == nil || stripeCfg.SecretKey == "" || stripeCfg.SuccessURL == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	amount, err := stripeMinorAmount(req.Currency, req.AmountCents)
	if err != nil {
		return nil, apierrors.New(apierrors.CodePaymentIntentInvalid)
	}
	form := url.Values{}
	form.Set("mode", "payment")
	form.Set("success_url", stripeCfg.SuccessURL)
	if stripeCfg.CancelURL != "" {
		form.Set("cancel_url", stripeCfg.CancelURL)
	}
	form.Set("client_reference_id", req.IntentID)
	form.Set("metadata[taas_intent_id]", req.IntentID)
	form.Set("metadata[taas_channel_id]", req.ChannelID)
	if req.Reference != "" {
		form.Set("metadata[taas_reference]", req.Reference)
	}
	form.Set("line_items[0][price_data][currency]", strings.ToLower(req.Currency))
	form.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(amount, 10))
	form.Set("line_items[0][price_data][product_data][name]", "Taas prepaid balance top-up")
	form.Set("line_items[0][quantity]", "1")

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/checkout/sessions", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "stripe: build checkout session request")
	}
	httpReq.SetBasicAuth(stripeCfg.SecretKey, "")
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Idempotency-Key", req.IdempotencyKey)
	httpReq.Header.Set("Stripe-Version", stripeAPIVersion)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "stripe: checkout session request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "stripe: read checkout session response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr stripeAPIError
		_ = json.Unmarshal(body, &apiErr)
		safeMessage := sanitizeStripeMessage(apiErr.Error.Message, stripeCfg.SecretKey)
		logger.S().Warnw("billing: stripe checkout session failed",
			"status", resp.StatusCode,
			"type", apiErr.Error.Type,
			"code", apiErr.Error.Code,
			"param", apiErr.Error.Param,
			"message", safeMessage)
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError,
			fmt.Errorf("stripe: checkout session rejected (status %d)", resp.StatusCode),
			"stripe: checkout session rejected")
	}
	var session stripeCheckoutSession
	if err := json.Unmarshal(body, &session); err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "stripe: decode checkout session")
	}
	if session.ID == "" || session.URL == "" {
		return nil, apierrors.New(apierrors.CodePaymentProviderError)
	}
	if session.AmountTotal != 0 && session.AmountTotal != amount {
		return nil, apierrors.Newf(apierrors.CodePaymentProviderError, "stripe: checkout session amount does not match the intent")
	}
	if session.Currency != "" && !strings.EqualFold(session.Currency, req.Currency) {
		return nil, apierrors.Newf(apierrors.CodePaymentProviderError, "stripe: checkout session currency does not match the intent")
	}
	return &paymentCheckout{PayURL: session.URL, ProviderRef: session.ID}, nil
}

// sanitizeStripeMessage removes the presented secret key from a provider
// message before it is logged. Stripe may echo a (partially) invalid key.
func sanitizeStripeMessage(message, secret string) string {
	if message == "" {
		return ""
	}
	if secret != "" {
		message = strings.ReplaceAll(message, secret, "[redacted]")
	}
	// Keep log lines bounded even if the provider returns a long message.
	if len(message) > 512 {
		message = message[:512]
	}
	return message
}

// stripeEvent is the subset of a snapshot Event object the adapter needs.
type stripeEvent struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Data struct {
		Object stripeEventObject `json:"object"`
	} `json:"data"`
}

type stripeEventObject struct {
	ID                string            `json:"id"`
	Object            string            `json:"object"`
	Status            string            `json:"status"`
	PaymentStatus     string            `json:"payment_status"`
	AmountTotal       int64             `json:"amount_total"`
	Currency          string            `json:"currency"`
	ClientReferenceID string            `json:"client_reference_id"`
	Metadata          map[string]string `json:"metadata"`
}

// parseCallback verifies Stripe's Stripe-Signature header over the raw body
// and maps the event to a payment transition. Signature construction follows
// https://docs.stripe.com/webhooks#verify-manually: signed_payload is
// "<timestamp>.<raw body>", HMAC-SHA256 with the endpoint's whsec_ secret,
// constant-time comparison against every v1 entry, and a five-minute timestamp
// tolerance. Unknown event types are acknowledged as ignored events.
func (p *stripeProvider) parseCallback(cfg *paymentChannelRuntime, header http.Header, body []byte) (*paymentCallbackEvent, error) {
	stripeCfg := cfg.Stripe
	if stripeCfg == nil || stripeCfg.WebhookSecret == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	if err := verifyStripeSignature(header.Get("Stripe-Signature"), body, stripeCfg.WebhookSecret, p.now()); err != nil {
		return nil, err
	}
	var event stripeEvent
	if err := json.Unmarshal(body, &event); err != nil {
		return nil, fmt.Errorf("stripe: invalid event payload: %w", err)
	}
	out := &paymentCallbackEvent{
		ID:       event.ID,
		Kind:     paymentCallbackIgnored,
		Currency: strings.ToUpper(event.Data.Object.Currency),
		IntentID: event.Data.Object.ClientReferenceID,
	}
	if event.Data.Object.Metadata != nil {
		if v := event.Data.Object.Metadata["taas_intent_id"]; v != "" {
			out.IntentID = v
		}
		out.ChannelID = event.Data.Object.Metadata["taas_channel_id"]
	}
	if event.ID == "" {
		return nil, errors.New("stripe: event id missing")
	}
	switch event.Type {
	case "checkout.session.completed":
		if event.Data.Object.PaymentStatus == "paid" {
			out.Kind = paymentCallbackPaid
		}
	case "checkout.session.async_payment_succeeded":
		if event.Data.Object.PaymentStatus == "paid" {
			out.Kind = paymentCallbackPaid
		}
	case "checkout.session.async_payment_failed":
		out.Kind = paymentCallbackFailed
	case "checkout.session.expired":
		out.Kind = paymentCallbackExpired
	}
	if out.Kind != paymentCallbackIgnored {
		if event.Data.Object.Object != "checkout.session" {
			return nil, errors.New("stripe: event object is not checkout.session")
		}
		if event.Data.Object.ID == "" {
			return nil, errors.New("stripe: event session id missing")
		}
		out.ProviderRef = event.Data.Object.ID
		out.AmountCents = stripeCentsFromMinor(out.Currency, event.Data.Object.AmountTotal)
	}
	return out, nil
}

func verifyStripeSignature(signatureHeader string, body []byte, secret string, now time.Time) error {
	if signatureHeader == "" {
		return errors.New("stripe: missing Stripe-Signature header")
	}
	var timestamp int64
	var signatures []string
	for _, entry := range strings.Split(signatureHeader, ",") {
		pair := strings.SplitN(strings.TrimSpace(entry), "=", 2)
		if len(pair) != 2 {
			continue
		}
		switch pair[0] {
		case "t":
			parsed, err := strconv.ParseInt(pair[1], 10, 64)
			if err != nil {
				return errors.New("stripe: invalid signature timestamp")
			}
			timestamp = parsed
		case "v1":
			signatures = append(signatures, pair[1])
		}
		// v0 and the secret/destination/payload debug entries are not
		// authenticated and are deliberately ignored.
	}
	if timestamp == 0 || len(signatures) == 0 {
		return errors.New("stripe: signature header missing t or v1")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(strconv.FormatInt(timestamp, 10) + "." + string(body)))
	expected := hex.EncodeToString(mac.Sum(nil))
	matched := false
	for _, candidate := range signatures {
		if hmac.Equal([]byte(candidate), []byte(expected)) {
			matched = true
			break
		}
	}
	if !matched {
		return errors.New("stripe: invalid signature")
	}
	delta := now.Sub(time.Unix(timestamp, 0))
	if delta < 0 {
		delta = -delta
	}
	if delta > stripeWebhookTolerance {
		return errors.New("stripe: signature timestamp outside tolerance")
	}
	return nil
}

var stripeZeroDecimalCurrencies = map[string]struct{}{
	"BIF": {}, "CLP": {}, "DJF": {}, "GNF": {}, "JPY": {}, "KMF": {},
	"KRW": {}, "MGA": {}, "PYG": {}, "RWF": {}, "UGX": {}, "VND": {},
	"VUV": {}, "XAF": {}, "XOF": {}, "XPF": {},
}

// stripeMinorAmount converts the platform's cents representation into the
// minor unit Stripe expects. Stripe's two-decimal currencies use the same
// unit, while its zero-decimal currencies require whole units.
func stripeMinorAmount(currency string, amountCents int64) (int64, error) {
	if _, zero := stripeZeroDecimalCurrencies[strings.ToUpper(currency)]; zero {
		if amountCents%100 != 0 {
			return 0, apierrors.New(apierrors.CodePaymentIntentInvalid)
		}
		return amountCents / 100, nil
	}
	return amountCents, nil
}

// stripeCentsFromMinor is the inverse of stripeMinorAmount for callback
// amount verification.
func stripeCentsFromMinor(currency string, amount int64) int64 {
	if _, zero := stripeZeroDecimalCurrencies[strings.ToUpper(currency)]; zero {
		if amount > math.MaxInt64/100 {
			return math.MaxInt64
		}
		return amount * 100
	}
	return amount
}
