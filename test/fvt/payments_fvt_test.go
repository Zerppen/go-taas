package fvt

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/go-taas/go-taas/pkg/authctx"
	"github.com/go-taas/go-taas/pkg/config"
	grpcmiddleware "github.com/go-taas/go-taas/pkg/grpcmiddleware"
	"github.com/go-taas/go-taas/pkg/server"
	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
	"github.com/go-taas/go-taas/services/billing"
)

const (
	fvtStripeSecretKey     = "sk_test_fvt_taas"
	fvtStripeWebhookSecret = "whsec_fvt_taas"
)

type platformAdminRoles struct{}

func (platformAdminRoles) SessionRoles(context.Context) ([]string, error) {
	return []string{authctx.PlatformAdminRole}, nil
}

type paymentsFVTServer struct {
	db  *gorm.DB
	svc *billing.Service
	url string
}

func newPaymentsFVTServer(t *testing.T) *paymentsFVTServer {
	t.Helper()
	cfg := &config.Configuration{}
	cfg.Billing.Currency = "USD"
	config.SetConfigForTest(cfg)
	t.Cleanup(func() { config.SetConfigForTest(&config.Configuration{}) })

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, billing.MigrateSchemaForFVT(db))
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})

	grpcSrv := grpc.NewServer(grpc.ChainUnaryInterceptor(
		grpcmiddleware.UnaryServerInterceptor(),
		grpcmiddleware.SessionRolesInterceptor(platformAdminRoles{}),
	))
	t.Cleanup(grpcSrv.Stop)
	svc := billing.NewForFVT(db, nil)
	billingv1.RegisterBillingServiceServer(grpcSrv, svc)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	go func() { _ = grpcSrv.Serve(ln) }()

	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	mux := runtime.NewServeMux(runtime.WithIncomingHeaderMatcher(server.FVTHeaderMatcher))
	require.NoError(t, billingv1.RegisterBillingServiceHandler(context.Background(), mux, conn))
	require.NoError(t, server.RegisterServiceHTTPRoutes(mux, svc))
	gw := httptest.NewServer(mux)
	t.Cleanup(gw.Close)
	return &paymentsFVTServer{db: db, svc: svc, url: gw.URL}
}

func (e *paymentsFVTServer) call(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.url+path, rdr)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return resp.StatusCode, out
}

