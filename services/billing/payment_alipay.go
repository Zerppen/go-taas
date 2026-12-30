package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
)

const (
	alipayGatewayURL          = "https://openapi.alipay.com/gateway.do"
	alipayPrecreateMethod     = "alipay.trade.precreate"
	alipayWebhookMaxBody      = 1 << 20
	alipayTimestampFormat     = "2006-01-02 15:04:05"
	alipayPrecreateSubject    = "Taas prepaid balance top-up"
	alipaySuccessStatus       = "TRADE_SUCCESS"
	alipayFinishedStatus      = "TRADE_FINISHED"
	alipayClosedStatus        = "TRADE_CLOSED"
	alipayWaitingBuyerStatus  = "WAIT_BUYER_PAY"
	alipayShanghaiOffsetHours = 8
)

// alipayProvider implements Alipay's precreate (QR) checkout and signed
// asynchronous notification.
type alipayProvider struct {
	gatewayURL string
	client     *http.Client
	now        func() time.Time
}

func newAlipayProvider(gatewayURL string, client *http.Client, now func() time.Time) *alipayProvider {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &alipayProvider{gatewayURL: strings.TrimSpace(gatewayURL), client: client, now: now}
}

type alipayPrecreateResponse struct {
	Response struct {
		Code    string `json:"code"`
		Msg     string `json:"msg"`
		SubCode string `json:"sub_code"`
		SubMsg  string `json:"sub_msg"`
		QRCode  string `json:"qr_code"`
	} `json:"alipay_trade_precreate_response"`
}

func (p *alipayProvider) createCheckout(ctx context.Context, cfg *paymentChannelRuntime, req *paymentCheckoutRequest) (*paymentCheckout, error) {
	alipayCfg := cfg.Alipay
	if alipayCfg == nil || alipayCfg.AppID == "" || alipayCfg.MerchantPrivateKey == "" || alipayCfg.NotifyURL == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	if !strings.EqualFold(req.Currency, "CNY") {
		return nil, apierrors.Newf(apierrors.CodePaymentIntentInvalid, "alipay: only CNY is supported")
	}
	outTradeNo := req.IntentID
	bizContent, err := json.Marshal(map[string]any{
		"out_trade_no":    outTradeNo,
		"total_amount":    formatAlipayAmount(req.AmountCents),
		"subject":         alipayPrecreateSubject,
		"product_code":    "FACE_TO_FACE_PAYMENT",
		"timeout_express": "30m",
	})
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "alipay: encode biz content")
	}
	params := map[string]string{
		"app_id":      alipayCfg.AppID,
		"method":      alipayPrecreateMethod,
		"format":      "JSON",
		"charset":     "utf-8",
		"sign_type":   "RSA2",
		"timestamp":   p.now().In(time.FixedZone("CST", alipayShanghaiOffsetHours*3600)).Format(alipayTimestampFormat),
		"version":     "1.0",
		"notify_url":  alipayCfg.NotifyURL,
		"biz_content": string(bizContent),
	}
	signature, err := signAlipayParams(params, alipayCfg.MerchantPrivateKey)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "alipay: sign precreate request")
	}
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	form.Set("sign", signature)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.gatewayURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "alipay: build precreate request")
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=utf-8")
	httpReq.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "alipay: precreate request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, alipayWebhookMaxBody))
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "alipay: read precreate response")
	}
	var parsed alipayPrecreateResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "alipay: decode precreate response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || parsed.Response.Code != "10000" {
		logger.S().Warnw("billing: alipay precreate rejected",
			"status", resp.StatusCode, "code", parsed.Response.Code,
			"sub_code", parsed.Response.SubCode, "message", sanitizeAlipayMessage(parsed.Response.SubMsg))
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError,
			fmt.Errorf("alipay: precreate rejected (code %s)", parsed.Response.Code),
			"alipay: precreate rejected")
	}
	if parsed.Response.QRCode == "" {
		return nil, apierrors.Newf(apierrors.CodePaymentProviderError, "alipay: precreate response missing qr_code")
	}
	return &paymentCheckout{PayURL: parsed.Response.QRCode, ProviderRef: outTradeNo}, nil
}

func formatAlipayAmount(cents int64) string {
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

func parseAlipayAmount(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("alipay: invalid amount")
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || whole < 0 {
		return 0, errors.New("alipay: invalid amount")
	}
	frac := "00"
	if len(parts) == 2 {
		if len(parts[1]) > 2 || parts[1] == "" {
			return 0, errors.New("alipay: invalid amount fraction")
		}
		frac = parts[1] + strings.Repeat("0", 2-len(parts[1]))
	}
	if _, err := strconv.ParseInt(frac, 10, 64); err != nil {
		return 0, errors.New("alipay: invalid amount fraction")
	}
	cents, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, errors.New("alipay: invalid amount fraction")
	}
	return whole*100 + cents, nil
}

func sanitizeAlipayMessage(message string) string {
	if len(message) > 512 {
		message = message[:512]
	}
	return message
}

// alipayNotificationParams converts Alipay's form callback into a string
// map. Alipay may repeat a key; the first value is authoritative.
func alipayNotificationParams(body []byte) (map[string]string, error) {
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, fmt.Errorf("alipay: parse notification: %w", err)
	}
	out := make(map[string]string, len(values))
	for key, vals := range values {
		if len(vals) > 0 {
			out[key] = vals[0]
		}
	}
	return out, nil
}

