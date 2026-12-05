package worker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/click"
	"github.com/google/uuid"
)

type stubFiscalRepo struct {
	tasks     []*domain.FiscalTask
	completed []uuid.UUID
	failed    []uuid.UUID
}

func (r *stubFiscalRepo) ClaimPending(_ context.Context, _ int, _ time.Duration, _ string) ([]*domain.FiscalTask, error) {
	out := r.tasks
	r.tasks = nil
	return out, nil
}

func (r *stubFiscalRepo) MarkCompleted(_ context.Context, id uuid.UUID) error {
	r.completed = append(r.completed, id)
	return nil
}

func (r *stubFiscalRepo) RecordFailure(_ context.Context, id uuid.UUID, _ string, _ time.Time) error {
	r.failed = append(r.failed, id)
	return nil
}

type stubOrderFetcher struct {
	order *grpcclient.OrderResponse
}

func (f *stubOrderFetcher) GetOrder(_ context.Context, _ grpcclient.GetOrderRequest) (*grpcclient.OrderResponse, error) {
	return f.order, nil
}

type stubReceiptSender struct {
	enabled bool
	err     error
	calls   int
}

func (s *stubReceiptSender) IsEnabled() bool { return s.enabled }
func (s *stubReceiptSender) SendReceipt(_ context.Context, _ uuid.UUID, _ []click.FiscalItem) error {
	s.calls++
	return s.err
}

func TestFiscalWorker_SuccessAndRetry(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	t1, _ := domain.NewFiscalTask(uuid.New(), uuid.New(), domain.PaymentProviderClick, 5)
	repo := &stubFiscalRepo{tasks: []*domain.FiscalTask{t1}}
	sender := &stubReceiptSender{enabled: true}
	fetcher := &stubOrderFetcher{order: &grpcclient.OrderResponse{Items: []grpcclient.OrderItemResponse{{ItemType: "track", Price: 1000}}}}

	w := NewFiscalWorker(repo, fetcher, sender, logger)
	w.processBatch(context.Background())

	if sender.calls != 1 || len(repo.completed) != 1 || repo.completed[0] != t1.ID {
		t.Fatalf("expected 1 completed task, calls=%d completed=%v", sender.calls, repo.completed)
	}

	t2, _ := domain.NewFiscalTask(uuid.New(), uuid.New(), domain.PaymentProviderClick, 5)
	repo.tasks = []*domain.FiscalTask{t2}
	sender.err = errors.New("ofd timeout")
	w.processBatch(context.Background())

	if len(repo.failed) != 1 || repo.failed[0] != t2.ID {
		t.Fatalf("expected 1 failed task recorded for retry, failed=%v", repo.failed)
	}
}
