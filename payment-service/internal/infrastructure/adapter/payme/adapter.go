package payme

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
)

type Adapter struct {
	cfg config.PaymeConfig
}

func NewAdapter(cfg config.PaymeConfig) *Adapter {
	return &Adapter{cfg: cfg}
}

func (a *Adapter) Provider() domain.PaymentProvider {
	return domain.PaymentProviderPayme
}

func (a *Adapter) CreateSession(ctx context.Context, params domain.SessionParams) (*domain.PaymentSession, error) {
	if err := params.Validate(); err != nil {
		return nil, fmt.Errorf("validate session params: %w", err)
	}
	if params.Currency != domain.CurrencyUZS {
		return nil, fmt.Errorf("%w: payme only supports UZS, got %s", domain.ErrUnsupportedCurrency, params.Currency)
	}
	if a.cfg.MerchantID == "" || a.cfg.Key == "" {
		return nil, fmt.Errorf("%w: payme is not configured", domain.ErrInvalidInput)
	}

	accField := a.cfg.AccountField
	if accField == "" {
		accField = "order_id"
	}

	parts := []string{
		fmt.Sprintf("m=%s", a.cfg.MerchantID),
		fmt.Sprintf("ac.%s=%s", accField, params.OrderID.String()),
		fmt.Sprintf("a=%d", params.Amount),
		"l=uz",
	}
	if a.cfg.ReturnURL != "" {
		parts = append(parts, fmt.Sprintf("c=%s", a.cfg.ReturnURL))
	}

	encoded := base64.StdEncoding.EncodeToString([]byte(strings.Join(parts, ";")))
	checkoutURL := fmt.Sprintf("%s/%s", strings.TrimRight(a.cfg.CheckoutURL, "/"), encoded)

	session := &domain.PaymentSession{
		RedirectURL: checkoutURL,
	}
	if err := session.Validate(); err != nil {
		return nil, fmt.Errorf("validate payme session: %w", err)
	}

	return session, nil
}

func (a *Adapter) ParseAndVerifyWebhook(ctx context.Context, payload []byte, signature string) (*domain.NormalizedWebhookEvent, error) {
	return nil, fmt.Errorf("%w: payme uses JSON-RPC endpoint", domain.ErrUnsupportedProvider)
}
