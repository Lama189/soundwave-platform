package payout_test

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/Lama189/soundwave-platform/billing-service/internal/domain"
	"github.com/Lama189/soundwave-platform/billing-service/internal/service/payout"
	"github.com/Lama189/soundwave-platform/billing-service/internal/uow"
	"github.com/google/uuid"
)

type mockPayoutRepo struct {
	byID map[uuid.UUID]*domain.Payout
}

func newMockPayoutRepo() *mockPayoutRepo {
	return &mockPayoutRepo{byID: make(map[uuid.UUID]*domain.Payout)}
}

func (m *mockPayoutRepo) Create(_ context.Context, p *domain.Payout) error {
	m.byID[p.ID] = p
	return nil
}

func (m *mockPayoutRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.Payout, error) {
	p, ok := m.byID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return p, nil
}

func (m *mockPayoutRepo) GetByArtistID(_ context.Context, artistID uuid.UUID, _, _ int) ([]*domain.Payout, error) {
	var res []*domain.Payout
	for _, p := range m.byID {
		if p.ArtistID == artistID {
			res = append(res, p)
		}
	}
	return res, nil
}

func (m *mockPayoutRepo) Update(_ context.Context, p *domain.Payout) error {
	m.byID[p.ID] = p
	return nil
}

type mockWalletRepo struct {
	byArtist map[uuid.UUID]*domain.Wallet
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

func (m *mockLedgerRepo) GetByWalletID(_ context.Context, _ uuid.UUID, _, _ int) ([]*domain.LedgerEntry, error) {
	return nil, nil
}

type mockOutboxRepo struct {
	events []*domain.Event
}

func (m *mockOutboxRepo) Record(_ context.Context, ev *domain.Event) error {
	m.events = append(m.events, ev)
	return nil
}

type mockUoW struct {
	wallets *mockWalletRepo
	payouts *mockPayoutRepo
	ledger  *mockLedgerRepo
	outbox  *mockOutboxRepo
}

func (m *mockUoW) Wallets() uow.WalletRepository                  { return m.wallets }
func (m *mockUoW) Ledger() uow.LedgerRepository                   { return m.ledger }
func (m *mockUoW) Payouts() uow.PayoutRepository                  { return m.payouts }
func (m *mockUoW) Outbox() uow.OutboxRepository                   { return m.outbox }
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

func TestPayoutService_RequestAndComplete(t *testing.T) {
	artistID := uuid.New()
	w, err := domain.NewWallet(artistID)
	if err != nil {
		t.Fatalf("NewWallet() error = %v", err)
	}
	if err := w.Credit(domain.Money{Amount: 1000, Currency: domain.CurrencyUSD}); err != nil {
		t.Fatalf("Credit() error = %v", err)
	}

	wallets := &mockWalletRepo{byArtist: map[uuid.UUID]*domain.Wallet{artistID: w}}
	payouts := newMockPayoutRepo()
	ledger := &mockLedgerRepo{}
	outbox := &mockOutboxRepo{}
	uowMgr := &mockUoWManager{work: &mockUoW{wallets: wallets, payouts: payouts, ledger: ledger, outbox: outbox}}

	svc := payout.NewPayoutService(uowMgr, payouts, wallets, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if _, err := svc.RequestPayout(context.Background(), payout.RequestPayoutDTO{
		ArtistID:        artistID,
		Amount:          domain.Money{Amount: 2000, Currency: domain.CurrencyUSD},
		DestinationCard: "4111****1111",
	}); err == nil {
		t.Fatal("expected error for insufficient funds")
	}

	req, err := svc.RequestPayout(context.Background(), payout.RequestPayoutDTO{
		ArtistID:        artistID,
		Amount:          domain.Money{Amount: 600, Currency: domain.CurrencyUSD},
		DestinationCard: "4111****1111",
	})
	if err != nil {
		t.Fatalf("RequestPayout() error = %v", err)
	}
	if w.Balance.Amount != 400 || w.LockedBalance.Amount != 600 {
		t.Fatalf("unexpected wallet balances after lock: bal=%d locked=%d", w.Balance.Amount, w.LockedBalance.Amount)
	}
	if len(outbox.events) != 1 || len(ledger.entries) != 1 {
		t.Fatalf("expected 1 outbox event and 1 ledger entry, got outbox=%d ledger=%d", len(outbox.events), len(ledger.entries))
	}

	if _, err := svc.ProcessPayout(context.Background(), req.ID); err != nil {
		t.Fatalf("ProcessPayout() error = %v", err)
	}

	completed, err := svc.CompletePayout(context.Background(), payout.CompletePayoutDTO{
		PayoutID: req.ID,
	})
	if err != nil || completed.Status != string(domain.PayoutStatusCompleted) {
		t.Fatalf("CompletePayout() failed: %+v err=%v", completed, err)
	}
	if w.LockedBalance.Amount != 0 {
		t.Errorf("expected locked balance 0 after completion, got %d", w.LockedBalance.Amount)
	}

	got, err := svc.GetPayout(context.Background(), req.ID)
	if err != nil || got.ID != req.ID {
		t.Fatalf("GetPayout() failed: %v", err)
	}

	list, err := svc.ListPayouts(context.Background(), payout.ListPayoutsDTO{ArtistID: artistID, Limit: 10})
	if err != nil || len(list.Payouts) != 1 {
		t.Fatalf("ListPayouts() failed: %+v err=%v", list, err)
	}
}
