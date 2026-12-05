package uow

import (
	"context"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/google/uuid"
)

type UnitOfWork interface {
	Payments() PaymentRepository
	ProviderTransactions() ProviderTransactionRepository
	FiscalTasks() FiscalTaskRepository
	WebhookEvents() WebhookEventRepository
	Outbox() OutboxRepository
	ProcessedCommands() ProcessedCommandRepository
}

type Manager interface {
	Do(ctx context.Context, fn func(work UnitOfWork) error) error
}

type OutboxRepository interface {
	Record(ctx context.Context, event *domain.Event) error
}

type PaymentRepository interface {
	Create(ctx context.Context, payment *domain.Payment) error
	GetByID(ctx context.Context, id uuid.UUID) (*domain.Payment, error)
	GetByIDForUpdate(ctx context.Context, id uuid.UUID) (*domain.Payment, error)
	GetByExternalID(ctx context.Context, externalID string) (*domain.Payment, error)
	GetByExternalIDForUpdate(ctx context.Context, externalID string) (*domain.Payment, error)
	GetByProviderAndExternalIDForUpdate(ctx context.Context, provider domain.PaymentProvider, externalID string) (*domain.Payment, error)
	GetByIdempotencyKey(ctx context.Context, key string) (*domain.Payment, error)
	GetByOrderID(ctx context.Context, orderID uuid.UUID) (*domain.Payment, error)
	GetByOrderIDForUpdate(ctx context.Context, orderID uuid.UUID) (*domain.Payment, error)
	Update(ctx context.Context, payment *domain.Payment) error
}

type ProviderTransactionRepository interface {
	Add(ctx context.Context, tx *domain.ProviderTransaction) error
	GetByID(ctx context.Context, id uuid.UUID) (*domain.ProviderTransaction, error)
	GetByProviderExternalID(ctx context.Context, provider domain.PaymentProvider, externalID string) (*domain.ProviderTransaction, error)
	GetByProviderExternalIDForUpdate(ctx context.Context, provider domain.PaymentProvider, externalID string) (*domain.ProviderTransaction, error)
	HasActiveTransaction(ctx context.Context, orderID uuid.UUID, provider domain.PaymentProvider, minCreateTimeMs int64) (bool, error)
	HasAnyActiveTransaction(ctx context.Context, orderID uuid.UUID, paymeMinCreateTimeMs int64) (bool, error)
	ListPaymeByPeriod(ctx context.Context, fromMs, toMs int64) ([]*domain.ProviderTransaction, error)
	Update(ctx context.Context, tx *domain.ProviderTransaction) error
	UpdateFiscalData(ctx context.Context, id uuid.UUID, fiscalData map[string]any) error
	GetPaymeKey(ctx context.Context) (*domain.PaymeKey, error)
	UpsertPaymeKey(ctx context.Context, key *domain.PaymeKey) error
}

type WebhookEventRepository interface {
	Create(ctx context.Context, event *domain.WebhookEvent) error
	GetByID(ctx context.Context, id uuid.UUID) (*domain.WebhookEvent, error)
	GetByProviderAndExternalID(ctx context.Context, provider domain.PaymentProvider, externalEventID string) (*domain.WebhookEvent, error)
	GetByProviderAndExternalIDForUpdate(ctx context.Context, provider domain.PaymentProvider, externalEventID string) (*domain.WebhookEvent, error)
	Update(ctx context.Context, event *domain.WebhookEvent) error
}

type FiscalTaskRepository interface {
	Enqueue(ctx context.Context, task *domain.FiscalTask) error
}

type ProcessedCommandRepository interface {
	HasBeenProcessed(ctx context.Context, commandID uuid.UUID) (bool, error)
	MarkProcessed(ctx context.Context, commandID, sagaID uuid.UUID, commandName string) error
}
