package wallet_test

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Lama189/soundwave-platform/billing-service/internal/domain"
	"github.com/Lama189/soundwave-platform/billing-service/internal/service/fx"
	"github.com/Lama189/soundwave-platform/billing-service/internal/service/wallet"
	"github.com/Lama189/soundwave-platform/billing-service/internal/uow"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type mockWalletRepo struct {
	byArtist map[uuid.UUID]*domain.Wallet
}

func newMockWalletRepo() *mockWalletRepo {
	return &mockWalletRepo{byArtist: make(map[uuid.UUID]*domain.Wallet)}
}

func (m *mockWalletRepo) Create(_ context.Context, w *domain.Wallet) error {
	m.byArtist[w.ArtistID] = w
	return nil
}

func (m *mockWalletRepo) GetByArtistID(_ context.Context, artistID uuid.UUID) (*domain.Wallet, error) {
	w, ok := m.byArtist[artistID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return w, nil
}

func (m *mockWalletRepo) GetByArtistIDForUpdate(ctx context.Context, artistID uuid.UUID) (*domain.Wallet, error) {
	return m.GetByArtistID(ctx, artistID)
}

func (m *mockWalletRepo) Update(_ context.Context, w *domain.Wallet) error {
	m.byArtist[w.ArtistID] = w
	return nil
}

type mockLedgerRepo struct {
	entries []*domain.LedgerEntry
}

func (m *mockLedgerRepo) Append(_ context.Context, entry *domain.LedgerEntry) error {
	m.entries = append(m.entries, entry)
	return nil
}

func (m *mockLedgerRepo) GetByWalletID(_ context.Context, walletID uuid.UUID, _, _ int) ([]*domain.LedgerEntry, error) {
	var res []*domain.LedgerEntry
	for _, e := range m.entries {
		if e.WalletID == walletID {
			res = append(res, e)
		}
	}
	return res, nil
}

type mockUoW struct {
	wallets *mockWalletRepo
	ledger  *mockLedgerRepo
}

func (m *mockUoW) Wallets() uow.WalletRepository                  { return m.wallets }
func (m *mockUoW) Ledger() uow.LedgerRepository                   { return m.ledger }
func (m *mockUoW) Payouts() uow.PayoutRepository                  { return nil }
func (m *mockUoW) Outbox() uow.OutboxRepository                   { return nil }
func (m *mockUoW) ProcessedEvents() uow.ProcessedEventsRepository { return nil }
func (m *mockUoW) ProcessedCommands() uow.ProcessedCommandRepository {
	return nil
}

type mockUoWManager struct {
	work *mockUoW
}

func (m *mockUoWManager) Do(_ context.Context, fn func(work uow.UnitOfWork) error) error {
	return fn(m.work)
}

type mockConverter struct{}

func (m *mockConverter) Convert(_ context.Context, input fx.ConvertCurrency) (fx.ConvertCurrencyOutputDTO, error) {
	return fx.ConvertCurrencyOutputDTO{
		Converted: domain.Money{Amount: input.Source.Amount * 2, Currency: input.TargetCurrency},
		Rate:      decimal.NewFromInt(2),
	}, nil
}

func TestWalletService(t *testing.T) {
	wallets := newMockWalletRepo()
	ledger := &mockLedgerRepo{}
	uowMgr := &mockUoWManager{work: &mockUoW{wallets: wallets, ledger: ledger}}
	svc, err := wallet.NewWalletService(uowMgr, &mockConverter{}, wallets, ledger, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewWalletService() error = %v", err)
	}

	artistID := uuid.New()
	w, err := svc.GetOrCreateWallet(context.Background(), artistID)
	if err != nil || w.ArtistID != artistID {
		t.Fatalf("GetOrCreateWallet() failed: %v", err)
	}

	credited, err := svc.CreditBalance(context.Background(), wallet.CreditBalanceDTO{
		ArtistID:      artistID,
		Amount:        domain.Money{Amount: 500, Currency: domain.CurrencyUSD},
		ReferenceType: domain.ReferenceTypeOrder,
		ReferenceID:   uuid.New(),
		Description:   "Track sale",
	})
	if err != nil || credited.NewBalance.Amount != 500 {
		t.Fatalf("CreditBalance() failed: %+v err=%v", credited, err)
	}

	target := domain.CurrencyRUB
	converted, err := svc.GetWallet(context.Background(), wallet.GetWalletDTO{
		ArtistID:       artistID,
		TargetCurrency: &target,
	})
	if err != nil || converted.ConvertedBalance == nil || converted.ConvertedBalance.Amount != 1000 {
		t.Fatalf("GetWallet(converted) failed: %+v err=%v", converted, err)
	}

	stmt, err := svc.GetStatement(context.Background(), wallet.GetStatementDTO{ArtistID: artistID, Limit: 10})
	if err != nil || len(stmt.Entries) != 1 {
		t.Fatalf("GetStatement() failed: %+v err=%v", stmt, err)
	}
}
