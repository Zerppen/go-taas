package billing

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
)

const (
	testWechatAPIv3Key = "0123456789abcdef0123456789abcdef"
)

func testRSAPair(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	privatePEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	publicDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	require.NoError(t, err)
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}))
	return key, privatePEM, publicPEM
}

func testCertificate(t *testing.T, key *rsa.PrivateKey) (string, string) {
	t.Helper()
	serial := big.NewInt(0x1234)
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "WeChat Pay test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), serial.Text(16)
}

type wechatTestConfig struct {
	merchantKey    *rsa.PrivateKey
	privatePEM     string
	platformKey    *rsa.PrivateKey
	certPEM        string
	platformSerial string
}

func newWechatTestConfig(t *testing.T) *wechatTestConfig {
	t.Helper()
	merchantKey, privatePEM, _ := testRSAPair(t)
	platformKey, _, _ := testRSAPair(t)
	certPEM, serial := testCertificate(t, platformKey)
	return &wechatTestConfig{
		merchantKey:    merchantKey,
		privatePEM:     privatePEM,
		platformKey:    platformKey,
		certPEM:        certPEM,
		platformSerial: serial,
	}
}

func (c *wechatTestConfig) protoConfig() *billingv1.WeChatChannelConfig {
	_, privatePEM, _ := testRSAPairFromKey(c.merchantKey)
	return &billingv1.WeChatChannelConfig{
		AppId:               "wx-app-id",
		MchId:               "wx-mch-id",
		MerchantSerialNo:    "MERCHANT-SERIAL",
		MerchantPrivateKey:  privatePEM,
		ApiV3Key:            testWechatAPIv3Key,
		PlatformSerialNo:    c.platformSerial,
		PlatformCertificate: c.certPEM,
		NotifyUrl:           "https://console.example/api/v1/billing/payment-callbacks/wechat",
	}
}

func testRSAPairFromKey(key *rsa.PrivateKey) (*rsa.PublicKey, string, string) {
	privatePEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	publicDER, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	publicPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}))
	return &key.PublicKey, privatePEM, publicPEM
}

func (c *wechatTestConfig) runtimeConfig() *weChatRuntimeConfig {
	_, privatePEM, _ := testRSAPairFromKey(c.merchantKey)
	return &weChatRuntimeConfig{
		AppID:               "wx-app-id",
		MchID:               "wx-mch-id",
		MerchantSerialNo:    "MERCHANT-SERIAL",
		MerchantPrivateKey:  privatePEM,
		APIV3Key:            testWechatAPIv3Key,
		PlatformSerialNo:    c.platformSerial,
		PlatformCertificate: c.certPEM,
		NotifyURL:           "https://console.example/api/v1/billing/payment-callbacks/wechat",
	}
}

type capturedWechatRequest struct {
	path   string
	header http.Header
	body   []byte
}

func wechatAuthParams(header string) map[string]string {
	out := map[string]string{}
	header = strings.TrimPrefix(header, "WECHATPAY2-SHA256-RSA2048 ")
	for _, entry := range strings.Split(header, ",") {
		parts := strings.SplitN(strings.TrimSpace(entry), "=", 2)
		if len(parts) != 2 {
			continue
		}
		out[parts[0]] = strings.Trim(parts[1], `"`)
	}
	return out
}

