package billing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"

	"github.com/go-taas/go-taas/pkg/config"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/services/webhook"
)

const (
	// PaymentCallbackPathPrefix is the public path prefix at which payment
	// providers deliver signed callbacks. It is outside /api/v1/admin/ on
	// purpose: the provider cannot carry an administrator session.
	PaymentCallbackPathPrefix = "/api/v1/billing/payment-callbacks/"
	// PaymentCallbackPathPattern is the gateway route template for callbacks.
	PaymentCallbackPathPattern = PaymentCallbackPathPrefix + "{channel}"
)

// Payment channel types.
const (
	paymentChannelTypeMock   = "mock"
	paymentChannelTypeStripe = "stripe"
	paymentChannelTypeWeChat = "wechat"
	paymentChannelTypeAlipay = "alipay"
)

// devPaymentKeyPrefix keeps a deterministic development-only key while the
// deployment does not configure billing.payment.secretEncryptionKey. The Helm
// chart generates a real key for deployed profiles.
const devPaymentKeyPrefix = "dev-payment-key-"

// SetStripeAPIBaseURL overrides Stripe's API endpoint. It exists for
// integration tests and local Stripe-compatible sandboxes; an empty value
// restores the documented production endpoint.
func (s *Service) SetStripeAPIBaseURL(baseURL string) {
	s.stripeAPIBaseURL = strings.TrimRight(baseURL, "/")
}

// SetWeChatAPIBaseURL overrides WeChat's API endpoint for tests and sandbox
// verification. An empty value restores the production endpoint.
func (s *Service) SetWeChatAPIBaseURL(baseURL string) {
	s.wechatAPIBaseURL = strings.TrimRight(baseURL, "/")
}

// SetAlipayGatewayURL overrides Alipay's gateway for tests and sandbox
// verification. An empty value restores the production gateway.
func (s *Service) SetAlipayGatewayURL(gatewayURL string) {
	s.alipayGatewayURL = strings.TrimRight(gatewayURL, "/")
}

// paymentChannelConfig is the persisted JSON shape of PaymentChannel.Config.
// PSP secrets are encrypted; merchant identifiers, public keys, certificates
// and redirect/notify URLs are not secrets and stay readable so a future
// channel summary can expose them without decrypting credentials.
type paymentChannelConfig struct {
	Version int                 `json:"version"`
	Stripe  *storedStripeConfig `json:"stripe,omitempty"`
	WeChat  *storedWeChatConfig `json:"wechat,omitempty"`
	Alipay  *storedAlipayConfig `json:"alipay,omitempty"`
}

type storedStripeConfig struct {
	SecretKeyCiphertext     string `json:"secretKeyCiphertext"`
	WebhookSecretCiphertext string `json:"webhookSecretCiphertext"`
	SuccessURL              string `json:"successUrl"`
	CancelURL               string `json:"cancelUrl,omitempty"`
}

type storedWeChatConfig struct {
	AppID                        string `json:"appId"`
	MchID                        string `json:"mchId"`
	MerchantSerialNo             string `json:"merchantSerialNo"`
	MerchantPrivateKeyCiphertext string `json:"merchantPrivateKeyCiphertext"`
	APIV3KeyCiphertext           string `json:"apiV3KeyCiphertext"`
	PlatformSerialNo             string `json:"platformSerialNo"`
	PlatformCertificate          string `json:"platformCertificate"`
	NotifyURL                    string `json:"notifyUrl"`
}

type storedAlipayConfig struct {
	AppID                        string `json:"appId"`
	MerchantPrivateKeyCiphertext string `json:"merchantPrivateKeyCiphertext"`
	AlipayPublicKey              string `json:"alipayPublicKey"`
	NotifyURL                    string `json:"notifyUrl"`
}

// paymentChannelRuntime is the decrypted, provider-specific configuration used
// by the payment adapter. It is never serialized or returned by an RPC.
type paymentChannelRuntime struct {
	Stripe *stripeRuntimeConfig
	WeChat *weChatRuntimeConfig
	Alipay *alipayRuntimeConfig
}

