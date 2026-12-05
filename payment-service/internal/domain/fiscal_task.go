package domain

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

type FiscalTaskStatus string

const (
	FiscalTaskStatusPending   FiscalTaskStatus = "pending"
	FiscalTaskStatusCompleted FiscalTaskStatus = "completed"
	FiscalTaskStatusFailed    FiscalTaskStatus = "failed"
)

type FiscalTask struct {
	ID            uuid.UUID
	TransactionID uuid.UUID
	OrderID       uuid.UUID
	Provider      PaymentProvider
	Status        FiscalTaskStatus
	Attempts      int
	MaxAttempts   int
	NextRetryAt   time.Time
	LockedUntil   *time.Time
	LockedBy      *string
	LastError     *string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func NewFiscalTask(transactionID, orderID uuid.UUID, provider PaymentProvider, maxAttempts int) (*FiscalTask, error) {
	if transactionID == uuid.Nil {
		return nil, fmt.Errorf("%w: transaction id is required", ErrInvalidInput)
	}
	if orderID == uuid.Nil {
		return nil, fmt.Errorf("%w: order id is required", ErrInvalidInput)
	}
	if !provider.IsValid() {
		return nil, fmt.Errorf("%w: invalid provider %s", ErrUnsupportedProvider, provider)
	}
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	now := time.Now().UTC()
	return &FiscalTask{
		ID:            uuid.New(),
		TransactionID: transactionID,
		OrderID:       orderID,
		Provider:      provider,
		Status:        FiscalTaskStatusPending,
		Attempts:      0,
		MaxAttempts:   maxAttempts,
		NextRetryAt:   now,
		CreatedAt:     now,
		UpdatedAt:     now,
	}, nil
}