func TestFVTPaymentChannelStripeCallback(t *testing.T) {
	env := newPaymentsFVTServer(t)
	stripeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/checkout/sessions" {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"cs_test_fvt","url":"https://checkout.stripe.com/c/pay/cs_test_fvt","status":"open","payment_status":"unpaid","amount_total":500,"currency":"usd"}`)
	}))
	t.Cleanup(stripeSrv.Close)
	env.svc.SetStripeAPIBaseURL(stripeSrv.URL)

	acct := &billing.Account{
		ID: "acc-fvt-stripe", OrganizationID: "org-fvt", Mode: billing.AccountModePrepaid,
		BalanceCents: 1000, Currency: "USD",
	}
	require.NoError(t, env.db.Create(acct).Error)

	code, createdChannel := env.call(t, http.MethodPost, "/api/v1/admin/billing/payment-channels", map[string]any{
		"channelId": "stripe-fvt", "type": "stripe", "displayName": "Stripe FVT",
		"stripe": map[string]any{
			"secretKey":     fvtStripeSecretKey,
			"webhookSecret": fvtStripeWebhookSecret,
			"successUrl":    "https://console.fvt/admin/billing/payments?checkout=success&session_id={CHECKOUT_SESSION_ID}",
			"cancelUrl":     "https://console.fvt/admin/billing/payments?checkout=cancel",
		},
	})
	require.Equal(t, http.StatusOK, code)
	channel := createdChannel["channel"].(map[string]any)
	assert.Equal(t, "/api/v1/billing/payment-callbacks/stripe-fvt", channel["webhookPath"])

	code, listed := env.call(t, http.MethodGet, "/api/v1/admin/billing/payment-channels", nil)
	require.Equal(t, http.StatusOK, code)
	channels, ok := listed["channels"].([]any)
	require.True(t, ok)
	require.Len(t, channels, 1)
	assert.Equal(t, "stripe-fvt", channels[0].(map[string]any)["channelId"])
	assert.Equal(t, "/api/v1/billing/payment-callbacks/stripe-fvt", channels[0].(map[string]any)["webhookPath"])

	code, createdIntent := env.call(t, http.MethodPost, "/api/v1/admin/billing/payment-intents", map[string]any{
		"accountId": acct.ID, "amountCents": 500, "channel": "stripe-fvt", "idempotencyKey": "fvt-stripe-key",
	})
	require.Equal(t, http.StatusOK, code)
	intent := createdIntent["intent"].(map[string]any)
	assert.Equal(t, "pending", intent["status"])
	assert.Equal(t, "https://checkout.stripe.com/c/pay/cs_test_fvt", intent["payUrl"])
	assert.Equal(t, "USD", intent["currency"])
	intentID := intent["intentId"].(string)

	event := stripeFVTEvent("fvt-evt-1", "checkout.session.completed", "cs_test_fvt", "paid", intentID, "stripe-fvt")
	raw, err := json.Marshal(event)
	require.NoError(t, err)
	sig := fvtStripeSignature(fvtStripeWebhookSecret, time.Now().Unix(), raw)
	req, err := http.NewRequest(http.MethodPost, env.url+"/api/v1/billing/payment-callbacks/stripe-fvt", bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Stripe-Signature", sig)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()

	var stored billing.PaymentIntent
	require.NoError(t, env.db.Where("id = ?", intentID).First(&stored).Error)
	assert.Equal(t, billing.IntentStatusPaid, stored.Status)
	var credited billing.Account
	require.NoError(t, env.db.Where("id = ?", acct.ID).First(&credited).Error)
	assert.Equal(t, int64(1500), credited.BalanceCents)

	// The same signed event replayed is idempotent.
	raw, err = json.Marshal(event)
	require.NoError(t, err)
	req, err = http.NewRequest(http.MethodPost, env.url+"/api/v1/billing/payment-callbacks/stripe-fvt", bytes.NewReader(raw))
	require.NoError(t, err)
	req.Header.Set("Stripe-Signature", fvtStripeSignature(fvtStripeWebhookSecret, time.Now().Unix(), raw))
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	_ = resp.Body.Close()
	require.NoError(t, env.db.Where("id = ?", acct.ID).First(&credited).Error)
	assert.Equal(t, int64(1500), credited.BalanceCents)
}

func TestFVTPaymentCallbackRejectsInvalidSignature(t *testing.T) {
	env := newPaymentsFVTServer(t)
	require.NoError(t, env.db.Create(&billing.Account{
		ID: "acc-fvt-bad", OrganizationID: "org-fvt", Mode: billing.AccountModePrepaid,
		BalanceCents: 1000, Currency: "USD",
	}).Error)
	// Use the real service only to create the encrypted channel; the callback
	// test deliberately never reaches the Stripe API.
	env.svc.SetStripeAPIBaseURL("http://127.0.0.1:1")
	code, _ := env.call(t, http.MethodPost, "/api/v1/admin/billing/payment-channels", map[string]any{
		"channelId": "stripe-bad-fvt", "type": "stripe", "displayName": "Stripe Bad FVT",
		"stripe": map[string]any{
			"secretKey": fvtStripeSecretKey, "webhookSecret": fvtStripeWebhookSecret,
			"successUrl": "https://console.fvt/success",
		},
	})
	require.Equal(t, http.StatusOK, code)
	body := []byte(`{"id":"evt-bad","type":"checkout.session.completed","data":{"object":{"id":"cs_bad","payment_status":"paid","amount_total":500,"currency":"usd"}}}`)
	req, err := http.NewRequest(http.MethodPost, env.url+"/api/v1/billing/payment-callbacks/stripe-bad-fvt", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Stripe-Signature", "t=1,v1=deadbeef")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func stripeFVTEvent(eventID, eventType, sessionID, paymentStatus, intentID, channelID string) map[string]any {
	return map[string]any{
		"id": eventID, "type": eventType,
		"data": map[string]any{"object": map[string]any{
			"id": sessionID, "object": "checkout.session", "status": "complete",
			"payment_status": paymentStatus, "amount_total": 500, "currency": "usd",
			"client_reference_id": intentID,
			"metadata":            map[string]any{"taas_intent_id": intentID, "taas_channel_id": channelID},
		}},
	}
}

func fvtStripeSignature(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "%d.%s", timestamp, string(body))
	return fmt.Sprintf("t=%d,v1=%s", timestamp, hex.EncodeToString(mac.Sum(nil)))
}
