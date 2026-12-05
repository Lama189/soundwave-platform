package worker

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/click"
	"github.com/google/uuid"
)

type OrderFetcher interface {
	GetOrder(ctx context.Context, req grpcclient.GetOrderRequest) (*grpcclient.OrderResponse, error)
}

type FiscalReceiptSender interface {
	IsEnabled() bool
	SendReceipt(ctx context.Context, txID uuid.UUID, items []click.FiscalItem) error
}

type FiscalWorker struct {
	repo         FiscalTaskRepository
	orderClient  OrderFetcher
	clickFiscal  FiscalReceiptSender
	logger       *slog.Logger
	workerID     string
	pollInterval time.Duration
	batchSize    int
	lockDuration time.Duration
	wg           sync.WaitGroup
}

func NewFiscalWorker(
	repo FiscalTaskRepository,
	orderClient OrderFetcher,
	clickFiscal FiscalReceiptSender,
	logger *slog.Logger,
) *FiscalWorker {
	if logger == nil {
		logger = slog.Default()
	}
	workerID, err := os.Hostname()
	if err != nil || workerID == "" {
		workerID = uuid.New().String()
	}
	return &FiscalWorker{
		repo:         repo,
		orderClient:  orderClient,
		clickFiscal:  clickFiscal,
		logger:       logger,
		workerID:     workerID,
		pollInterval: 2 * time.Second,
		batchSize:    20,
		lockDuration: 30 * time.Second,
	}
}

func (w *FiscalWorker) Start(ctx context.Context) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(w.pollInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				w.logger.Info("stopping fiscal worker")
				return
			case <-ticker.C:
				w.processBatch(ctx)
			}
		}
	}()
}

func (w *FiscalWorker) Wait() {
	w.wg.Wait()
}

func (w *FiscalWorker) processBatch(ctx context.Context) {
	if w.clickFiscal == nil || !w.clickFiscal.IsEnabled() {
		return
	}

	tasks, err := w.repo.ClaimPending(ctx, w.batchSize, w.lockDuration, w.workerID)
	if err != nil {
		if ctx.Err() == nil {
			w.logger.Error("failed to claim pending fiscal tasks", slog.Any("error", err))
		}
		return
	}

	for _, task := range tasks {
		if ctx.Err() != nil {
			return
		}
		w.processOne(ctx, task)
	}
}

func (w *FiscalWorker) processOne(ctx context.Context, task *domain.FiscalTask) {
	taskCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	var items []click.FiscalItem
	if w.orderClient != nil {
		order, err := w.orderClient.GetOrder(taskCtx, grpcclient.GetOrderRequest{OrderID: task.OrderID})
		if err != nil {
			w.logger.WarnContext(taskCtx, "failed to fetch order items for fiscal receipt, using fallback item",
				slog.String("order_id", task.OrderID.String()),
				slog.Any("error", err),
			)
		} else if order != nil {
			for _, it := range order.Items {
				items = append(items, click.FiscalItem{
					Name:       it.ItemType,
					PriceTiyin: it.Price,
					Quantity:   1,
				})
			}
		}
	}

	if err := w.clickFiscal.SendReceipt(taskCtx, task.TransactionID, items); err != nil {
		backoff := fiscalBackoff(task.Attempts)
		nextRetry := time.Now().UTC().Add(backoff)
		w.logger.WarnContext(taskCtx, "fiscal receipt attempt failed",
			slog.String("task_id", task.ID.String()),
			slog.String("tx_id", task.TransactionID.String()),
			slog.Int("attempt", task.Attempts+1),
			slog.Duration("retry_in", backoff),
			slog.Any("error", err),
		)
		if recErr := w.repo.RecordFailure(ctx, task.ID, err.Error(), nextRetry); recErr != nil {
			w.logger.Error("failed to record fiscal task failure", slog.String("task_id", task.ID.String()), slog.Any("error", recErr))
		}
		return
	}

	if err := w.repo.MarkCompleted(ctx, task.ID); err != nil {
		w.logger.Error("failed to mark fiscal task completed", slog.String("task_id", task.ID.String()), slog.Any("error", err))
		return
	}
	w.logger.Info("fiscal receipt sent", slog.String("task_id", task.ID.String()), slog.String("tx_id", task.TransactionID.String()))
}

func fiscalBackoff(attempts int) time.Duration {
	if attempts < 0 {
		attempts = 0
	}
	if attempts > 6 {
		attempts = 6
	}
	return time.Duration(10*(1<<attempts)) * time.Second
}