func newFakeWechatAPI(t *testing.T) (*httptest.Server, *[]capturedWechatRequest) {
	t.Helper()
	var requests []capturedWechatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, capturedWechatRequest{path: r.URL.Path, header: r.Header.Clone(), body: body})
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"code_url":"weixin://wxpay/bizpayurl?pr=test"}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func TestWechatProviderCreateCheckout(t *testing.T) {
	cfg := newWechatTestConfig(t)
	srv, requests := newFakeWechatAPI(t)
	p := newWeChatProvider(srv.URL, srv.Client(), time.Now)
	intentID := "11111111-2222-3333-4444-555555555555"

	checkout, err := p.createCheckout(context.Background(), &paymentChannelRuntime{WeChat: cfg.runtimeConfig()}, &paymentCheckoutRequest{
		IntentID: intentID, ChannelID: "wechat-main", AmountCents: 500, Currency: "CNY", IdempotencyKey: "idem-1",
	})
	require.NoError(t, err)
	assert.Equal(t, "weixin://wxpay/bizpayurl?pr=test", checkout.PayURL)
	assert.Equal(t, wechatOutTradeNo(intentID), checkout.ProviderRef)
	require.Len(t, *requests, 1)

	req := (*requests)[0]
	assert.Equal(t, wechatNativePath, req.path)
	auth := wechatAuthParams(req.header.Get("Authorization"))
	assert.Equal(t, "wx-mch-id", auth["mchid"])
	assert.Equal(t, "MERCHANT-SERIAL", auth["serial_no"])
	assert.NotEmpty(t, auth["nonce_str"])
	message := "POST\n" + wechatNativePath + "\n" + auth["timestamp"] + "\n" + auth["nonce_str"] + "\n" + string(req.body) + "\n"
	require.NoError(t, rsaVerifySHA256(&cfg.merchantKey.PublicKey, []byte(message), auth["signature"]))

	var payload wechatNativeRequest
	require.NoError(t, json.Unmarshal(req.body, &payload))
	assert.Equal(t, "wx-app-id", payload.AppID)
	assert.Equal(t, "wx-mch-id", payload.MchID)
	assert.Equal(t, wechatOutTradeNo(intentID), payload.OutTradeNo)
	assert.Equal(t, int64(500), payload.Amount.Total)
	assert.Equal(t, "CNY", payload.Amount.Currency)
	assert.Equal(t, "https://console.example/api/v1/billing/payment-callbacks/wechat", payload.NotifyURL)
}

func TestWechatProviderRejectsNonCNY(t *testing.T) {
	cfg := newWechatTestConfig(t)
	p := newWeChatProvider("https://api.mch.weixin.qq.com", nil, time.Now)
	_, err := p.createCheckout(context.Background(), &paymentChannelRuntime{WeChat: cfg.runtimeConfig()}, &paymentCheckoutRequest{
		IntentID: "intent-1", AmountCents: 500, Currency: "USD",
	})
	assert.EqualValues(t, apierrors.CodePaymentIntentInvalid, apierrors.CodeOf(err))
}

func wechatCallback(t *testing.T, cfg *wechatTestConfig, now time.Time, intentID string, amount int64) ([]byte, http.Header) {
	t.Helper()
	transaction, err := json.Marshal(map[string]any{
		"appid": "wx-app-id", "mchid": "wx-mch-id", "out_trade_no": wechatOutTradeNo(intentID),
		"transaction_id": "wx-transaction-1", "trade_state": "SUCCESS",
		"amount": map[string]any{"total": amount, "currency": "CNY", "payer_total": amount},
	})
	require.NoError(t, err)
	block, err := aesGCMBlock(testWechatAPIv3Key)
	require.NoError(t, err)
	nonce := "0123456789ab"
	ciphertext := block.Seal(nil, []byte(nonce), transaction, []byte("transaction"))
	body, err := json.Marshal(map[string]any{
		"id": "evt-1", "event_type": "TRANSACTION.SUCCESS", "resource_type": "encrypt-resource",
		"resource": map[string]any{
			"algorithm": "AEAD_AES_256_GCM", "ciphertext": base64.StdEncoding.EncodeToString(ciphertext),
			"nonce": nonce, "associated_data": "transaction",
		},
	})
	require.NoError(t, err)
	timestamp := strconv.FormatInt(now.Unix(), 10)
	nonceHeader := "callback-nonce"
	signature, err := rsaSignSHA256(cfg.platformKey, []byte(timestamp+"\n"+nonceHeader+"\n"+string(body)+"\n"))
	require.NoError(t, err)
	header := http.Header{}
	header.Set("Wechatpay-Timestamp", timestamp)
	header.Set("Wechatpay-Nonce", nonceHeader)
	header.Set("Wechatpay-Serial", cfg.platformSerial)
	header.Set("Wechatpay-Signature", signature)
	return body, header
}

