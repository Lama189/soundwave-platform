package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/google/uuid"
)

type FiscalTaskRepository struct {
	db DB
}

func NewFiscalTaskRepository(db DB) *FiscalTaskRepository {
	return &FiscalTaskRepository{db: db}
}

func (r *FiscalTaskRepository) Enqueue(ctx context.Context, task *domain.FiscalTask) error {
	const query = `
		INSERT INTO fiscal_tasks (
			id, transaction_id, order_id, provider, status, attempts, max_attempts, next_retry_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (transaction_id) DO NOTHING;
	`
	_, err := r.db.Exec(
		ctx,
		query,
		task.ID,
		task.TransactionID,
		task.OrderID,
		string(task.Provider),
		string(task.Status),
		task.Attempts,
		task.MaxAttempts,
		task.NextRetryAt,
		task.CreatedAt,
		task.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("enqueue fiscal task %s: %w", task.ID, mapError(err))
	}
	return nil
}

func (r *FiscalTaskRepository) ClaimPending(ctx context.Context, limit int, lockDuration time.Duration, workerID string) ([]*domain.FiscalTask, error) {
	const query = `
		WITH available AS (
			SELECT id
			FROM fiscal_tasks
			WHERE status = 'pending'
			  AND next_retry_at <= $1
			  AND (locked_until IS NULL OR locked_until < $1)
			ORDER BY next_retry_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE fiscal_tasks
		SET locked_until = $3,
		    locked_by = $4,
		    updated_at = $1
		FROM available
		WHERE fiscal_tasks.id = available.id
		RETURNING
			fiscal_tasks.id,
			fiscal_tasks.transaction_id,
			fiscal_tasks.order_id,
			fiscal_tasks.provider,
			fiscal_tasks.status,
			fiscal_tasks.attempts,
			fiscal_tasks.max_attempts,
			fiscal_tasks.next_retry_at,
			fiscal_tasks.locked_until,
			fiscal_tasks.locked_by,
			fiscal_tasks.last_error,
			fiscal_tasks.created_at,
			fiscal_tasks.updated_at;
	`
	now := time.Now().UTC()
	lockedUntil := now.Add(lockDuration)

	rows, err := r.db.Query(ctx, query, now, limit, lockedUntil, workerID)
	if err != nil {
		return nil, fmt.Errorf("claim pending fiscal tasks: %w", mapError(err))
	}
	defer rows.Close()

	tasks := make([]*domain.FiscalTask, 0, limit)
	for rows.Next() {
		var t domain.FiscalTask
		var provStr, statusStr string
		if err := rows.Scan(
			&t.ID,
			&t.TransactionID,
			&t.OrderID,
			&provStr,
			&statusStr,
			&t.Attempts,
			&t.MaxAttempts,
			&t.NextRetryAt,
			&t.LockedUntil,
			&t.LockedBy,
			&t.LastError,
			&t.CreatedAt,
			&t.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan fiscal task: %w", err)
		}
		t.Provider = domain.PaymentProvider(provStr)
		t.Status = domain.FiscalTaskStatus(statusStr)
		tasks = append(tasks, &t)
	}
	return tasks, rows.Err()
}

func (r *FiscalTaskRepository) MarkCompleted(ctx context.Context, id uuid.UUID) error {
	const query = `
		UPDATE fiscal_tasks
		SET status = 'completed',
		    locked_until = NULL,
		    locked_by = NULL,
		    last_error = NULL,
		    updated_at = NOW()
		WHERE id = $1;
	`
	_, err := r.db.Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("mark fiscal task %s completed: %w", id, mapError(err))
	}
	return nil
}

func (r *FiscalTaskRepository) RecordFailure(ctx context.Context, id uuid.UUID, errMsg string, nextRetryAt time.Time) error {
	const query = `
		UPDATE fiscal_tasks
		SET attempts = attempts + 1,
		    last_error = $2,
		    locked_until = NULL,
		    locked_by = NULL,
		    next_retry_at = $3,
		    status = CASE
		        WHEN attempts + 1 >= max_attempts THEN 'failed'
		        ELSE 'pending'
		    END,
		    updated_at = NOW()
		WHERE id = $1;
	`
	_, err := r.db.Exec(ctx, query, id, errMsg, nextRetryAt)
	if err != nil {
		return fmt.Errorf("record fiscal task %s failure: %w", id, mapError(err))
	}
	return nil
}
