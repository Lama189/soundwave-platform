package click_test

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"net/url"
	"testing"

	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/click"
	"github.com/google/uuid"
)

func TestClickAdapterCreateSession(t *testing.T) {
	adapter := click.NewAdapter(config.ClickConfig{
		ServiceID:  "111",
		MerchantID: "222",
		SecretKey:  "sec",
		PayURL:     "https://my.click.uz/services/pay",
		ReturnURL:  "https://soundwave.uz/done",
	})

	orderID := uuid.New()
	session, err := adapter.CreateSession(context.Background(), domain.SessionParams{
		PaymentID:      uuid.New(),
		OrderID:        orderID,
		Amount:         250550,
		Currency:       domain.CurrencyUZS,
		IdempotencyKey: "idem-click-1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	u, err := url.Parse(session.RedirectURL)
	if err != nil {
		t.Fatalf("invalid url: %v", err)
	}
	q := u.Query()
	if q.Get("amount") != "2505.50" {
		t.Errorf("expected amount 2505.50, got %q", q.Get("amount"))
	}
	if q.Get("transaction_param") != orderID.String() {
		t.Errorf("expected transaction_param %s, got %s", orderID.String(), q.Get("transaction_param"))
	}
}

func TestParseUZSAmountTiyin(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"15000.00", 1500000, true},
		{"15000", 1500000, true},
		{"100.5", 10050, true},
		{"0.05", 5, true},
		{"0", 0, false},
		{"-10.00", 0, false},
		{"10.123", 0, false},
	}
	for _, tc := range cases {
		got, err := click.ParseUZSAmountTiyin(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("ParseUZSAmountTiyin(%q) err=%v, want ok=%v", tc.in, err, tc.ok)
			continue
		}
		if tc.ok && got != tc.want {
			t.Errorf("ParseUZSAmountTiyin(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestVerifySignatureAndCalculateVAT(t *testing.T) {
	secret := "my_secret"
	raw := "1001" + "10" + secret + "ord-1" + "prep-1" + "1500.00" + "1" + "2026-12-05 12:00:00"
	sum := md5.Sum([]byte(raw))
	sig := hex.EncodeToString(sum[:])

	if !click.VerifySignature(secret, "1001", "10", "ord-1", "prep-1", "1500.00", "1", "2026-12-05 12:00:00", sig, true) {
		t.Fatal("expected signature to verify")
	}
	if click.VerifySignature(secret, "1001", "10", "ord-1", "prep-1", "1500.00", "1", "2026-12-05 12:00:00", "bad", true) {
		t.Fatal("expected bad signature to fail")
	}

	if vat := click.CalculateVAT(112000, 12); vat != 12000 {
		t.Errorf("expected VAT 12000, got %d", vat)
	}
}
