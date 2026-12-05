package payme

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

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

func (a *Adapter) Refund(ctx context.Context, externalID string, _ int64, _ string) error {
	externalID = strings.TrimSpace(externalID)
	if externalID == "" {
		return domain.ErrExternalIDRequired
	}
	if a.cfg.MerchantID == "" || a.cfg.Key == "" || a.cfg.CheckoutURL == "" {
		return fmt.Errorf("%w: payme credentials are not configured for refund", domain.ErrProviderCommunication)
	}

	reqPayload := map[string]any{
		"id":     time.Now().UnixNano(),
		"method": "receipts.cancel",
		"params": map[string]any{
			"id": externalID,
		},
	}
	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return fmt.Errorf("%w: marshal payme receipts.cancel: %v", domain.ErrProviderCommunication, err)
	}

	endpoint := strings.TrimRight(a.cfg.CheckoutURL, "/") + "/api"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("%w: build payme receipts.cancel request: %v", domain.ErrProviderCommunication, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Auth", a.cfg.MerchantID+":"+a.cfg.Key)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: payme receipts.cancel request failed: %v", domain.ErrProviderCommunication, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: payme receipts.cancel http %d: %s", domain.ErrProviderCommunication, resp.StatusCode, string(raw))
	}

	var rpcResp struct {
		Error *struct {
			Code    int `json:"code"`
			Message any `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &rpcResp); err != nil {
		return fmt.Errorf("%w: invalid payme receipts.cancel response: %v", domain.ErrProviderCommunication, err)
	}
	if rpcResp.Error != nil {
		return fmt.Errorf("%w: payme receipts.cancel error %d: %v", domain.ErrProviderCommunication, rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return nil
}
