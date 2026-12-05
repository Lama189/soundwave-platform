package payment

import (
	"context"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/click"
	"github.com/google/uuid"
)

type PaymentGateway interface {
	Provider() domain.PaymentProvider
	CreateSession(ctx context.Context, params domain.SessionParams) (*domain.PaymentSession, error)
	ParseAndVerifyWebhook(ctx context.Context, payload []byte, signature string) (*domain.NormalizedWebhookEvent, error)
}

type OrderClient interface {
	GetOrder(ctx context.Context, req grpcclient.GetOrderRequest) (*grpcclient.OrderResponse, error)
}

type ClickFiscalClient interface {
	SendReceiptAsync(txID uuid.UUID, items []click.FiscalItem)
}
