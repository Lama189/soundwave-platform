package payment_test

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"testing"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/click"
	"github.com/Lama189/soundwave-platform/payment-service/internal/service/payment"
	"github.com/Lama189/soundwave-platform/payment-service/internal/uow"
	"github.com/google/uuid"
)

type memProviderTxRepo struct {
	txs      map[string]*domain.ProviderTransaction
	paymeKey *domain.PaymeKey
}

func newMemProviderTxRepo() *memProviderTxRepo {
	return &memProviderTxRepo{txs: make(map[string]*domain.ProviderTransaction)}
}

func (r *memProviderTxRepo) Add(_ context.Context, tx *domain.ProviderTransaction) error {
	r.txs[string(tx.Provider)+":"+tx.ExternalID] = tx
	return nil
}

func (r *memProviderTxRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.ProviderTransaction, error) {
	for _, tx := range r.txs {
		if tx.ID == id {
			return tx, nil
		}
	}
	return nil, nil
}

func (r *memProviderTxRepo) GetByProviderExternalID(_ context.Context, provider domain.PaymentProvider, externalID string) (*domain.ProviderTransaction, error) {
	return r.txs[string(provider)+":"+externalID], nil
}

func (r *memProviderTxRepo) GetByProviderExternalIDForUpdate(ctx context.Context, provider domain.PaymentProvider, externalID string) (*domain.ProviderTransaction, error) {
	return r.GetByProviderExternalID(ctx, provider, externalID)
}

func (r *memProviderTxRepo) HasActiveTransaction(_ context.Context, orderID uuid.UUID, provider domain.PaymentProvider, minCreateTimeMs int64) (bool, error) {
	for _, tx := range r.txs {
		if tx.OrderID == orderID && tx.Provider == provider && tx.State == 1 && tx.CreateTimeMs > minCreateTimeMs {
			return true, nil
		}
	}
	return false, nil
}

func (r *memProviderTxRepo) HasAnyActiveTransaction(_ context.Context, orderID uuid.UUID, paymeMinCreateTimeMs int64) (bool, error) {
	for _, tx := range r.txs {
		if tx.OrderID == orderID && tx.State == 1 && (tx.Provider != domain.PaymentProviderPayme || tx.CreateTimeMs > paymeMinCreateTimeMs) {
			return true, nil
		}
	}
	return false, nil
}

func (r *memProviderTxRepo) ListPaymeByPeriod(_ context.Context, fromMs, toMs int64) ([]*domain.ProviderTransaction, error) {
	var out []*domain.ProviderTransaction
	for _, tx := range r.txs {
		if tx.Provider == domain.PaymentProviderPayme && tx.CreateTimeMs >= fromMs && tx.CreateTimeMs <= toMs {
			out = append(out, tx)
		}
	}
	return out, nil
}

func (r *memProviderTxRepo) Update(_ context.Context, tx *domain.ProviderTransaction) error {
	r.txs[string(tx.Provider)+":"+tx.ExternalID] = tx
	return nil
}

func (r *memProviderTxRepo) UpdateFiscalData(_ context.Context, id uuid.UUID, fiscalData map[string]any) error {
	for _, tx := range r.txs {
		if tx.ID == id {
			tx.FiscalData = fiscalData
		}
	}
	return nil
}

func (r *memProviderTxRepo) GetPaymeKey(_ context.Context) (*domain.PaymeKey, error) {
	return r.paymeKey, nil
}

func (r *memProviderTxRepo) UpsertPaymeKey(_ context.Context, key *domain.PaymeKey) error {
	r.paymeKey = key
	return nil
}

type memPaymentRepo struct {
	byID      map[uuid.UUID]*domain.Payment
	byOrderID map[uuid.UUID]*domain.Payment
}

func newMemPaymentRepo() *memPaymentRepo {
	return &memPaymentRepo{
		byID:      make(map[uuid.UUID]*domain.Payment),
		byOrderID: make(map[uuid.UUID]*domain.Payment),
	}
}

func (r *memPaymentRepo) Create(_ context.Context, p *domain.Payment) error {
	r.byID[p.ID] = p
	r.byOrderID[p.OrderID] = p
	return nil
}

