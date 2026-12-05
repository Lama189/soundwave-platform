package http_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	deliveryHttp "github.com/Lama189/soundwave-platform/payment-service/internal/delivery/http"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/service/payment"
	"github.com/google/uuid"
)

type mockPaymentService struct {
	handleWebhookFn func(ctx context.Context, input payment.HandleWebhookInput) error
}

func (m *mockPaymentService) CreatePaymentSession(_ context.Context, _ payment.CreatePaymentSessionInput) (*payment.PaymentSessionOutput, error) {
	return nil, nil
}

func (m *mockPaymentService) HandleWebhook(ctx context.Context, input payment.HandleWebhookInput) error {
	return m.handleWebhookFn(ctx, input)
}

func (m *mockPaymentService) GetPaymentByID(_ context.Context, _ uuid.UUID) (*payment.PaymentOutput, error) {
	return nil, nil
}

func (m *mockPaymentService) GetPaymentByOrderID(_ context.Context, _ uuid.UUID) (*payment.PaymentOutput, error) {
	return nil, nil
}

func TestWebhookHandler(t *testing.T) {
	var capturedSig string
	svc := &mockPaymentService{
		handleWebhookFn: func(_ context.Context, input payment.HandleWebhookInput) error {
			capturedSig = input.Signature
			if input.Signature == "bad" {
				return domain.ErrInvalidWebhookSignature
			}
			return nil
		},
	}

	handler := deliveryHttp.NewWebhookHandler(svc, 64)
	router := deliveryHttp.NewRouter(handler, nil, nil)

	healthReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	router.ServeHTTP(healthRec, healthReq)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", healthRec.Code)
	}

	badProviderReq := httptest.NewRequest(http.MethodPost, "/webhooks/unknown", bytes.NewBufferString(`{}`))
	badProviderRec := httptest.NewRecorder()
	router.ServeHTTP(badProviderRec, badProviderReq)
	if badProviderRec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for unsupported provider, got %d", badProviderRec.Code)
	}

	emptyReq := httptest.NewRequest(http.MethodPost, "/webhooks/mock", nil)
	emptyRec := httptest.NewRecorder()
	router.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for empty body, got %d", emptyRec.Code)
	}

	largeBody := bytes.Repeat([]byte("a"), 128)
	largeReq := httptest.NewRequest(http.MethodPost, "/webhooks/mock", bytes.NewReader(largeBody))
	largeRec := httptest.NewRecorder()
	router.ServeHTTP(largeRec, largeReq)
	if largeRec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("expected 413 for oversized body, got %d", largeRec.Code)
	}

	badSigReq := httptest.NewRequest(http.MethodPost, "/webhooks/mock", bytes.NewBufferString(`{"ok":true}`))
	badSigReq.Header.Set("X-Mock-Signature", "bad")
	badSigRec := httptest.NewRecorder()
	router.ServeHTTP(badSigRec, badSigReq)
	if badSigRec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for invalid signature, got %d", badSigRec.Code)
	}

	okReq := httptest.NewRequest(http.MethodPost, "/webhooks/mock", bytes.NewBufferString(`{"ok":true}`))
	okReq.Header.Set("X-Mock-Signature", "good_secret")
	okRec := httptest.NewRecorder()
	router.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", okRec.Code)
	}
	if capturedSig != "good_secret" {
		t.Errorf("expected signature good_secret, got %s", capturedSig)
	}
}