type stripeRuntimeConfig struct {
	SecretKey     string
	WebhookSecret string
	SuccessURL    string
	CancelURL     string
}

type weChatRuntimeConfig struct {
	AppID               string
	MchID               string
	MerchantSerialNo    string
	MerchantPrivateKey  string
	APIV3Key            string
	PlatformSerialNo    string
	PlatformCertificate string
	NotifyURL           string
}

type alipayRuntimeConfig struct {
	AppID              string
	MerchantPrivateKey string
	AlipayPublicKey    string
	NotifyURL          string
}

// paymentProvider is the adapter contract for a real PSP. The mock channel is
// deliberately not an adapter: it has no external session and settles through
// the explicit :pay RPC.
type paymentProvider interface {
	createCheckout(ctx context.Context, cfg *paymentChannelRuntime, req *paymentCheckoutRequest) (*paymentCheckout, error)
	parseCallback(cfg *paymentChannelRuntime, header http.Header, body []byte) (*paymentCallbackEvent, error)
}

type paymentCheckoutRequest struct {
	IntentID       string
	ChannelID      string
	AmountCents    int64
	Currency       string
	IdempotencyKey string
	Reference      string
}

type paymentCheckout struct {
	PayURL      string
	ProviderRef string
}

// callback event kinds map a provider event onto the platform's intent
// transitions.
const (
	paymentCallbackPaid    = "paid"
	paymentCallbackFailed  = "failed"
	paymentCallbackExpired = "expired"
	paymentCallbackIgnored = "ignored"
)

type paymentCallbackEvent struct {
	ID          string
	Kind        string
	ProviderRef string
	IntentID    string
	ChannelID   string
	AmountCents int64
	Currency    string
}

// paymentChannelWebhookPath builds the public callback path for one channel.
func paymentChannelWebhookPath(channelID string) string {
	return PaymentCallbackPathPrefix + channelID
}

// paymentSecretKey resolves the at-rest key for PSP credentials.
func (s *Service) paymentSecretKey() string {
	if s.paymentSecretKeyValue != "" {
		return s.paymentSecretKeyValue
	}
	cfg := config.GetConfig()
	if cfg != nil && cfg.Billing.Payment.SecretEncryptionKey != "" {
		return cfg.Billing.Payment.SecretEncryptionKey
	}
	if cfg != nil {
		return devPaymentKeyPrefix + cfg.MQ.Namespace
	}
	return devPaymentKeyPrefix
}

func (s *Service) encryptPaymentSecret(plaintext string) (string, error) {
	ciphertext, err := webhook.EncryptSecret(plaintext, s.paymentSecretKey())
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (s *Service) decryptPaymentSecret(encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	return webhook.DecryptSecret(raw, s.paymentSecretKey())
}

// validateStripeChannelConfig checks the fields a Stripe Checkout integration
// needs. The key prefixes are the provider's documented markers for secret and
// webhook-signing credentials (publishable keys are pk_ and cannot create
// sessions).
func validateStripeChannelConfig(in *billingv1.StripeChannelConfig) (*billingv1.StripeChannelConfig, error) {
	if in == nil {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: stripe channel configuration is required")
	}
	out := &billingv1.StripeChannelConfig{
		SecretKey:     strings.TrimSpace(in.GetSecretKey()),
		WebhookSecret: strings.TrimSpace(in.GetWebhookSecret()),
		SuccessUrl:    strings.TrimSpace(in.GetSuccessUrl()),
		CancelUrl:     strings.TrimSpace(in.GetCancelUrl()),
	}
	if !strings.HasPrefix(out.SecretKey, "sk_") && !strings.HasPrefix(out.SecretKey, "rk_") {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: stripe secret key must start with sk_ or rk_")
	}
	if !strings.HasPrefix(out.WebhookSecret, "whsec_") {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: stripe webhook secret must start with whsec_")
	}
	if out.SuccessUrl == "" || !absoluteHTTPURL(out.SuccessUrl) {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: stripe success URL must be an absolute http(s) URL")
	}
	if out.CancelUrl != "" && !absoluteHTTPURL(out.CancelUrl) {
		return nil, apierrors.Newf(apierrors.CodePaymentChannelInvalid, "billing: stripe cancel URL must be an absolute http(s) URL")
	}
	return out, nil
}

func absoluteHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Host != "" && (u.Scheme == "http" || u.Scheme == "https")
}

