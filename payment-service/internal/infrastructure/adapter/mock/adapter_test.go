package mock_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/mock"
	"github.com/google/uuid"
)

func TestMockAdapter_CreateSession(t *testing.T) {
	adapter := mock.NewAdapter(config.MockAdapterConfig{WebhookSecret: "secret"})
	if adapter.Provider() != domain.PaymentProviderMock {
		t.Fatalf("expected provider mock, got %s", adapter.Provider())
	}

	session, err := adapter.CreateSession(context.Background(), domain.SessionParams{
		PaymentID:      uuid.New(),
		OrderID:        uuid.New(),
		Amount:         1000,
		Currency:       domain.CurrencyUSD,
		IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	if session.ExternalID == "" || session.RedirectURL == "" {
		t.Errorf("expected non-empty session fields, got %+v", session)
	}

	if _, err := adapter.CreateSession(context.Background(), domain.SessionParams{}); err == nil {
		t.Error("expected validation error for empty params")
	}
}

func TestMockAdapter_ParseAndVerifyWebhook(t *testing.T) {
	adapter := mock.NewAdapter(config.MockAdapterConfig{WebhookSecret: "secret"})

	if _, err := adapter.ParseAndVerifyWebhook(context.Background(), nil, "secret"); !errors.Is(err, domain.ErrWebhookPayloadEmpty) {
		t.Errorf("expected ErrWebhookPayloadEmpty, got %v", err)
	}

	if _, err := adapter.ParseAndVerifyWebhook(context.Background(), []byte(`{}`), "wrong"); !errors.Is(err, domain.ErrInvalidWebhookSignature) {
		t.Errorf("expected ErrInvalidWebhookSignature, got %v", err)
	}

	if _, err := adapter.ParseAndVerifyWebhook(context.Background(), []byte(`not-json`), "secret"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("expected ErrInvalidInput for bad json, got %v", err)
	}

	payload := []byte(`{"event_id":"evt_1","payment_id":"pi_1","event_type":"payment.succeeded","amount":1000,"currency":"USD"}`)
	ev, err := adapter.ParseAndVerifyWebhook(context.Background(), payload, "secret")
	if err != nil {
		t.Fatalf("ParseAndVerifyWebhook() error = %v", err)
	}
	if ev.Type != domain.WebhookTypePaymentSucceeded || ev.ExternalEventID != "evt_1" || ev.ExternalPaymentID != "pi_1" {
		t.Errorf("unexpected normalized event: %+v", ev)
	}
}