func TestWechatProviderParseCallback(t *testing.T) {
	cfg := newWechatTestConfig(t)
	now := time.Now()
	body, header := wechatCallback(t, cfg, now, "intent-1", 500)
	p := newWeChatProvider("https://api.mch.weixin.qq.com", nil, func() time.Time { return now })
	event, err := p.parseCallback(&paymentChannelRuntime{WeChat: cfg.runtimeConfig()}, header, body)
	require.NoError(t, err)
	assert.Equal(t, paymentCallbackPaid, event.Kind)
	assert.Equal(t, wechatOutTradeNo("intent-1"), event.ProviderRef)
	assert.Equal(t, int64(500), event.AmountCents)
	assert.Equal(t, "CNY", event.Currency)

	header.Set("Wechatpay-Signature", "not-a-signature")
	_, err = p.parseCallback(&paymentChannelRuntime{WeChat: cfg.runtimeConfig()}, header, body)
	assert.Error(t, err)
}

func TestCreateWechatChannelEncryptsAndRuntimeDecrypts(t *testing.T) {
	svc := newPaymentTestService(t)
	cfg := newWechatTestConfig(t)
	created, err := svc.CreatePaymentChannel(paymentAdminContext(), &billingv1.CreatePaymentChannelRequest{
		ChannelId: "wechat-main", Type: paymentChannelTypeWeChat, DisplayName: "WeChat Pay", Wechat: cfg.protoConfig(),
	})
	require.NoError(t, err)
	assert.Equal(t, paymentChannelWebhookPath("wechat-main"), created.GetChannel().GetWebhookPath())

	row, err := svc.paymentRepo.FindChannel(context.Background(), "wechat-main")
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.NotContains(t, row.Config, cfg.privatePEM)
	assert.NotContains(t, row.Config, testWechatAPIv3Key)
	runtime, err := svc.runtimeForChannel(row)
	require.NoError(t, err)
	assert.Equal(t, "wx-app-id", runtime.WeChat.AppID)
	assert.NotEmpty(t, runtime.WeChat.MerchantPrivateKey)
	assert.Equal(t, testWechatAPIv3Key, runtime.WeChat.APIV3Key)
}

func TestCreatePaymentIntentThroughWechatChannel(t *testing.T) {
	svc := newPaymentTestService(t)
	cfg := newWechatTestConfig(t)
	srv, _ := newFakeWechatAPI(t)
	svc.SetWeChatAPIBaseURL(srv.URL)
	_, err := svc.CreatePaymentChannel(paymentAdminContext(), &billingv1.CreatePaymentChannelRequest{
		ChannelId: "wechat-main", Type: paymentChannelTypeWeChat, DisplayName: "WeChat Pay", Wechat: cfg.protoConfig(),
	})
	require.NoError(t, err)
	require.NoError(t, svc.accounts.db.Create(&Account{
		ID: "acc-cny", OrganizationID: "org-cny", Mode: AccountModePrepaid, BalanceCents: 1000, Currency: "CNY",
	}).Error)
	resp, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: "acc-cny", AmountCents: 500, Channel: "wechat-main", IdempotencyKey: "wx-key",
	})
	require.NoError(t, err)
	assert.Equal(t, "weixin://wxpay/bizpayurl?pr=test", resp.GetIntent().GetPayUrl())
}

