package payme_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/payme"
	"github.com/google/uuid"
)

func TestPaymeAdapterCreateSession(t *testing.T) {
	adapter := payme.NewAdapter(config.PaymeConfig{
		MerchantID:   "merch_123",
		Key:          "secret_key",
		CheckoutURL:  "https://checkout.paycom.uz",
		AccountField: "order_id",
		ReturnURL:    "https://soundwave.uz/success",
	})

	orderID := uuid.New()
	session, err := adapter.CreateSession(context.Background(), domain.SessionParams{
		PaymentID:      uuid.New(),
		OrderID:        orderID,
		Amount:         1500000,
		Currency:       domain.CurrencyUZS,
		IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if session.ExternalID != "" {
		t.Errorf("expected empty external_id for redirect provider, got %q", session.ExternalID)
	}
	if !strings.HasPrefix(session.RedirectURL, "https://checkout.paycom.uz/") {
		t.Fatalf("unexpected redirect url: %s", session.RedirectURL)
	}
	encoded := strings.TrimPrefix(session.RedirectURL, "https://checkout.paycom.uz/")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("failed to decode base64: %v", err)
	}
	expected := "m=merch_123;ac.order_id=" + orderID.String() + ";a=1500000;l=uz;c=https://soundwave.uz/success"
	if string(raw) != expected {
		t.Errorf("got %q, want %q", string(raw), expected)
	}
}

func TestPaymeAdapterRejectsNonUZS(t *testing.T) {
	adapter := payme.NewAdapter(config.PaymeConfig{
		MerchantID: "merch_123",
		Key:        "secret_key",
	})

	_, err := adapter.CreateSession(context.Background(), domain.SessionParams{
		PaymentID:      uuid.New(),
		OrderID:        uuid.New(),
		Amount:         1000,
		Currency:       domain.CurrencyUSD,
		IdempotencyKey: "idem-2",
	})
	if !errors.Is(err, domain.ErrUnsupportedCurrency) {
		t.Fatalf("expected ErrUnsupportedCurrency, got %v", err)
	}
}
