package fx_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/Lama189/soundwave-platform/billing-service/internal/config"
	"github.com/Lama189/soundwave-platform/billing-service/internal/domain"
	"github.com/Lama189/soundwave-platform/billing-service/internal/service/fx"
	"github.com/shopspring/decimal"
)

type mockRateCache struct {
	rates map[string]decimal.Decimal
}

func (m *mockRateCache) Get(_ context.Context, from, to domain.Currency) (decimal.Decimal, error) {
	r, ok := m.rates[string(from)+":"+string(to)]
	if !ok {
		return decimal.Zero, errors.New("cache miss")
	}
	return r, nil
}

func (m *mockRateCache) Set(_ context.Context, from, to domain.Currency, rate decimal.Decimal) error {
	m.rates[string(from)+":"+string(to)] = rate
	return nil
}

type mockRateProvider struct {
	rates map[domain.Currency]decimal.Decimal
	calls int
}

func (m *mockRateProvider) FetchRates(_ context.Context, _ domain.Currency) (map[domain.Currency]decimal.Decimal, error) {
	m.calls++
	return m.rates, nil
}

func TestFXService_Convert(t *testing.T) {
	cache := &mockRateCache{rates: make(map[string]decimal.Decimal)}
	provider := &mockRateProvider{
		rates: map[domain.Currency]decimal.Decimal{
			domain.CurrencyRUB: decimal.NewFromFloat(0.9),
		},
	}

	svc := fx.NewFXService(cache, provider, config.FXConfig{DefaultCurrency: domain.CurrencyUSD}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	same, err := svc.Convert(context.Background(), fx.ConvertCurrency{
		Source:         domain.Money{Amount: 1000, Currency: domain.CurrencyUSD},
		TargetCurrency: domain.CurrencyUSD,
	})
	if err != nil || same.Converted.Amount != 1000 || !same.Rate.Equal(decimal.NewFromInt(1)) {
		t.Fatalf("unexpected same-currency result: %+v err=%v", same, err)
	}

	converted, err := svc.Convert(context.Background(), fx.ConvertCurrency{
		Source:         domain.Money{Amount: 1000, Currency: domain.CurrencyUSD},
		TargetCurrency: domain.CurrencyRUB,
	})
	if err != nil || converted.Converted.Amount != 900 || converted.Converted.Currency != domain.CurrencyRUB {
		t.Fatalf("unexpected converted result: %+v err=%v", converted, err)
	}
	if provider.calls != 1 {
		t.Errorf("expected 1 provider call, got %d", provider.calls)
	}

	cached, err := svc.Convert(context.Background(), fx.ConvertCurrency{
		Source:         domain.Money{Amount: 2000, Currency: domain.CurrencyUSD},
		TargetCurrency: domain.CurrencyRUB,
	})
	if err != nil || cached.Converted.Amount != 1800 {
		t.Fatalf("unexpected cached conversion: %+v err=%v", cached, err)
	}
	if provider.calls != 1 {
		t.Errorf("expected cache hit with no extra provider call, got %d", provider.calls)
	}
}