func TestAlipayProviderCreateCheckout(t *testing.T) {
	_, privatePEM, _ := testRSAPair(t)
	_, _, alipayPublic := testRSAPair(t)
	merchantPublicKey, _ := parseRSAPublicKeyFromPEM(privatePEM)
	var captured url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		captured = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"alipay_trade_precreate_response":{"code":"10000","msg":"Success","qr_code":"https://qr.alipay.com/bax-test"}}`)
	}))
	t.Cleanup(srv.Close)
	p := newAlipayProvider(srv.URL, srv.Client(), time.Now)
	checkout, err := p.createCheckout(context.Background(), &paymentChannelRuntime{Alipay: &alipayRuntimeConfig{
		AppID: "alipay-app", MerchantPrivateKey: privatePEM, AlipayPublicKey: alipayPublic, NotifyURL: "https://console.example/api/v1/billing/payment-callbacks/alipay",
	}}, &paymentCheckoutRequest{IntentID: "intent-alipay", AmountCents: 500, Currency: "CNY"})
	require.NoError(t, err)
	assert.Equal(t, "https://qr.alipay.com/bax-test", checkout.PayURL)
	assert.Equal(t, "intent-alipay", checkout.ProviderRef)
	assert.Equal(t, alipayPrecreateMethod, captured.Get("method"))
	assert.Equal(t, "RSA2", captured.Get("sign_type"))
	assert.NotEmpty(t, captured.Get("sign"))
	params := map[string]string{}
	for key := range captured {
		params[key] = captured.Get(key)
	}
	// Sign with the merchant public key to prove the request signature.
	signature := params["sign"]
	delete(params, "sign")
	require.NoError(t, rsaVerifySHA256(merchantPublicKey, []byte(alipayCanonicalParams(params)), signature))
	var biz map[string]any
	require.NoError(t, json.Unmarshal([]byte(captured.Get("biz_content")), &biz))
	assert.Equal(t, "5.00", biz["total_amount"])
}

func parseRSAPublicKeyFromPEM(privatePEM string) (*rsa.PublicKey, error) {
	key, err := parseRSAPrivateKeyPEM(privatePEM)
	if err != nil {
		return nil, err
	}
	return &key.PublicKey, nil
}

func TestAlipayProviderParseCallback(t *testing.T) {
	_, alipayPrivatePEM, alipayPublic := testRSAPair(t)
	params := map[string]string{
		"app_id": "alipay-app", "notify_id": "notify-1", "out_trade_no": "intent-alipay", "trade_no": "trade-1",
		"trade_status": "TRADE_SUCCESS", "total_amount": "5.00", "sign_type": "RSA2",
	}
	signature, err := signAlipayParams(params, alipayPrivatePEM)
	require.NoError(t, err)
	params["sign"] = signature
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	p := newAlipayProvider("https://openapi.alipay.com/gateway.do", nil, time.Now)
	event, err := p.parseCallback(&paymentChannelRuntime{Alipay: &alipayRuntimeConfig{
		AppID: "alipay-app", AlipayPublicKey: alipayPublic, MerchantPrivateKey: "",
	}}, http.Header{}, []byte(form.Encode()))
	require.NoError(t, err)
	assert.Equal(t, paymentCallbackPaid, event.Kind)
	assert.Equal(t, int64(500), event.AmountCents)
	assert.Equal(t, "intent-alipay", event.IntentID)

	params["total_amount"] = "6.00"
	form.Set("total_amount", "6.00")
	_, err = p.parseCallback(&paymentChannelRuntime{Alipay: &alipayRuntimeConfig{
		AppID: "alipay-app", AlipayPublicKey: alipayPublic,
	}}, http.Header{}, []byte(form.Encode()))
	assert.Error(t, err)
}

func TestCreateAlipayChannelEncryptsAndRejectsInvalid(t *testing.T) {
	svc := newPaymentTestService(t)
	_, privatePEM, _ := testRSAPair(t)
	_, _, alipayPublic := testRSAPair(t)
	config := &billingv1.AlipayChannelConfig{
		AppId: "alipay-app", MerchantPrivateKey: privatePEM, AlipayPublicKey: alipayPublic,
		NotifyUrl: "https://console.example/api/v1/billing/payment-callbacks/alipay",
	}
	resp, err := svc.CreatePaymentChannel(paymentAdminContext(), &billingv1.CreatePaymentChannelRequest{
		ChannelId: "alipay-main", Type: paymentChannelTypeAlipay, DisplayName: "Alipay", Alipay: config,
	})
	require.NoError(t, err)
	assert.Equal(t, paymentChannelWebhookPath("alipay-main"), resp.GetChannel().GetWebhookPath())
	row, err := svc.paymentRepo.FindChannel(context.Background(), "alipay-main")
	require.NoError(t, err)
	assert.NotContains(t, row.Config, "BEGIN RSA PRIVATE KEY")
	_, err = svc.CreatePaymentChannel(paymentAdminContext(), &billingv1.CreatePaymentChannelRequest{
		ChannelId: "alipay-bad", Type: paymentChannelTypeAlipay, DisplayName: "Alipay", Alipay: &billingv1.AlipayChannelConfig{},
	})
	assert.EqualValues(t, apierrors.CodePaymentChannelInvalid, apierrors.CodeOf(err))
}

func TestParseAlipayAmount(t *testing.T) {
	for input, want := range map[string]int64{"1": 100, "1.2": 120, "1.23": 123, "0.05": 5} {
		got, err := parseAlipayAmount(input)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	for _, input := range []string{"", "1.234", "abc", "-1", "1."} {
		_, err := parseAlipayAmount(input)
		assert.Error(t, err, input)
	}
}

func TestAlipayCallbackResponseAck(t *testing.T) {
	rec := httptest.NewRecorder()
	writePaymentCallbackOK(rec, paymentChannelTypeAlipay)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "success", rec.Body.String())
	rec = httptest.NewRecorder()
	writePaymentCallbackOK(rec, paymentChannelTypeWeChat)
	assert.JSONEq(t, `{"code":"SUCCESS","message":"成功"}`, rec.Body.String())
}

func aesGCMBlock(key string) (cipher.AEAD, error) {
	block, err := aes.NewCipher([]byte(key))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func TestWechatCallbackRouteCreditsPrepaidAccount(t *testing.T) {
	svc := newPaymentTestService(t)
	cfg := newWechatTestConfig(t)
	wechatAPI, _ := newFakeWechatAPI(t)
	svc.SetWeChatAPIBaseURL(wechatAPI.URL)
	_, err := svc.CreatePaymentChannel(paymentAdminContext(), &billingv1.CreatePaymentChannelRequest{
		ChannelId: "wechat-main", Type: paymentChannelTypeWeChat, DisplayName: "WeChat Pay", Wechat: cfg.protoConfig(),
	})
	require.NoError(t, err)
	require.NoError(t, svc.accounts.db.Create(&Account{
		ID: "acc-wechat", OrganizationID: "org-wechat", Mode: AccountModePrepaid, BalanceCents: 1000, Currency: "CNY",
	}).Error)
	intent, err := svc.CreatePaymentIntent(paymentAdminContext(), &billingv1.CreatePaymentIntentRequest{
		AccountId: "acc-wechat", AmountCents: 500, Channel: "wechat-main", IdempotencyKey: "wx-route-key",
	})
	require.NoError(t, err)
	now := time.Now()
	body, header := wechatCallback(t, cfg, now, intent.GetIntent().GetIntentId(), 500)
	req := httptest.NewRequest(http.MethodPost, PaymentCallbackPathPrefix+"wechat-main", strings.NewReader(string(body)))
	for key, vals := range header {
		req.Header[key] = vals
	}
	rec := httptest.NewRecorder()
	for _, route := range svc.HTTPRoutes() {
		route.Handler.ServeHTTP(rec, req)
	}
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"code":"SUCCESS","message":"成功"}`, rec.Body.String())

	var account Account
	require.NoError(t, svc.accounts.db.First(&account, "id = ?", "acc-wechat").Error)
	assert.Equal(t, int64(1500), account.BalanceCents)
	var stored PaymentIntent
	require.NoError(t, svc.paymentRepo.DB(context.Background()).First(&stored, "id = ?", intent.GetIntent().GetIntentId()).Error)
	assert.Equal(t, IntentStatusPaid, stored.Status)
}