// encodeStripeChannelConfig validates the write-only input and produces the
// persisted JSON with encrypted secrets.
func (s *Service) encodeStripeChannelConfig(in *billingv1.StripeChannelConfig) (string, error) {
	cfg, err := validateStripeChannelConfig(in)
	if err != nil {
		return "", err
	}
	secret, err := s.encryptPaymentSecret(cfg.GetSecretKey())
	if err != nil {
		return "", err
	}
	webhookSecret, err := s.encryptPaymentSecret(cfg.GetWebhookSecret())
	if err != nil {
		return "", err
	}
	persisted := paymentChannelConfig{
		Version: 1,
		Stripe: &storedStripeConfig{
			SecretKeyCiphertext:     secret,
			WebhookSecretCiphertext: webhookSecret,
			SuccessURL:              cfg.GetSuccessUrl(),
			CancelURL:               cfg.GetCancelUrl(),
		},
	}
	raw, err := json.Marshal(persisted)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// runtimeForChannel decrypts the stored provider configuration. It is called
// only after the channel type has been validated.
func (s *Service) runtimeForChannel(ch *PaymentChannel) (*paymentChannelRuntime, error) {
	switch ch.Type {
	case paymentChannelTypeStripe:
		if ch.Config == "" {
			return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
		}
		var persisted paymentChannelConfig
		if err := json.Unmarshal([]byte(ch.Config), &persisted); err != nil {
			return nil, apierrors.Wrap(apierrors.CodePaymentChannelInvalid, err, "billing: decode payment channel config")
		}
		if persisted.Stripe == nil || persisted.Stripe.SecretKeyCiphertext == "" || persisted.Stripe.WebhookSecretCiphertext == "" {
			return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
		}
		secret, err := s.decryptPaymentSecret(persisted.Stripe.SecretKeyCiphertext)
		if err != nil {
			return nil, apierrors.Wrap(apierrors.CodePaymentChannelInvalid, err, "billing: decrypt payment channel secret")
		}
		webhookSecret, err := s.decryptPaymentSecret(persisted.Stripe.WebhookSecretCiphertext)
		if err != nil {
			return nil, apierrors.Wrap(apierrors.CodePaymentChannelInvalid, err, "billing: decrypt webhook secret")
		}
		return &paymentChannelRuntime{Stripe: &stripeRuntimeConfig{
			SecretKey:     secret,
			WebhookSecret: webhookSecret,
			SuccessURL:    persisted.Stripe.SuccessURL,
			CancelURL:     persisted.Stripe.CancelURL,
		}}, nil
	case paymentChannelTypeWeChat:
		return s.runtimeForWeChatChannel(ch)
	case paymentChannelTypeAlipay:
		return s.runtimeForAlipayChannel(ch)
	default:
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
}

func (s *Service) providerFor(channelType string) (paymentProvider, error) {
	switch channelType {
	case paymentChannelTypeStripe:
		base := s.stripeAPIBaseURL
		if base == "" {
			base = stripeAPIBaseURL
		}
		return newStripeProvider(base, s.paymentHTTPClient, s.paymentNow), nil
	case paymentChannelTypeWeChat:
		base := s.wechatAPIBaseURL
		if base == "" {
			base = wechatAPIBaseURL
		}
		return newWeChatProvider(base, s.paymentHTTPClient, s.paymentNow), nil
	case paymentChannelTypeAlipay:
		base := s.alipayGatewayURL
		if base == "" {
			base = alipayGatewayURL
		}
		return newAlipayProvider(base, s.paymentHTTPClient, s.paymentNow), nil
	default:
		return nil, apierrors.New(apierrors.CodePaymentChannelInvalid)
	}
}

// paymentNow is a test seam; production uses time.Now.
func (s *Service) paymentNow() time.Time {
	if s.paymentClock != nil {
		return s.paymentClock()
	}
	return time.Now()
}
