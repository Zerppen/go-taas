package billing

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/server"
)

var errPaymentCallbackInvalid = errors.New("billing: invalid payment callback")

// HTTPRoutes implements server.ServiceWithHTTPRoutes. The route is public
// because a PSP cannot present an administrator session; every request is
// authenticated by the provider's signature over the raw body.
func (s *Service) HTTPRoutes() []server.HTTPRoute {
	return []server.HTTPRoute{{
		Method:  http.MethodPost,
		Path:    PaymentCallbackPathPattern,
		Handler: http.HandlerFunc(s.handlePaymentCallback),
	}}
}

var _ server.ServiceWithHTTPRoutes = (*Service)(nil)

// handlePaymentCallback verifies and applies one real-PSP callback. A valid
// payment credits the prepaid account in the same transaction that marks the
// intent paid; a duplicate delivery is an idempotent 2xx.
func (s *Service) handlePaymentCallback(w http.ResponseWriter, r *http.Request) {
	channelID := strings.TrimPrefix(r.URL.Path, PaymentCallbackPathPrefix)
	if channelID == "" || strings.Contains(channelID, "/") {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, stripeWebhookMaxBody))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "payment callback payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "payment callback read failed", http.StatusBadRequest)
		return
	}
	payRepo, err := s.paymentRepository()
	if err != nil {
		s.writePaymentCallbackFailure(w, "payment repository unavailable", err)
		return
	}
	channel, err := payRepo.FindChannel(r.Context(), channelID)
	if err != nil {
		s.writePaymentCallbackFailure(w, "payment channel lookup failed", err)
		return
	}
	if channel == nil || !isProviderChannelType(channel.Type) {
		http.NotFound(w, r)
		return
	}
	cfg, err := s.runtimeForChannel(channel)
	if err != nil {
		s.writePaymentCallbackFailure(w, "payment channel configuration unavailable", err)
		return
	}
	provider, err := s.providerFor(channel.Type)
	if err != nil {
		s.writePaymentCallbackFailure(w, "payment provider unavailable", err)
		return
	}
	event, err := provider.parseCallback(cfg, r.Header, body)
	if err != nil {
		logger.S().Warnw("billing: rejected payment callback", "channel_id", channelID, "err", err)
		http.Error(w, "invalid payment callback", http.StatusBadRequest)
		return
	}
	if event.Kind == paymentCallbackIgnored {
		logger.S().Infow("billing: ignored payment callback", "channel_id", channelID, "event_id", event.ID)
		writePaymentCallbackOK(w, channel.Type)
		return
	}
	if event.Kind != paymentCallbackPaid && event.Kind != paymentCallbackFailed && event.Kind != paymentCallbackExpired {
		http.Error(w, "invalid payment callback event", http.StatusBadRequest)
		return
	}
	intent, err := s.resolveCallbackIntent(r.Context(), payRepo, event)
	if err != nil {
		logger.S().Warnw("billing: ambiguous payment callback", "channel_id", channelID, "event_id", event.ID, "err", err)
		http.Error(w, "invalid payment callback", http.StatusBadRequest)
		return
	}
	if intent == nil {
		// Validly signed events that do not reference one of our intents are
		// acknowledged so the provider does not retry unrelated deliveries.
		logger.S().Warnw("billing: payment callback for unknown intent", "channel_id", channelID, "event_id", event.ID, "intent_id", event.IntentID)
		writePaymentCallbackOK(w, channel.Type)
		return
	}
	if intent.Channel != channel.ID || (event.ChannelID != "" && event.ChannelID != channel.ID) {
		logger.S().Warnw("billing: payment callback channel mismatch", "channel_id", channelID, "intent_id", intent.ID, "event_channel_id", event.ChannelID)
		http.Error(w, "invalid payment callback", http.StatusBadRequest)
		return
	}
	if intent.AmountCents != event.AmountCents || !strings.EqualFold(intent.Currency, event.Currency) {
		logger.S().Errorw("billing: payment callback amount/currency mismatch",
			"channel_id", channelID, "intent_id", intent.ID, "event_id", event.ID,
			"intent_amount_cents", intent.AmountCents, "event_amount_cents", event.AmountCents,
			"intent_currency", intent.Currency, "event_currency", event.Currency)
		http.Error(w, "invalid payment callback", http.StatusBadRequest)
		return
	}
	switch event.Kind {
	case paymentCallbackPaid:
		if intent.Status == IntentStatusPaid {
			writePaymentCallbackOK(w, channel.Type)
			return
		}
		if _, err := s.creditPaymentIntent(r.Context(), intent, MoneyMovement{Source: SourcePayment}, true); err != nil {
			s.writePaymentCallbackFailure(w, "payment credit failed", err)
			return
		}
	case paymentCallbackFailed:
		if _, err := payRepo.MarkIntentTerminalFromProvider(r.Context(), intent, IntentStatusFailed); err != nil {
			s.writePaymentCallbackFailure(w, "payment failure transition failed", err)
			return
		}
	case paymentCallbackExpired:
		if _, err := payRepo.MarkIntentTerminalFromProvider(r.Context(), intent, IntentStatusExpired); err != nil {
			s.writePaymentCallbackFailure(w, "payment expiry transition failed", err)
			return
		}
	}
	logger.S().Infow("billing: payment callback processed",
		"channel_id", channelID, "event_id", event.ID, "intent_id", intent.ID, "kind", event.Kind)
	writePaymentCallbackOK(w, channel.Type)
}

// resolveCallbackIntent finds the intent by the provider's checkout reference
// first and falls back to the intent id in metadata for an event without a
// stored reference.
func (s *Service) resolveCallbackIntent(ctx context.Context, payRepo *PaymentRepository, event *paymentCallbackEvent) (*PaymentIntent, error) {
	if event.ProviderRef != "" {
		intent, err := payRepo.FindIntentByProviderRef(ctx, event.ProviderRef)
		if err != nil {
			return nil, err
		}
		if intent != nil {
			return intent, nil
		}
	}
	if event.IntentID == "" {
		return nil, nil
	}
	intent, err := payRepo.FindIntentByID(ctx, event.IntentID)
	if err != nil {
		return nil, err
	}
	if intent == nil {
		return nil, nil
	}
	if intent.ProviderRef != "" && event.ProviderRef != "" && intent.ProviderRef != event.ProviderRef {
		return nil, errPaymentCallbackInvalid
	}
	return intent, nil
}

func (s *Service) writePaymentCallbackFailure(w http.ResponseWriter, message string, err error) {
	logger.S().Errorw("billing: payment callback error", "message", message, "err", err)
	http.Error(w, "payment callback failed", http.StatusInternalServerError)
}

func isProviderChannelType(channelType string) bool {
	switch channelType {
	case paymentChannelTypeStripe, paymentChannelTypeWeChat, paymentChannelTypeAlipay:
		return true
	default:
		return false
	}
}

func writePaymentCallbackOK(w http.ResponseWriter, channelType string) {
	switch channelType {
	case paymentChannelTypeAlipay:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("success"))
	case paymentChannelTypeWeChat:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":"SUCCESS","message":"成功"}`))
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{\"received\":true}\n"))
	}
}
