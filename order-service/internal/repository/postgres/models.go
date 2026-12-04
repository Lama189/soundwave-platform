package postgres

import (
	"time"

	"github.com/Lama189/soundwave-platform/order-service/internal/domain"
	"github.com/google/uuid"
)

type orderModel struct {
	ID                uuid.UUID  `db:"id"`
	BuyerUserID       uuid.UUID  `db:"buyer_user_id"`
	Status            string     `db:"status"`
	TotalAmount       int64      `db:"total_amount"`
	Currency          string     `db:"currency"`
	PaymentID         *uuid.UUID `db:"payment_id"`
	FailureReason     *string    `db:"failure_reason"`
	SagaStatus        string     `db:"saga_status"`
	SagaStep          string     `db:"saga_step"`
	SagaFailureReason *string    `db:"saga_failure_reason"`
	StepTimeoutAt     *time.Time `db:"step_timeout_at"`
	StepRetries       int        `db:"step_retries"`
	CreatedAt         time.Time  `db:"created_at"`
	UpdatedAt         time.Time  `db:"updated_at"`
}

func (m *orderModel) toDomain(items []domain.OrderItem) *domain.Order {
	saga := domain.SagaState{
		Status:        domain.SagaStatus(m.SagaStatus),
		Step:          domain.SagaStep(m.SagaStep),
		StepRetries:   m.StepRetries,
		FailureReason: m.SagaFailureReason,
		StepTimeoutAt: m.StepTimeoutAt,
		UpdatedAt:     m.UpdatedAt,
	}
	if saga.Status == "" {
		saga = domain.InitialSagaState()
	}

	return domain.RestoreOrder(
		m.ID,
		m.BuyerUserID,
		domain.OrderStatus(m.Status),
		items,
		m.TotalAmount,
		domain.Currency(m.Currency),
		m.PaymentID,
		m.FailureReason,
		m.CreatedAt,
		m.UpdatedAt,
		saga,
	)
}

type orderItemModel struct {
	ID       uuid.UUID `db:"id"`
	OrderID  uuid.UUID `db:"order_id"`
	ItemType string    `db:"item_type"`
	ItemID   uuid.UUID `db:"item_id"`
	ArtistID uuid.UUID `db:"artist_id"`
	Price    int64     `db:"price"`
	Currency string    `db:"currency"`
}

func (m *orderItemModel) toDomain() domain.OrderItem {
	return domain.RestoreOrderItem(
		m.ID,
		m.OrderID,
		domain.ItemType(m.ItemType),
		m.ItemID,
		m.ArtistID,
		m.Price,
		domain.Currency(m.Currency),
	)
}

type eventModel struct {
	ID            uuid.UUID  `db:"id"`
	AggregateType string     `db:"aggregate_type"`
	AggregateID   uuid.UUID  `db:"aggregate_id"`
	EventType     string     `db:"event_type"`
	Payload       []byte     `db:"payload"`
	TraceContext  []byte     `db:"trace_context"`
	CreatedAt     time.Time  `db:"created_at"`
	ProcessedAt   *time.Time `db:"processed_at"`
	LockedUntil   *time.Time `db:"locked_until"`
	LockedBy      *string    `db:"locked_by"`
	RetryCount    int        `db:"retry_count"`
	LastError     *string    `db:"last_error"`
}

func (m *eventModel) toDomain() *domain.Event {
	e := domain.RestoreEvent(
		m.ID,
		domain.AggregateType(m.AggregateType),
		m.AggregateID,
		domain.EventType(m.EventType),
		m.Payload,
		m.CreatedAt,
		m.ProcessedAt,
	)
	e.TraceContext = m.TraceContext
	return e
}
