package domain

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

const (
	PaymeTimeoutMs       int64 = 12 * 60 * 60 * 1000
	PaymeStateCreated          = 1
	PaymeStatePerformed        = 2
	PaymeStateCancelled        = -1
	PaymeStateCancelPaid       = -2

	ClickStatePrepared  = 1
	ClickStatePaid      = 2
	ClickStateCancelled = -1
)

const (
	PaymeErrWrongMethodType = -32300
	PaymeErrParseError      = -32700
	PaymeErrBadRequest      = -32600
	PaymeErrNoSuchMethod    = -32601
	PaymeErrNoAccess        = -32504
	PaymeErrSystemError     = -32400
	PaymeErrWrongAmount     = -31001
	PaymeErrNotFound        = -31003
	PaymeErrCannotCancel    = -31007
	PaymeErrCannotPerform   = -31008
	PaymeErrOrderNotFound   = -31050
	PaymeErrOrderPaid       = -31051
	PaymeErrOrderClosed     = -31052
	PaymeErrOrderBusy       = -31053
	PaymeErrReceiptNotFound = -32001
)

const (
	ClickSuccess          = 0
	ClickErrSignFailed    = -1
	ClickErrWrongAmount   = -2
	ClickErrNoAction      = -3
	ClickErrAlreadyPaid   = -4
	ClickErrNoOrder       = -5
	ClickErrNoTransaction = -6
	ClickErrUpdateFailed  = -7
	ClickErrBadRequest    = -8
	ClickErrCancelled     = -9
)

type PaymeError struct {
	Code int
	Data string
}

func (e *PaymeError) Error() string {
	return fmt.Sprintf("payme error %d (%s)", e.Code, e.Data)
}

type ClickError struct {
	Code int
}

func (e *ClickError) Error() string {
	return fmt.Sprintf("click error %d", e.Code)
}

type ProviderTransaction struct {
	ID            uuid.UUID
	PaymentID     uuid.UUID
	OrderID       uuid.UUID
	Provider      PaymentProvider
	ExternalID    string
	PaydocID      *int64
	AmountTiyin   int64
	State         int
	CreateTimeMs  int64
	PerformTimeMs int64
	CancelTimeMs  int64
	CancelReason  *int
	FiscalData    map[string]any
	RawAccount    map[string]any
	Note          *string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

func NewProviderTransaction(
	paymentID uuid.UUID,
	orderID uuid.UUID,
	provider PaymentProvider,
	externalID string,
	amountTiyin int64,
	state int,
	createTimeMs int64,
) *ProviderTransaction {
	now := time.Now().UTC()
	return &ProviderTransaction{
		ID:           uuid.New(),
		PaymentID:    paymentID,
		OrderID:      orderID,
		Provider:     provider,
		ExternalID:   externalID,
		AmountTiyin:  amountTiyin,
		State:        state,
		CreateTimeMs: createTimeMs,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

func (t *ProviderTransaction) IsPaymeExpired(nowMs int64) bool {
	return t.Provider == PaymentProviderPayme &&
		t.State == PaymeStateCreated &&
		nowMs-t.CreateTimeMs > PaymeTimeoutMs
}

func (t *ProviderTransaction) MarkPaymePerformed(nowMs int64) {
	t.State = PaymeStatePerformed
	t.PerformTimeMs = nowMs
	t.UpdatedAt = time.Now().UTC()
}

func (t *ProviderTransaction) MarkPaymeCancelled(reason int, nowMs int64) {
	if t.State == PaymeStateCreated {
		t.State = PaymeStateCancelled
	} else {
		t.State = PaymeStateCancelPaid
	}
	t.CancelReason = &reason
	t.CancelTimeMs = nowMs
	t.UpdatedAt = time.Now().UTC()
}

type PaymeKey struct {
	ID             int
	KeyValue       string
	EnvFingerprint string
	UpdatedAt      time.Time
}
