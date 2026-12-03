package http_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	deliveryHttp "github.com/Lama189/soundwave-platform/api-gateway/internal/delivery/http"
	"github.com/Lama189/soundwave-platform/api-gateway/internal/usecase/order"
	"github.com/Lama189/soundwave-platform/api-gateway/pkg/contextutil"
	"github.com/google/uuid"
)

type mockCreateOrderUseCase struct {
	execFn func(ctx context.Context, input order.CreateOrderInput) (*order.OrderOutput, error)
}

func (m *mockCreateOrderUseCase) Execute(ctx context.Context, input order.CreateOrderInput) (*order.OrderOutput, error) {
	return m.execFn(ctx, input)
}

func TestOrderHandler_CreateOrder(t *testing.T) {
	uid := uuid.New()
	oid := uuid.New()
	itemID := uuid.New()
	now := time.Now().UTC()

	h := deliveryHttp.NewOrderHandler(&mockCreateOrderUseCase{
		execFn: func(_ context.Context, input order.CreateOrderInput) (*order.OrderOutput, error) {
			if len(input.Items) == 0 {
				return nil, order.ErrInvalidInput
			}
			return &order.OrderOutput{
				ID:          oid,
				BuyerUserID: input.BuyerUserID,
				TotalAmount: 1000,
				Currency:    "USD",
				Status:      "pending_payment",
				CreatedAt:   now,
				UpdatedAt:   now,
			}, nil
		},
	})

	rec := httptest.NewRecorder()
	h.CreateOrder(rec, httptest.NewRequest(http.MethodPost, "/orders", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 without user context, got %d", rec.Code)
	}

	reqBad := httptest.NewRequest(http.MethodPost, "/orders", bytes.NewBufferString(`not-json`))
	reqBad = reqBad.WithContext(contextutil.WithUserID(reqBad.Context(), uid))
	rec = httptest.NewRecorder()
	h.CreateOrder(rec, reqBad)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for invalid json, got %d", rec.Code)
	}

	reqEmpty := httptest.NewRequest(http.MethodPost, "/orders", bytes.NewBufferString(`{"items":[]}`))
	reqEmpty = reqEmpty.WithContext(contextutil.WithUserID(reqEmpty.Context(), uid))
	rec = httptest.NewRecorder()
	h.CreateOrder(rec, reqEmpty)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for empty items, got %d", rec.Code)
	}

	reqOK := httptest.NewRequest(http.MethodPost, "/orders", bytes.NewBufferString(`{"items":[{"item_type":"track","item_id":"`+itemID.String()+`"}]}`))
	reqOK = reqOK.WithContext(contextutil.WithUserID(reqOK.Context(), uid))
	rec = httptest.NewRecorder()
	h.CreateOrder(rec, reqOK)
	if rec.Code != http.StatusCreated {
		t.Errorf("expected 201 for valid order, got %d", rec.Code)
	}
}
