package click

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/uow"
	"github.com/google/uuid"
)

type FiscalItem struct {
	Name       string
	PriceTiyin int64
	Quantity   int
}

type FiscalClient struct {
	clickCfg   config.ClickConfig
	fiscalCfg  config.FiscalConfig
	uowManager uow.Manager
	httpClient *http.Client
	logger     *slog.Logger
}

func NewFiscalClient(
	clickCfg config.ClickConfig,
	fiscalCfg config.FiscalConfig,
	uowManager uow.Manager,
	logger *slog.Logger,
) *FiscalClient {
	if logger == nil {
		logger = slog.Default()
	}
	return &FiscalClient{
		clickCfg:   clickCfg,
		fiscalCfg:  fiscalCfg,
		uowManager: uowManager,
		httpClient: &http.Client{Timeout: 20 * time.Second},
		logger:     logger,
	}
}

func (c *FiscalClient) IsEnabled() bool {
	return c.clickCfg.MerchantUserID != "" && c.fiscalCfg.DefaultIKPU != ""
}

func (c *FiscalClient) SendReceiptAsync(txID uuid.UUID, items []FiscalItem) {
	if !c.IsEnabled() {
		c.logger.Info("click fiscal receipt skipped: fiscalization not configured", slog.String("tx_id", txID.String()))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if err := c.SendReceipt(ctx, txID, items); err != nil {
			c.logger.Error("click fiscal receipt failed", slog.String("tx_id", txID.String()), slog.Any("error", err))
		}
	}()
}

func (c *FiscalClient) SendReceipt(ctx context.Context, txID uuid.UUID, orderItems []FiscalItem) error {
	var tx *domain.ProviderTransaction
	err := c.uowManager.Do(ctx, func(u uow.UnitOfWork) error {
		t, err := u.ProviderTransactions().GetByID(ctx, txID)
		if err != nil {
			return err
		}
		if t == nil {
			return fmt.Errorf("provider transaction %s: %w", txID, domain.ErrNotFound)
		}
		tx = t
		return nil
	})
	if err != nil {
		return err
	}

	if tx.PaydocID == nil {
		return fmt.Errorf("missing click_paydoc_id on transaction %s", tx.ID)
	}

	if len(orderItems) == 0 {
		orderItems = []FiscalItem{{
			Name:       "Оплата заказа Soundwave",
			PriceTiyin: tx.AmountTiyin,
			Quantity:   1,
		}}
	}

	ofdItems := make([]map[string]any, 0, len(orderItems))
	for _, it := range orderItems {
		qty := it.Quantity
		if qty <= 0 {
			qty = 1
		}
		name := it.Name
		if name == "" {
			name = "Товар"
		}
		if len([]rune(name)) > 63 {
			name = string([]rune(name)[:63])
		}
		lineTiyin := it.PriceTiyin * int64(qty)
		itemObj := map[string]any{
			"Name":        name,
			"SPIC":        c.fiscalCfg.DefaultIKPU,
			"PackageCode": c.fiscalCfg.PackageCode,
			"GoodPrice":   it.PriceTiyin,
			"Price":       lineTiyin,
			"Amount":      qty,
			"VAT":         CalculateVAT(lineTiyin, c.fiscalCfg.VATPercent),
			"VATPercent":  c.fiscalCfg.VATPercent,
		}
		if c.fiscalCfg.TIN != "" {
			itemObj["CommissionInfo"] = map[string]any{"TIN": c.fiscalCfg.TIN}
		}
		ofdItems = append(ofdItems, itemObj)
	}

	serviceID, _ := strconv.Atoi(c.clickCfg.ServiceID)
	reqBody := map[string]any{
		"service_id":     serviceID,
		"payment_id":     *tx.PaydocID,
		"items":          ofdItems,
		"received_ecash": 0,
		"received_cash":  0,
		"received_card":  tx.AmountTiyin,
	}
	payloadBytes, err := json.Marshal(reqBody)
	if err != nil {
		return err
	}

	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	h := sha1.Sum([]byte(stamp + c.clickCfg.SecretKey))
	authHeader := fmt.Sprintf("%s:%s:%s", c.clickCfg.MerchantUserID, hex.EncodeToString(h[:]), stamp)

	endpoint := fmt.Sprintf("%s/payment/ofd_data/submit_items", c.clickCfg.APIURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Auth", authHeader)

	resp, err := c.httpClient.Do(req)
	var answer map[string]any
	ok := false
	if err != nil {
		answer = map[string]any{"failed": err.Error()}
	} else {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			_ = json.Unmarshal(raw, &answer)
			if code, exists := answer["error_code"]; exists {
				if num, okNum := code.(float64); okNum && num == 0 {
					ok = true
				}
			} else {
				ok = true
			}
		} else {
			answer = map[string]any{"http": resp.StatusCode, "body": string(raw)}
		}
	}

	fiscalData := map[string]any{
		"sent_at": time.Now().UTC().Format(time.RFC3339),
		"ok":      ok,
		"items":   ofdItems,
		"answer":  answer,
	}
	return c.uowManager.Do(ctx, func(u uow.UnitOfWork) error {
		return u.ProviderTransactions().UpdateFiscalData(ctx, tx.ID, fiscalData)
	})
}

func CalculateVAT(amountTiyin int64, vatPercent int) int64 {
	if vatPercent <= 0 || amountTiyin <= 0 {
		return 0
	}
	denom := int64(100 + vatPercent)
	return (amountTiyin*int64(vatPercent) + denom/2) / denom
}