func (r *memPaymentRepo) GetByID(_ context.Context, id uuid.UUID) (*domain.Payment, error) {
	p, ok := r.byID[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return p, nil
}

func (r *memPaymentRepo) GetByIDForUpdate(ctx context.Context, id uuid.UUID) (*domain.Payment, error) {
	return r.GetByID(ctx, id)
}

func (r *memPaymentRepo) GetByExternalID(_ context.Context, _ string) (*domain.Payment, error) {
	return nil, domain.ErrNotFound
}

func (r *memPaymentRepo) GetByExternalIDForUpdate(_ context.Context, _ string) (*domain.Payment, error) {
	return nil, domain.ErrNotFound
}

func (r *memPaymentRepo) GetByProviderAndExternalIDForUpdate(_ context.Context, provider domain.PaymentProvider, externalID string) (*domain.Payment, error) {
	for _, p := range r.byID {
		if p.Provider == provider && p.ExternalID == externalID {
			return p, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *memPaymentRepo) GetByIdempotencyKey(_ context.Context, _ string) (*domain.Payment, error) {
	return nil, domain.ErrNotFound
}

func (r *memPaymentRepo) GetByOrderID(_ context.Context, orderID uuid.UUID) (*domain.Payment, error) {
	p, ok := r.byOrderID[orderID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return p, nil
}

func (r *memPaymentRepo) GetByOrderIDForUpdate(ctx context.Context, orderID uuid.UUID) (*domain.Payment, error) {
	return r.GetByOrderID(ctx, orderID)
}

func (r *memPaymentRepo) Update(_ context.Context, p *domain.Payment) error {
	r.byID[p.ID] = p
	r.byOrderID[p.OrderID] = p
	return nil
}

type memFiscalTaskRepo struct {
	tasks []*domain.FiscalTask
}

func (r *memFiscalTaskRepo) Enqueue(_ context.Context, task *domain.FiscalTask) error {
	r.tasks = append(r.tasks, task)
	return nil
}

type memUoW struct {
	payments    uow.PaymentRepository
	provTxs     uow.ProviderTransactionRepository
	fiscalTasks uow.FiscalTaskRepository
	outbox      uow.OutboxRepository
}

func (m *memUoW) Payments() uow.PaymentRepository                         { return m.payments }
func (m *memUoW) ProviderTransactions() uow.ProviderTransactionRepository { return m.provTxs }
func (m *memUoW) FiscalTasks() uow.FiscalTaskRepository                   { return m.fiscalTasks }
func (m *memUoW) WebhookEvents() uow.WebhookEventRepository               { return nil }
func (m *memUoW) Outbox() uow.OutboxRepository                            { return m.outbox }
func (m *memUoW) ProcessedCommands() uow.ProcessedCommandRepository       { return nil }

type mockOrderClient struct {
	order *grpcclient.OrderResponse
}

func (c *mockOrderClient) GetOrder(_ context.Context, _ grpcclient.GetOrderRequest) (*grpcclient.OrderResponse, error) {
	return c.order, nil
}

func TestPaymeFullFlow(t *testing.T) {
	orderID := uuid.New()
	buyerID := uuid.New()
	payRepo := newMemPaymentRepo()
	provRepo := newMemProviderTxRepo()
	var events []*domain.Event
	outboxRepo := &mockOutboxRepo{
		recordFn: func(_ context.Context, ev *domain.Event) error {
			events = append(events, ev)
			return nil
		},
	}

	uowMgr := &mockUoWManager{work: &memUoW{payments: payRepo, provTxs: provRepo, outbox: outboxRepo}}
	orderClient := &mockOrderClient{
		order: &grpcclient.OrderResponse{
			ID:          orderID,
			BuyerUserID: buyerID,
			Status:      "pending_payment",
			TotalAmount: 500000,
			Currency:    domain.CurrencyUZS,
			CreatedAt:   time.Now().UTC(),
			UpdatedAt:   time.Now().UTC(),
		},
	}

	svc := payment.NewService(uowMgr, orderClient, nil, nil)
	svc.ConfigurePaymeClick(
		config.PaymeConfig{Key: "test_payme_key", AccountField: "order_id"},
		config.ClickConfig{},
		config.FiscalConfig{},
		nil,
	)

	authHdr := "Basic " + base64.StdEncoding.EncodeToString([]byte("Paycom:test_payme_key"))
	if !svc.VerifyPaymeAuth(context.Background(), authHdr) {
		t.Fatal("expected payme auth to succeed")
	}

	chkResp := svc.HandlePaymeRPC(context.Background(), payment.PaymeRPCRequest{
		ID:     1,
		Method: "CheckPerformTransaction",
		Params: map[string]any{
			"amount":  float64(500000),
			"account": map[string]any{"order_id": orderID.String()},
		},
	})
	if chkResp.Error != nil {
		t.Fatalf("CheckPerformTransaction failed: %+v", chkResp.Error)
	}

	createResp := svc.HandlePaymeRPC(context.Background(), payment.PaymeRPCRequest{
		ID:     2,
		Method: "CreateTransaction",
		Params: map[string]any{
			"id":      "payme_tx_1",
			"amount":  float64(500000),
			"account": map[string]any{"order_id": orderID.String()},
		},
	})
	if createResp.Error != nil {
		t.Fatalf("CreateTransaction failed: %+v", createResp.Error)
	}

	perfResp := svc.HandlePaymeRPC(context.Background(), payment.PaymeRPCRequest{
		ID:     3,
		Method: "PerformTransaction",
		Params: map[string]any{"id": "payme_tx_1"},
	})
	if perfResp.Error != nil {
		t.Fatalf("PerformTransaction failed: %+v", perfResp.Error)
	}

	p, err := payRepo.GetByOrderID(context.Background(), orderID)
	if err != nil {
		t.Fatalf("expected payment to exist: %v", err)
	}
	if p.Status != domain.PaymentStatusSucceeded {
		t.Errorf("expected payment status succeeded, got %s", p.Status)
	}
	if len(events) != 1 || events[0].EventType != domain.EventTypePaymentSucceeded {
		t.Errorf("expected 1 payment.succeeded outbox event, got %d", len(events))
	}
}

func TestClickPrepareAndComplete(t *testing.T) {
	orderID := uuid.New()
	buyerID := uuid.New()
	payRepo := newMemPaymentRepo()
	provRepo := newMemProviderTxRepo()
	var events []*domain.Event
	outboxRepo := &mockOutboxRepo{
		recordFn: func(_ context.Context, ev *domain.Event) error {
			events = append(events, ev)
			return nil
		},
	}

	uowMgr := &mockUoWManager{work: &memUoW{payments: payRepo, provTxs: provRepo, outbox: outboxRepo}}
	orderClient := &mockOrderClient{
		order: &grpcclient.OrderResponse{
			ID:          orderID,
			BuyerUserID: buyerID,
			Status:      "pending_payment",
			TotalAmount: 1000000,
			Currency:    domain.CurrencyUZS,
		},
	}

	secret := "click_secret"
	svc := payment.NewService(uowMgr, orderClient, nil, nil)
	svc.ConfigurePaymeClick(
		config.PaymeConfig{},
		config.ClickConfig{ServiceID: "77", SecretKey: secret},
		config.FiscalConfig{},
		nil,
	)

	signTime := "2026-12-05 12:00:00"
	prepSum := md5.Sum([]byte("9001" + "77" + secret + orderID.String() + "10000.00" + "0" + signTime))
	prepResp := svc.HandleClickPrepare(context.Background(), payment.ClickFormRequest{
		ClickTransID:    "9001",
		ServiceID:       "77",
		ClickPaydocID:   "555",
		MerchantTransID: orderID.String(),
		Amount:          "10000.00",
		Action:          "0",
		SignTime:        signTime,
		SignString:      hex.EncodeToString(prepSum[:]),
	})
	if prepResp.Error != domain.ClickSuccess || prepResp.MerchantPrepareID == "" {
		t.Fatalf("ClickPrepare failed: %+v", prepResp)
	}

	compSum := md5.Sum([]byte("9001" + "77" + secret + orderID.String() + prepResp.MerchantPrepareID + "10000.00" + "1" + signTime))
	compResp := svc.HandleClickComplete(context.Background(), payment.ClickFormRequest{
		ClickTransID:      "9001",
		ServiceID:         "77",
		ClickPaydocID:     "555",
		MerchantTransID:   orderID.String(),
		MerchantPrepareID: prepResp.MerchantPrepareID,
		Amount:            "10000.00",
		Action:            "1",
		Error:             "0",
		SignTime:          signTime,
		SignString:        hex.EncodeToString(compSum[:]),
	})
	if compResp.Error != domain.ClickSuccess || compResp.MerchantConfirmID == "" {
		t.Fatalf("ClickComplete failed: %+v", compResp)
	}

	p, _ := payRepo.GetByOrderID(context.Background(), orderID)
	if p.Status != domain.PaymentStatusSucceeded {
		t.Errorf("expected succeeded status, got %s", p.Status)
	}
	if len(events) != 1 || events[0].EventType != domain.EventTypePaymentSucceeded {
		t.Errorf("expected 1 payment.succeeded outbox event, got %d", len(events))
	}
}

type stubFiscalClient struct {
	enabled bool
}

func (s *stubFiscalClient) IsEnabled() bool { return s.enabled }
func (s *stubFiscalClient) SendReceipt(_ context.Context, _ uuid.UUID, _ []click.FiscalItem) error {
	return nil
}

func TestPaymeRetryAfterCancel(t *testing.T) {
	orderID := uuid.New()
	buyerID := uuid.New()
	payRepo := newMemPaymentRepo()
	provRepo := newMemProviderTxRepo()
	var events []*domain.Event
	outboxRepo := &mockOutboxRepo{
		recordFn: func(_ context.Context, ev *domain.Event) error {
			events = append(events, ev)
			return nil
		},
	}

	uowMgr := &mockUoWManager{work: &memUoW{payments: payRepo, provTxs: provRepo, outbox: outboxRepo}}
	orderClient := &mockOrderClient{
		order: &grpcclient.OrderResponse{
			ID:          orderID,
			BuyerUserID: buyerID,
			Status:      "pending_payment",
			TotalAmount: 500000,
			Currency:    domain.CurrencyUZS,
		},
	}
	svc := payment.NewService(uowMgr, orderClient, nil, nil)
	svc.ConfigurePaymeClick(config.PaymeConfig{Key: "k", AccountField: "order_id"}, config.ClickConfig{}, config.FiscalConfig{}, nil)

	resp := svc.HandlePaymeRPC(context.Background(), payment.PaymeRPCRequest{
		ID:     1,
		Method: "CreateTransaction",
		Params: map[string]any{"id": "tx_1", "amount": float64(500000), "account": map[string]any{"order_id": orderID.String()}},
	})
	if resp.Error != nil {
		t.Fatalf("first CreateTransaction failed: %+v", resp.Error)
	}

	cancelResp := svc.HandlePaymeRPC(context.Background(), payment.PaymeRPCRequest{
		ID:     2,
		Method: "CancelTransaction",
		Params: map[string]any{"id": "tx_1", "reason": float64(1)},
	})
	if cancelResp.Error != nil {
		t.Fatalf("CancelTransaction failed: %+v", cancelResp.Error)
	}

	retryResp := svc.HandlePaymeRPC(context.Background(), payment.PaymeRPCRequest{
		ID:     3,
		Method: "CreateTransaction",
		Params: map[string]any{"id": "tx_2", "amount": float64(500000), "account": map[string]any{"order_id": orderID.String()}},
	})
	if retryResp.Error != nil {
		t.Fatalf("retry CreateTransaction failed: %+v", retryResp.Error)
	}

	perfResp := svc.HandlePaymeRPC(context.Background(), payment.PaymeRPCRequest{
		ID:     4,
		Method: "PerformTransaction",
		Params: map[string]any{"id": "tx_2"},
	})
	if perfResp.Error != nil {
		t.Fatalf("retry PerformTransaction failed: %+v", perfResp.Error)
	}

	p, _ := payRepo.GetByOrderID(context.Background(), orderID)
	if p.Status != domain.PaymentStatusSucceeded {
		t.Errorf("expected succeeded status after retry, got %s", p.Status)
	}
}

func TestDoublePaymentPreventedAcrossProviders(t *testing.T) {
	orderID := uuid.New()
	buyerID := uuid.New()
	payRepo := newMemPaymentRepo()
	provRepo := newMemProviderTxRepo()
	uowMgr := &mockUoWManager{work: &memUoW{payments: payRepo, provTxs: provRepo}}
	orderClient := &mockOrderClient{
		order: &grpcclient.OrderResponse{
			ID:          orderID,
			BuyerUserID: buyerID,
			Status:      "pending_payment",
			TotalAmount: 1000000,
			Currency:    domain.CurrencyUZS,
		},
	}

	secret := "click_secret"
	svc := payment.NewService(uowMgr, orderClient, nil, nil)
	svc.ConfigurePaymeClick(
		config.PaymeConfig{Key: "k", AccountField: "order_id"},
		config.ClickConfig{ServiceID: "77", SecretKey: secret},
		config.FiscalConfig{},
		nil,
	)

	resp := svc.HandlePaymeRPC(context.Background(), payment.PaymeRPCRequest{
		ID:     1,
		Method: "CreateTransaction",
		Params: map[string]any{"id": "tx_payme", "amount": float64(1000000), "account": map[string]any{"order_id": orderID.String()}},
	})
	if resp.Error != nil {
		t.Fatalf("Payme CreateTransaction failed: %+v", resp.Error)
	}

	signTime := "2026-12-05 12:00:00"
	prepSum := md5.Sum([]byte("9001" + "77" + secret + orderID.String() + "10000.00" + "0" + signTime))
	prepResp := svc.HandleClickPrepare(context.Background(), payment.ClickFormRequest{
		ClickTransID:    "9001",
		ServiceID:       "77",
		ClickPaydocID:   "555",
		MerchantTransID: orderID.String(),
		Amount:          "10000.00",
		Action:          "0",
		SignTime:        signTime,
		SignString:      hex.EncodeToString(prepSum[:]),
	})
	if prepResp.Error == domain.ClickSuccess {
		t.Fatal("expected ClickPrepare to be rejected while Payme transaction is active")
	}
}

func TestClickCompleteEnqueuesFiscalTask(t *testing.T) {
	orderID := uuid.New()
	buyerID := uuid.New()
	payRepo := newMemPaymentRepo()
	provRepo := newMemProviderTxRepo()
	fiscalRepo := &memFiscalTaskRepo{}
	outboxRepo := &mockOutboxRepo{}

	uowMgr := &mockUoWManager{work: &memUoW{payments: payRepo, provTxs: provRepo, fiscalTasks: fiscalRepo, outbox: outboxRepo}}
	orderClient := &mockOrderClient{
		order: &grpcclient.OrderResponse{
			ID:          orderID,
			BuyerUserID: buyerID,
			Status:      "pending_payment",
			TotalAmount: 1000000,
			Currency:    domain.CurrencyUZS,
		},
	}

	secret := "click_secret"
	svc := payment.NewService(uowMgr, orderClient, nil, nil)
	svc.ConfigurePaymeClick(
		config.PaymeConfig{},
		config.ClickConfig{ServiceID: "77", SecretKey: secret},
		config.FiscalConfig{},
		&stubFiscalClient{enabled: true},
	)

	signTime := "2026-12-05 12:00:00"
	prepSum := md5.Sum([]byte("9002" + "77" + secret + orderID.String() + "10000.00" + "0" + signTime))
	prepResp := svc.HandleClickPrepare(context.Background(), payment.ClickFormRequest{
		ClickTransID:    "9002",
		ServiceID:       "77",
		ClickPaydocID:   "556",
		MerchantTransID: orderID.String(),
		Amount:          "10000.00",
		Action:          "0",
		SignTime:        signTime,
		SignString:      hex.EncodeToString(prepSum[:]),
	})
	if prepResp.Error != domain.ClickSuccess {
		t.Fatalf("ClickPrepare failed: %+v", prepResp)
	}

	compSum := md5.Sum([]byte("9002" + "77" + secret + orderID.String() + prepResp.MerchantPrepareID + "10000.00" + "1" + signTime))
	compResp := svc.HandleClickComplete(context.Background(), payment.ClickFormRequest{
		ClickTransID:      "9002",
		ServiceID:         "77",
		ClickPaydocID:     "556",
		MerchantTransID:   orderID.String(),
		MerchantPrepareID: prepResp.MerchantPrepareID,
		Amount:            "10000.00",
		Action:            "1",
		Error:             "0",
		SignTime:          signTime,
		SignString:        hex.EncodeToString(compSum[:]),
	})
	if compResp.Error != domain.ClickSuccess {
		t.Fatalf("ClickComplete failed: %+v", compResp)
	}
	if len(fiscalRepo.tasks) != 1 {
		t.Fatalf("expected 1 fiscal task enqueued, got %d", len(fiscalRepo.tasks))
	}
	if fiscalRepo.tasks[0].OrderID != orderID || fiscalRepo.tasks[0].Status != domain.FiscalTaskStatusPending {
		t.Errorf("unexpected fiscal task: %+v", fiscalRepo.tasks[0])
	}
}
