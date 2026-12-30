package billing

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"
)

const (
	wechatAPIBaseURL        = "https://api.mch.weixin.qq.com"
	wechatNativePath        = "/v3/pay/transactions/native"
	wechatWebhookMaxBody    = 1 << 20
	wechatWebhookTolerance  = 5 * time.Minute
	wechatNativeDescription = "Taas prepaid balance top-up"
)

// wechatProvider implements WeChat Pay v3 Native (QR) checkout and
// WeChat's signed, encrypted callback.
type wechatProvider struct {
	baseURL string
	client  *http.Client
	now     func() time.Time
}

func newWeChatProvider(baseURL string, client *http.Client, now func() time.Time) *wechatProvider {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &wechatProvider{baseURL: strings.TrimRight(baseURL, "/"), client: client, now: now}
}

type wechatNativeRequest struct {
	AppID       string `json:"appid"`
	MchID       string `json:"mchid"`
	Description string `json:"description"`
	OutTradeNo  string `json:"out_trade_no"`
	NotifyURL   string `json:"notify_url"`
	Amount      struct {
		Total    int64  `json:"total"`
		Currency string `json:"currency"`
	} `json:"amount"`
}

type wechatNativeResponse struct {
	CodeURL string `json:"code_url"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (p *wechatProvider) createCheckout(ctx context.Context, cfg *paymentChannelRuntime, req *paymentCheckoutRequest) (*paymentCheckout, error) {
	wechatCfg := cfg.WeChat
	if wechatCfg == nil || wechatCfg.AppID == "" || wechatCfg.MchID == "" || wechatCfg.MerchantPrivateKey == "" || wechatCfg.NotifyURL == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	if !strings.EqualFold(req.Currency, "CNY") {
		return nil, apierrors.Newf(apierrors.CodePaymentIntentInvalid, "wechat: only CNY is supported")
	}
	outTradeNo := wechatOutTradeNo(req.IntentID)
	payload := wechatNativeRequest{
		AppID:       wechatCfg.AppID,
		MchID:       wechatCfg.MchID,
		Description: wechatNativeDescription,
		OutTradeNo:  outTradeNo,
		NotifyURL:   wechatCfg.NotifyURL,
	}
	payload.Amount.Total = req.AmountCents
	payload.Amount.Currency = "CNY"
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "wechat: encode native request")
	}
	timestamp := strconv.FormatInt(p.now().Unix(), 10)
	nonce := wechatNonce()
	signature, err := wechatAuthorizationSignature(wechatCfg.MerchantPrivateKey, http.MethodPost, wechatNativePath, timestamp, nonce, body)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "wechat: sign native request")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+wechatNativePath, bytes.NewReader(body))
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "wechat: build native request")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Authorization", fmt.Sprintf(
		`WECHATPAY2-SHA256-RSA2048 mchid="%s",nonce_str="%s",signature="%s",timestamp="%s",serial_no="%s"`,
		wechatCfg.MchID, nonce, signature, timestamp, wechatCfg.MerchantSerialNo,
	))
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "wechat: native request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, wechatWebhookMaxBody))
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError, err, "wechat: read native response")
	}
	var parsed wechatNativeResponse
	_ = json.Unmarshal(responseBody, &parsed)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logger.S().Warnw("billing: wechat native request rejected",
			"status", resp.StatusCode, "code", parsed.Code, "message", sanitizeWechatMessage(parsed.Message))
		return nil, apierrors.Wrap(apierrors.CodePaymentProviderError,
			fmt.Errorf("wechat: native payment rejected (status %d)", resp.StatusCode),
			"wechat: native payment rejected")
	}
	if parsed.CodeURL == "" {
		return nil, apierrors.Newf(apierrors.CodePaymentProviderError, "wechat: native response missing code_url")
	}
	return &paymentCheckout{PayURL: parsed.CodeURL, ProviderRef: outTradeNo}, nil
}

func wechatOutTradeNo(intentID string) string {
	return strings.ReplaceAll(intentID, "-", "")
}

func wechatNonce() string {
	// A UUID without separators is 32 characters and contains only hex,
	// satisfying WeChat's nonce and out_trade_no alphabets.
	return strings.ReplaceAll(uuid.NewString(), "-", "")
}

func wechatAuthorizationSignature(privateKeyPEM, method, path, timestamp, nonce string, body []byte) (string, error) {
	key, err := parseRSAPrivateKeyPEM(privateKeyPEM)
	if err != nil {
		return "", err
	}
	message := method + "\n" + path + "\n" + timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	return rsaSignSHA256(key, []byte(message))
}

func sanitizeWechatMessage(message string) string {
	if len(message) > 512 {
		message = message[:512]
	}
	return message
}

type wechatCallbackEvent struct {
	ID           string `json:"id"`
	EventType    string `json:"event_type"`
	ResourceType string `json:"resource_type"`
	Resource     struct {
		Algorithm      string `json:"algorithm"`
		Ciphertext     string `json:"ciphertext"`
		Nonce          string `json:"nonce"`
		AssociatedData string `json:"associated_data"`
	} `json:"resource"`
}

type wechatTransaction struct {
	AppID         string `json:"appid"`
	MchID         string `json:"mchid"`
	OutTradeNo    string `json:"out_trade_no"`
	TransactionID string `json:"transaction_id"`
	TradeState    string `json:"trade_state"`
	Amount        struct {
		Total    int64  `json:"total"`
		Currency string `json:"currency"`
	} `json:"amount"`
}

func (p *wechatProvider) parseCallback(cfg *paymentChannelRuntime, header http.Header, body []byte) (*paymentCallbackEvent, error) {
	wechatCfg := cfg.WeChat
	if wechatCfg == nil || wechatCfg.APIV3Key == "" || wechatCfg.PlatformCertificate == "" || wechatCfg.PlatformSerialNo == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	if err := verifyWechatCallbackSignature(header, body, wechatCfg, p.now()); err != nil {
		return nil, err
	}
	var event wechatCallbackEvent
	if err := json.Unmarshal(body, &event); err != nil {
		return nil, fmt.Errorf("wechat: invalid callback payload: %w", err)
	}
	if event.ID == "" {
		return nil, errors.New("wechat: callback id missing")
	}
	out := &paymentCallbackEvent{ID: event.ID, Kind: paymentCallbackIgnored}
	if event.EventType != "TRANSACTION.SUCCESS" || event.Resource.Algorithm != "AEAD_AES_256_GCM" {
		return out, nil
	}
	plaintext, err := decryptWechatResource(wechatCfg.APIV3Key, event.Resource.Ciphertext, event.Resource.Nonce, event.Resource.AssociatedData)
	if err != nil {
		return nil, err
	}
	var tx wechatTransaction
	if err := json.Unmarshal(plaintext, &tx); err != nil {
		return nil, fmt.Errorf("wechat: invalid transaction payload: %w", err)
	}
	if tx.TradeState != "SUCCESS" {
		return out, nil
	}
	if tx.AppID != wechatCfg.AppID || tx.MchID != wechatCfg.MchID {
		return nil, errors.New("wechat: callback merchant mismatch")
	}
	if tx.OutTradeNo == "" || tx.Amount.Total <= 0 {
		return nil, errors.New("wechat: callback transaction incomplete")
	}
	out.Kind = paymentCallbackPaid
	out.ProviderRef = tx.OutTradeNo
	out.AmountCents = tx.Amount.Total
	out.Currency = strings.ToUpper(tx.Amount.Currency)
	if out.Currency == "" {
		out.Currency = "CNY"
	}
	return out, nil
}

func verifyWechatCallbackSignature(header http.Header, body []byte, cfg *weChatRuntimeConfig, now time.Time) error {
	timestamp := strings.TrimSpace(header.Get("Wechatpay-Timestamp"))
	nonce := strings.TrimSpace(header.Get("Wechatpay-Nonce"))
	signature := strings.TrimSpace(header.Get("Wechatpay-Signature"))
	serial := strings.TrimSpace(header.Get("Wechatpay-Serial"))
	if timestamp == "" || nonce == "" || signature == "" || serial == "" {
		return errors.New("wechat: missing signature headers")
	}
	if !strings.EqualFold(serial, cfg.PlatformSerialNo) {
		return errors.New("wechat: unmatched platform certificate serial")
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("wechat: invalid signature timestamp")
	}
	if now.Sub(time.Unix(seconds, 0)) > wechatWebhookTolerance || time.Unix(seconds, 0).Sub(now) > wechatWebhookTolerance {
		return errors.New("wechat: callback timestamp outside tolerance")
	}
	publicKey, err := parseRSAPublicKeyPEM(cfg.PlatformCertificate)
	if err != nil {
		return err
	}
	message := timestamp + "\n" + nonce + "\n" + string(body) + "\n"
	if err := rsaVerifySHA256(publicKey, []byte(message), signature); err != nil {
		return fmt.Errorf("wechat: %w", err)
	}
	return nil
}

func decryptWechatResource(apiV3Key, ciphertext, nonce, associatedData string) ([]byte, error) {
	block, err := aes.NewCipher([]byte(apiV3Key))
	if err != nil {
		return nil, fmt.Errorf("wechat: api v3 key: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("wechat: decrypt: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return nil, fmt.Errorf("wechat: decode resource: %w", err)
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, errors.New("wechat: resource nonce length invalid")
	}
	plaintext, err := gcm.Open(nil, []byte(nonce), raw, []byte(associatedData))
	if err != nil {
		return nil, fmt.Errorf("wechat: decrypt resource: %w", err)
	}
	return plaintext, nil
}

// encodeWeChatChannelConfig validates and encrypts the write-only WeChat
// credentials.
func (s *Service) encodeWeChatChannelConfig(in *billingv1.WeChatChannelConfig) (string, error) {
	cfg, err := validateWeChatChannelConfig(in)
	if err != nil {
		return "", err
	}
	keyCipher, err := s.encryptPaymentSecret(cfg.GetMerchantPrivateKey())
	if err != nil {
		return "", err
	}
	apiV3Cipher, err := s.encryptPaymentSecret(cfg.GetApiV3Key())
	if err != nil {
		return "", err
	}
	persisted := paymentChannelConfig{
		Version: 1,
		WeChat: &storedWeChatConfig{
			AppID:                        cfg.GetAppId(),
			MchID:                        cfg.GetMchId(),
			MerchantSerialNo:             cfg.GetMerchantSerialNo(),
			MerchantPrivateKeyCiphertext: keyCipher,
			APIV3KeyCiphertext:           apiV3Cipher,
			PlatformSerialNo:             cfg.GetPlatformSerialNo(),
			PlatformCertificate:          cfg.GetPlatformCertificate(),
			NotifyURL:                    cfg.GetNotifyUrl(),
		},
	}
	raw, err := json.Marshal(persisted)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func validateWeChatChannelConfig(in *billingv1.WeChatChannelConfig) (*billingv1.WeChatChannelConfig, error) {
	if in == nil {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: wechat channel configuration is required")
	}
	out := &billingv1.WeChatChannelConfig{
		AppId:               strings.TrimSpace(in.GetAppId()),
		MchId:               strings.TrimSpace(in.GetMchId()),
		MerchantSerialNo:    strings.TrimSpace(in.GetMerchantSerialNo()),
		MerchantPrivateKey:  strings.TrimSpace(in.GetMerchantPrivateKey()),
		ApiV3Key:            strings.TrimSpace(in.GetApiV3Key()),
		PlatformSerialNo:    strings.TrimSpace(in.GetPlatformSerialNo()),
		PlatformCertificate: strings.TrimSpace(in.GetPlatformCertificate()),
		NotifyUrl:           strings.TrimSpace(in.GetNotifyUrl()),
	}
	if out.GetAppId() == "" || out.GetMchId() == "" || out.GetMerchantSerialNo() == "" {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: wechat app id, mch id and merchant serial are required")
	}
	if _, err := parseRSAPrivateKeyPEM(out.GetMerchantPrivateKey()); err != nil {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: wechat merchant private key is invalid")
	}
	if len(out.GetApiV3Key()) != 32 {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: wechat api v3 key must be 32 characters")
	}
	if out.GetPlatformSerialNo() == "" {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: wechat platform certificate serial is required")
	}
	if _, err := parseRSAPublicKeyPEM(out.GetPlatformCertificate()); err != nil {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: wechat platform certificate is invalid")
	}
	if !absoluteHTTPURL(out.GetNotifyUrl()) {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: wechat notify URL must be an absolute http(s) URL")
	}
	return out, nil
}

func (s *Service) runtimeForWeChatChannel(ch *PaymentChannel) (*paymentChannelRuntime, error) {
	if ch.Config == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	var persisted paymentChannelConfig
	if err := json.Unmarshal([]byte(ch.Config), &persisted); err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentChannelInvalid, err, "billing: decode payment channel config")
	}
	if persisted.WeChat == nil || persisted.WeChat.MerchantPrivateKeyCiphertext == "" || persisted.WeChat.APIV3KeyCiphertext == "" {
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
	privateKey, err := s.decryptPaymentSecret(persisted.WeChat.MerchantPrivateKeyCiphertext)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentChannelInvalid, err, "billing: decrypt wechat merchant key")
	}
	apiV3Key, err := s.decryptPaymentSecret(persisted.WeChat.APIV3KeyCiphertext)
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodePaymentChannelInvalid, err, "billing: decrypt wechat api v3 key")
	}
	return &paymentChannelRuntime{WeChat: &weChatRuntimeConfig{
		AppID:               persisted.WeChat.AppID,
		MchID:               persisted.WeChat.MchID,
		MerchantSerialNo:    persisted.WeChat.MerchantSerialNo,
		MerchantPrivateKey:  privateKey,
		APIV3Key:            apiV3Key,
		PlatformSerialNo:    persisted.WeChat.PlatformSerialNo,
		PlatformCertificate: persisted.WeChat.PlatformCertificate,
		NotifyURL:           persisted.WeChat.NotifyURL,
	}}, nil
}
