package click

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
)

type Adapter struct {
	cfg config.ClickConfig
}

func NewAdapter(cfg config.ClickConfig) *Adapter {
	return &Adapter{cfg: cfg}
}

func (a *Adapter) Provider() domain.PaymentProvider {
	return domain.PaymentProviderClick
}

func (a *Adapter) CreateSession(ctx context.Context, params domain.SessionParams) (*domain.PaymentSession, error) {
	if err := params.Validate(); err != nil {
		return nil, fmt.Errorf("validate session params: %w", err)
	}
	if params.Currency != domain.CurrencyUZS {
		return nil, fmt.Errorf("%w: click only supports UZS, got %s", domain.ErrUnsupportedCurrency, params.Currency)
	}
	if a.cfg.ServiceID == "" || a.cfg.MerchantID == "" || a.cfg.SecretKey == "" {
		return nil, fmt.Errorf("%w: click is not configured", domain.ErrInvalidInput)
	}

	q := url.Values{}
	q.Set("service_id", a.cfg.ServiceID)
	q.Set("merchant_id", a.cfg.MerchantID)
	q.Set("amount", FormatTiyinAsUZS(params.Amount))
	q.Set("transaction_param", params.OrderID.String())
	if a.cfg.ReturnURL != "" {
		q.Set("return_url", a.cfg.ReturnURL)
	}

	checkoutURL := fmt.Sprintf("%s?%s", strings.TrimRight(a.cfg.PayURL, "?"), q.Encode())

	session := &domain.PaymentSession{
		RedirectURL: checkoutURL,
	}
	if err := session.Validate(); err != nil {
		return nil, fmt.Errorf("validate click session: %w", err)
	}

	return session, nil
}

func (a *Adapter) ParseAndVerifyWebhook(ctx context.Context, payload []byte, signature string) (*domain.NormalizedWebhookEvent, error) {
	return nil, fmt.Errorf("%w: click uses prepare/complete endpoints", domain.ErrUnsupportedProvider)
}

func (a *Adapter) Refund(ctx context.Context, paymentID string, _ int64, _ string) error {
	paymentID = strings.TrimSpace(paymentID)
	if paymentID == "" {
		return domain.ErrExternalIDRequired
	}
	if a.cfg.ServiceID == "" || a.cfg.MerchantUserID == "" || a.cfg.SecretKey == "" || a.cfg.APIURL == "" {
		return fmt.Errorf("%w: click merchant api credentials are not configured for refund", domain.ErrProviderCommunication)
	}

	authHeader := BuildAuthHeader(a.cfg.MerchantUserID, a.cfg.SecretKey)

	endpoint := fmt.Sprintf("%s/payment/reversal/%s/%s", strings.TrimRight(a.cfg.APIURL, "/"), url.PathEscape(a.cfg.ServiceID), url.PathEscape(paymentID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%w: build click reversal request: %v", domain.ErrProviderCommunication, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Auth", authHeader)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: click reversal request failed: %v", domain.ErrProviderCommunication, err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: click reversal http %d: %s", domain.ErrProviderCommunication, resp.StatusCode, string(raw))
	}

	var body struct {
		ErrorCode int    `json:"error_code"`
		ErrorNote string `json:"error_note"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return fmt.Errorf("%w: invalid click reversal response: %v", domain.ErrProviderCommunication, err)
	}
	if body.ErrorCode != 0 {
		return fmt.Errorf("%w: click reversal error %d: %s", domain.ErrProviderCommunication, body.ErrorCode, body.ErrorNote)
	}
	return nil
}

func BuildAuthHeader(merchantUserID, secretKey string) string {
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	h := sha1.Sum([]byte(stamp + secretKey))
	return fmt.Sprintf("%s:%s:%s", merchantUserID, hex.EncodeToString(h[:]), stamp)
}

func FormatTiyinAsUZS(amountTiyin int64) string {
	return fmt.Sprintf("%d.%02d", amountTiyin/100, amountTiyin%100)
}

func ParseUZSAmountTiyin(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "-") {
		return 0, domain.ErrInvalidInput
	}
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return 0, domain.ErrInvalidInput
	}
	sums, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || sums < 0 {
		return 0, domain.ErrInvalidInput
	}
	var tiyin int64
	if len(parts) == 2 {
		frac := parts[1]
		switch len(frac) {
		case 0:
			tiyin = 0
		case 1:
			v, err := strconv.ParseInt(frac, 10, 64)
			if err != nil || v < 0 {
				return 0, domain.ErrInvalidInput
			}
			tiyin = v * 10
		case 2:
			v, err := strconv.ParseInt(frac, 10, 64)
			if err != nil || v < 0 {
				return 0, domain.ErrInvalidInput
			}
			tiyin = v
		default:
			return 0, domain.ErrInvalidInput
		}
	}
	total := sums*100 + tiyin
	if total <= 0 {
		return 0, domain.ErrZeroAmount
	}
	return total, nil
}

func VerifySignature(secretKey, clickTransID, serviceID, merchantTransID, merchantPrepareID, amount, action, signTime, signString string, withPrepareID bool) bool {
	var b strings.Builder
	b.WriteString(clickTransID)
	b.WriteString(serviceID)
	b.WriteString(secretKey)
	b.WriteString(merchantTransID)
	if withPrepareID {
		b.WriteString(merchantPrepareID)
	}
	b.WriteString(amount)
	b.WriteString(action)
	b.WriteString(signTime)

	sum := md5.Sum([]byte(b.String()))
	expected := hex.EncodeToString(sum[:])
	return hmac.Equal([]byte(expected), []byte(strings.ToLower(strings.TrimSpace(signString))))
}