func (p *alipayProvider) parseCallback(cfg *paymentChannelRuntime, _ http.Header, body []byte) (*paymentCallbackEvent, error) {
	alipayCfg := cfg.Alipay
	if alipayCfg == nil || alipayCfg.AlipayPublicKey == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	params, err := alipayNotificationParams(body)
	if err != nil {
		return nil, err
	}
	if err := verifyAlipayParams(params, alipayCfg.AlipayPublicKey); err != nil {
		return nil, err
	}
	if appID := params["app_id"]; appID != "" && appID != alipayCfg.AppID {
		return nil, errors.New("alipay: notification app_id mismatch")
	}
	out := &paymentCallbackEvent{
		ID:        params["notify_id"],
		Kind:      paymentCallbackIgnored,
		IntentID:  params["out_trade_no"],
		Currency:  "CNY",
		ChannelID: "",
	}
	if out.ID == "" {
		out.ID = params["trade_no"]
	}
	tradeStatus := strings.ToUpper(strings.TrimSpace(params["trade_status"]))
	switch tradeStatus {
	case alipaySuccessStatus, alipayFinishedStatus:
		out.Kind = paymentCallbackPaid
	case alipayClosedStatus:
		out.Kind = paymentCallbackExpired
	case alipayWaitingBuyerStatus, "":
		return out, nil
	default:
		out.Kind = paymentCallbackFailed
	}
	if out.IntentID == "" {
		return nil, errors.New("alipay: notification out_trade_no missing")
	}
	if raw := params["total_amount"]; raw != "" {
		amount, err := parseAlipayAmount(raw)
		if err != nil || amount <= 0 {
			return nil, errors.New("alipay: notification amount invalid")
		}
		out.AmountCents = amount
	}
	if out.Kind == paymentCallbackPaid && out.AmountCents <= 0 {
		return nil, errors.New("alipay: notification amount invalid")
	}
	return out, nil
}

func signAlipayParams(params map[string]string, privateKeyPEM string) (string, error) {
	key, err := parseRSAPrivateKeyPEM(privateKeyPEM)
	if err != nil {
		return "", err
	}
	return rsaSignSHA256(key, []byte(alipayCanonicalParams(params)))
}

func verifyAlipayParams(params map[string]string, publicKeyPEM string) error {
	signature := params["sign"]
	if signature == "" {
		return errors.New("alipay: notification signature missing")
	}
	key, err := parseRSAPublicKeyPEM(publicKeyPEM)
	if err != nil {
		return err
	}
	if err := rsaVerifySHA256(key, []byte(alipayCanonicalParams(params)), signature); err != nil {
		return fmt.Errorf("alipay: %w", err)
	}
	return nil
}

func alipayCanonicalParams(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		if key == "sign" || key == "sign_type" {
			continue
		}
		if params[key] == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+params[key])
	}
	return strings.Join(parts, "&")
}

// encodeAlipayChannelConfig validates and encrypts the write-only
// Alipay merchant private key.
func (s *Service) encodeAlipayChannelConfig(in *billingv1.AlipayChannelConfig) (string, error) {
	cfg, err := validateAlipayChannelConfig(in)
	if err != nil {
		return "", err
	}
	keyCipher, err := s.encryptPaymentSecret(cfg.GetMerchantPrivateKey())
	if err != nil {
		return "", err
	}
	persisted := paymentChannelConfig{
		Version: 1,
		Alipay: &storedAlipayConfig{
			AppID:                        cfg.GetAppId(),
			MerchantPrivateKeyCiphertext: keyCipher,
			AlipayPublicKey:              cfg.GetAlipayPublicKey(),
			NotifyURL:                    cfg.GetNotifyUrl(),
		},
	}
	raw, err := json.Marshal(persisted)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func validateAlipayChannelConfig(in *billingv1.AlipayChannelConfig) (*billingv1.AlipayChannelConfig, error) {
	if in == nil {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: alipay channel configuration is required")
	}
	out := &billingv1.AlipayChannelConfig{
		AppId:              strings.TrimSpace(in.GetAppId()),
		MerchantPrivateKey: strings.TrimSpace(in.GetMerchantPrivateKey()),
		AlipayPublicKey:    strings.TrimSpace(in.GetAlipayPublicKey()),
		NotifyUrl:          strings.TrimSpace(in.GetNotifyUrl()),
	}
	if out.GetAppId() == "" {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: alipay app id is required")
	}
	if _, err := parseRSAPrivateKeyPEM(out.GetMerchantPrivateKey()); err != nil {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: alipay merchant private key is invalid")
	}
	if _, err := parseRSAPublicKeyPEM(out.GetAlipayPublicKey()); err != nil {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: alipay public key is invalid")
	}
	if !absoluteHTTPURL(out.GetNotifyUrl()) {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: alipay notify URL must be an absolute http(s) URL")
	}
	return out, nil
}

func (s *Service) runtimeForAlipayChannel(ch *PaymentChannel) (*paymentChannelRuntime, error) {
	if ch.Config == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	var persisted paymentChannelConfig
	if err := json.Unmarshal([]byte(ch.Config), &persisted); err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentChannelInvalid, err, "billing: decode payment channel config")
	}
	if persisted.Alipay == nil || persisted.Alipay.MerchantPrivateKeyCiphertext == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	privateKey, err := s.decryptPaymentSecret(persisted.Alipay.MerchantPrivateKeyCiphertext)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentChannelInvalid, err, "billing: decrypt alipay merchant key")
	}
	return &paymentChannelRuntime{Alipay: &alipayRuntimeConfig{
		AppID:              persisted.Alipay.AppID,
		MerchantPrivateKey: privateKey,
		AlipayPublicKey:    persisted.Alipay.AlipayPublicKey,
		NotifyURL:          persisted.Alipay.NotifyURL,
	}}, nil
}
