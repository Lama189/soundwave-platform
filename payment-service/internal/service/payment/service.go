package payment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/config"
	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/payment-service/internal/metrics"
	"github.com/Lama189/soundwave-platform/payment-service/internal/uow"
	"github.com/google/uuid"
)

type Service struct {
	uow         uow.Manager
	orderClient OrderClient
	gateways    map[domain.PaymentProvider]PaymentGateway
	paymeCfg    config.PaymeConfig
	clickCfg    config.ClickConfig
	fiscalCfg   config.FiscalConfig
	clickFiscal ClickFiscalClient
	logger      *slog.Logger
}

func NewService(uow uow.Manager, orderClient OrderClient, gateways map[domain.PaymentProvider]PaymentGateway, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		uow:         uow,
		orderClient: orderClient,
		gateways:    gateways,
		logger:      logger,
	}
}

func (s *Service) ConfigurePaymeClick(
	paymeCfg config.PaymeConfig,
	clickCfg config.ClickConfig,
	fiscalCfg config.FiscalConfig,
	clickFiscal ClickFiscalClient,
) {
	s.paymeCfg = paymeCfg
	s.clickCfg = clickCfg
	s.fiscalCfg = fiscalCfg
	s.clickFiscal = clickFiscal
}

func (s *Service) CreatePaymentSession(ctx context.Context, input CreatePaymentSessionInput) (_ *PaymentSessionOutput, err error) {
	start := time.Now()
	defer func() {
		metrics.ObservePaymentOperation("create_session", start, err)
	}()

	if err := input.Validate(); err != nil {
		s.logger.WarnContext(ctx, "invalid create payment session input", slog.Any("error", err))
		return nil, err
	}

	gateway, ok := s.gateways[input.Provider]
	if !ok {
		s.logger.WarnContext(ctx, "unsupported payment provider", slog.String("provider", string(input.Provider)))
		return nil, fmt.Errorf("%w: %s", domain.ErrUnsupportedProvider, input.Provider)
	}

	var existingPayment *domain.Payment
	err = s.uow.Do(ctx, func(work uow.UnitOfWork) error {
		p, err := work.Payments().GetByIdempotencyKey(ctx, input.IdempotencyKey)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			return err
		}

		existingPayment = p
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("check idempotency key: %w", err)
	}

	if existingPayment != nil {
		if existingPayment.OrderID != input.OrderID || existingPayment.PayerUserID != input.PayerUserID {
			return nil, fmt.Errorf("%w: idempotency key %s already used for different order/user", domain.ErrConflict,
				input.IdempotencyKey)
		}
		return toPaymentSessionOutput(existingPayment, existingPayment.RedirectURL), nil
	}

	order, err := s.orderClient.GetOrder(ctx, grpcclient.GetOrderRequest{
		OrderID:     input.OrderID,
		BuyerUserID: &input.PayerUserID,
	})
	if err != nil {
		return nil, fmt.Errorf("fetch order %s: %w", input.OrderID, err)
	}

	if order.BuyerUserID != input.PayerUserID {
		return nil, fmt.Errorf("%w: user %s is not the buyer of order %s", domain.ErrForbidden, input.PayerUserID, input.OrderID)
	}

	if order.Status != "pending_payment" {
		if order.Status == "paid" {
			return nil, domain.ErrOrderAlreadyPaid
		}
		return nil, fmt.Errorf("%w: cannot pay order in status %q", domain.ErrConflict, order.Status)
	}

	payment, err := domain.NewPayment(
		order.ID,
		input.PayerUserID,
		order.TotalAmount,
		order.Currency,
		input.Provider,
		input.IdempotencyKey,
	)
	if err != nil {
		return nil, fmt.Errorf("create payment aggregate: %w", err)
	}

	session, err := gateway.CreateSession(ctx, domain.SessionParams{
		PaymentID:      payment.ID,
		OrderID:        payment.OrderID,
		Amount:         payment.Amount,
		Currency:       payment.Currency,
		CustomerEmail:  input.CustomerEmail,
		IdempotencyKey: input.IdempotencyKey,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrProviderCommunication, err)
	}

	payment.RedirectURL = session.RedirectURL
	if session.ExternalID != "" {
		if err := payment.MarkProcessing(session.ExternalID, session.ClientSecret); err != nil {
			return nil, fmt.Errorf("transition payment to processing: %w", err)
		}
	}

	var racedPayment *domain.Payment
	err = s.uow.Do(ctx, func(work uow.UnitOfWork) error {
		return work.Payments().Create(ctx, payment)
	})
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			_ = s.uow.Do(ctx, func(work uow.UnitOfWork) error {
				p, getErr := work.Payments().GetByIdempotencyKey(ctx, input.IdempotencyKey)
				if getErr == nil {
					racedPayment = p
				}
				return getErr
			})
			if racedPayment != nil {
				if racedPayment.OrderID != input.OrderID || racedPayment.PayerUserID != input.PayerUserID {
					return nil, fmt.Errorf("%w: idempotency key %s already used for different order/user", domain.ErrConflict,
						input.IdempotencyKey)
				}
				return toPaymentSessionOutput(racedPayment, racedPayment.RedirectURL), nil
			}
		}
		s.logger.ErrorContext(ctx, "failed to save payment", slog.String("payment_id", payment.ID.String()), slog.Any("error", err))
		return nil, fmt.Errorf("save payment: %w", err)
	}

	s.logger.InfoContext(ctx, "payment session created",
		slog.String("payment_id", payment.ID.String()),
		slog.String("order_id", payment.OrderID.String()),
		slog.String("provider", string(payment.Provider)),
	)

	output := toPaymentSessionOutput(payment, session.RedirectURL)
	output.ExpiresAt = session.ExpiresAt
	return output, nil
}

func (s *Service) HandleWebhook(ctx context.Context, input HandleWebhookInput) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObservePaymentOperation("handle_webhook", start, err)
	}()

	gateway, ok := s.gateways[input.Provider]
	if !ok {
		s.logger.WarnContext(ctx, "unsupported webhook provider", slog.String("provider", string(input.Provider)))
		return fmt.Errorf("%w: %s", domain.ErrUnsupportedProvider, input.Provider)
	}

	normalizedEvent, err := gateway.ParseAndVerifyWebhook(ctx, input.Payload, input.Signature)
	if err != nil {
		s.logger.WarnContext(ctx, "webhook verification failed", slog.String("provider", string(input.Provider)), slog.Any("error", err))
		return fmt.Errorf("verify and parse webhook: %w", err)
	}

	return s.uow.Do(ctx, func(work uow.UnitOfWork) error {
		existingEvent, err := work.WebhookEvents().GetByProviderAndExternalIDForUpdate(ctx, input.Provider, normalizedEvent.ExternalEventID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("check webhook event duplicate: %w", err)
		}

		if existingEvent != nil && existingEvent.IsTerminal() {
			return nil
		}

		var webhookEv *domain.WebhookEvent
		if existingEvent == nil {
			webhookEv, err = domain.NewWebhookEvent(input.Provider, normalizedEvent.ExternalEventID, string(normalizedEvent.Type), input.Payload)
			if err != nil {
				return fmt.Errorf("create webhook event entity: %w", err)
			}

			if err := work.WebhookEvents().Create(ctx, webhookEv); err != nil {
				return fmt.Errorf("persist webhook event: %w", err)
			}
		} else {
			webhookEv = existingEvent
		}

		if normalizedEvent.Type == domain.WebhookTypeIgnored {
			_ = webhookEv.MarkIgnored("event type not actionable")
			return work.WebhookEvents().Update(ctx, webhookEv)
		}

		payment, err := work.Payments().GetByProviderAndExternalIDForUpdate(ctx, input.Provider, normalizedEvent.ExternalPaymentID)
		if err != nil {
			_ = webhookEv.MarkFailed(err)
			_ = work.WebhookEvents().Update(ctx, webhookEv)
			return fmt.Errorf("find payment by external_id %s: %w", normalizedEvent.ExternalPaymentID, err)
		}

		var outboxEvent *domain.Event

		switch normalizedEvent.Type {

		case domain.WebhookTypePaymentSucceeded:
			if err := payment.MarkSucceeded(normalizedEvent.ExternalPaymentID); err != nil {
				if errors.Is(err, domain.ErrPaymentAlreadyCompleted) {
					_ = webhookEv.MarkProcessed()
					return work.WebhookEvents().Update(ctx, webhookEv)
				}
				return fmt.Errorf("mark payment succeeded: %w", err)
			}

			outboxEvent, err = domain.NewEvent(
				domain.AggregateTypePayment,
				payment.ID,
				domain.EventTypePaymentSucceeded,
				domain.PaymentSucceededPayload{
					PaymentID:      payment.ID,
					OrderID:        payment.OrderID,
					PayerUserID:    payment.PayerUserID,
					Amount:         payment.Amount,
					Currency:       payment.Currency,
					Provider:       payment.Provider,
					ExternalID:     payment.ExternalID,
					IdempotencyKey: payment.IdempotencyKey,
				},
			)
			if err != nil {
				return fmt.Errorf("create payment.succeeded outbox event: %w", err)
			}

		case domain.WebhookTypePaymentFailed:
			if err := payment.MarkFailed(normalizedEvent.FailureReason, normalizedEvent.ExternalPaymentID); err != nil {
				if errors.Is(err, domain.ErrPaymentAlreadyCompleted) {
					_ = webhookEv.MarkProcessed()
					return work.WebhookEvents().Update(ctx, webhookEv)
				}
				return fmt.Errorf("mark payment failed: %w", err)
			}

			outboxEvent, err = domain.NewEvent(
				domain.AggregateTypePayment,
				payment.ID,
				domain.EventTypePaymentFailed,
				domain.PaymentFailedPayload{
					PaymentID:     payment.ID,
					OrderID:       payment.OrderID,
					FailureReason: normalizedEvent.FailureReason,
				},
			)
			if err != nil {
				return fmt.Errorf("create payment.failed outbox event: %w", err)
			}

		case domain.WebhookTypePaymentRefunded:
			if err := payment.MarkRefunded(); err != nil {
				if errors.Is(err, domain.ErrPaymentAlreadyCompleted) {
					_ = webhookEv.MarkProcessed()
					return work.WebhookEvents().Update(ctx, webhookEv)
				}
				return fmt.Errorf("mark payment refunded: %w", err)
			}

			outboxEvent, err = domain.NewEvent(
				domain.AggregateTypePayment,
				payment.ID,
				domain.EventTypePaymentRefunded,
				domain.PaymentRefundedPayload{
					PaymentID:  payment.ID,
					OrderID:    payment.OrderID,
					ExternalID: payment.ExternalID,
				},
			)
			if err != nil {
				return fmt.Errorf("create payment.refunded outbox event: %w", err)
			}
		}

		if err := work.Payments().Update(ctx, payment); err != nil {
			return fmt.Errorf("update payment status: %w", err)
		}

		if outboxEvent != nil {
			if err := work.Outbox().Record(ctx, outboxEvent); err != nil {
				return fmt.Errorf("record outbox event %s: %w", outboxEvent.EventType, err)
			}
		}

		_ = webhookEv.MarkProcessed()
		if err := work.WebhookEvents().Update(ctx, webhookEv); err != nil {
			return fmt.Errorf("update webhook event status: %w", err)
		}

		s.logger.InfoContext(ctx, "webhook processed",
			slog.String("provider", string(input.Provider)),
			slog.String("event_type", string(normalizedEvent.Type)),
			slog.String("payment_id", payment.ID.String()),
			slog.String("order_id", payment.OrderID.String()),
		)

		return nil
	})
}

func (s *Service) GetPaymentByID(ctx context.Context, paymentID uuid.UUID) (_ *PaymentOutput, err error) {
	start := time.Now()
	defer func() {
		metrics.ObservePaymentOperation("get_by_id", start, err)
	}()
	if paymentID == uuid.Nil {
		return nil, fmt.Errorf("%w: payment id is required", domain.ErrInvalidInput)
	}

	var payment *domain.Payment
	err = s.uow.Do(ctx, func(work uow.UnitOfWork) error {
		p, err := work.Payments().GetByID(ctx, paymentID)
		if err != nil {
			return err
		}

		payment = p
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("get payment by id %s: %w", paymentID, err)
	}

	return toPaymentOutput(payment), nil
}

func (s *Service) GetPaymentByOrderID(ctx context.Context, orderID uuid.UUID) (_ *PaymentOutput, err error) {
	start := time.Now()
	defer func() {
		metrics.ObservePaymentOperation("get_by_order_id", start, err)
	}()
	if orderID == uuid.Nil {
		return nil, fmt.Errorf("%w: order id is required", domain.ErrInvalidInput)
	}

	var payment *domain.Payment
	err = s.uow.Do(ctx, func(work uow.UnitOfWork) error {
		p, err := work.Payments().GetByOrderID(ctx, orderID)
		if err != nil {
			return err
		}
		payment = p
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("get payment by order id %s: %w", orderID, err)
	}

	return toPaymentOutput(payment), nil
}

func (s *Service) ProcessRefundCommand(ctx context.Context, input RefundCommandInput) (err error) {
	start := time.Now()
	defer func() {
		metrics.ObservePaymentOperation("process_refund", start, err)
	}()

	if err := input.Validate(); err != nil {
		s.logger.WarnContext(ctx, "invalid refund command input", slog.Any("error", err))
		return err
	}

	return s.uow.Do(ctx, func(work uow.UnitOfWork) error {
		alreadyProcessed, err := work.ProcessedCommands().HasBeenProcessed(ctx, input.CommandID)
		if err != nil {
			s.logger.ErrorContext(ctx, "failed to check inbox for refund", slog.String("command_id", input.CommandID.String()), slog.Any("error", err))
			return fmt.Errorf("check inbox: %w", err)
		}
		if alreadyProcessed {
			s.logger.InfoContext(ctx, "refund command already processed, skipping", slog.String("command_id", input.CommandID.String()))
			return nil
		}

		payment, err := work.Payments().GetByOrderIDForUpdate(ctx, input.OrderID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return s.recordSagaRefundFailure(ctx, work, input, uuid.Nil, fmt.Sprintf("payment for order %s not found", input.OrderID))
			}
			return fmt.Errorf("get payment by order id %s: %w", input.OrderID, err)
		}

		if payment.Status != domain.PaymentStatusRefunded {
			if err := payment.MarkRefunded(); err != nil {
				return s.recordSagaRefundFailure(ctx, work, input, payment.ID, err.Error())
			}
			if gateway, ok := s.gateways[payment.Provider]; ok && payment.ExternalID != "" {
				refundTargetID := payment.ExternalID
				if payment.Provider == domain.PaymentProviderClick && work.ProviderTransactions() != nil {
					tx, txErr := work.ProviderTransactions().GetByProviderExternalIDForUpdate(ctx, domain.PaymentProviderClick, payment.ExternalID)
					if txErr != nil {
						return fmt.Errorf("load click transaction for refund: %w", txErr)
					}
					if tx == nil || tx.PaydocID == nil {
						return fmt.Errorf("%w: missing click_paydoc_id for refund", domain.ErrProviderCommunication)
					}
					refundTargetID = strconv.FormatInt(*tx.PaydocID, 10)
				}
				if err := gateway.Refund(ctx, refundTargetID, payment.Amount, input.Reason); err != nil {
					if errors.Is(err, domain.ErrUnsupportedProvider) {
						return s.recordSagaRefundFailure(ctx, work, input, payment.ID, err.Error())
					}
					return fmt.Errorf("refund via gateway %s: %w", payment.Provider, err)
				}
			}
			if payment.Provider == domain.PaymentProviderPayme && payment.ExternalID != "" && work.ProviderTransactions() != nil {
				tx, txErr := work.ProviderTransactions().GetByProviderExternalIDForUpdate(ctx, domain.PaymentProviderPayme, payment.ExternalID)
				if txErr == nil && tx != nil && tx.State == domain.PaymeStatePerformed {
					tx.MarkPaymeCancelled(5, nowMs())
					if updErr := work.ProviderTransactions().Update(ctx, tx); updErr != nil {
						return updErr
					}
				}
			}
			if err := work.Payments().Update(ctx, payment); err != nil {
				return fmt.Errorf("update payment status: %w", err)
			}
		}

		replyPayload := domain.PaymentSagaReplyPayload{
			CommandID: input.CommandID,
			SagaID:    input.SagaID,
			OrderID:   input.OrderID,
			Success:   true,
		}

		replyEvent, err := domain.NewEvent(
			domain.AggregateTypePayment,
			payment.ID,
			domain.EventTypeSagaReplyPaymentRefunded,
			replyPayload,
		)
		if err != nil {
			return fmt.Errorf("create outbox reply event: %w", err)
		}

		if err := work.Outbox().Record(ctx, replyEvent); err != nil {
			return fmt.Errorf("record outbox reply: %w", err)
		}

		if err := work.ProcessedCommands().MarkProcessed(ctx, input.CommandID, input.SagaID, "payment.refund"); err != nil {
			return fmt.Errorf("mark command in inbox: %w", err)
		}

		s.logger.InfoContext(ctx, "refund command processed",
			slog.String("payment_id", payment.ID.String()),
			slog.String("order_id", input.OrderID.String()),
		)

		return nil
	})
}

func (s *Service) recordSagaRefundFailure(ctx context.Context, work uow.UnitOfWork, input RefundCommandInput, paymentID uuid.UUID, reason string) error {
	aggregateID := paymentID
	if aggregateID == uuid.Nil {
		aggregateID = input.OrderID
	}

	replyPayload := domain.PaymentSagaReplyPayload{
		CommandID: input.CommandID,
		SagaID:    input.SagaID,
		OrderID:   input.OrderID,
		Success:   false,
		Error:     reason,
	}

	replyEvent, err := domain.NewEvent(
		domain.AggregateTypePayment,
		aggregateID,
		domain.EventTypeSagaReplyPaymentFailed,
		replyPayload,
	)
	if err != nil {
		return fmt.Errorf("create outbox failure reply event: %w", err)
	}

	if err := work.Outbox().Record(ctx, replyEvent); err != nil {
		return fmt.Errorf("record outbox failure reply: %w", err)
	}

	if err := work.ProcessedCommands().MarkProcessed(ctx, input.CommandID, input.SagaID, "payment.refund"); err != nil {
		return fmt.Errorf("mark failed refund command in inbox: %w", err)
	}

	s.logger.WarnContext(ctx, "refund command failed with saga reply",
		slog.String("order_id", input.OrderID.String()),
		slog.String("reason", reason),
	)
	return nil
}

func (s *Service) resolveOrCreatePaymentForProvider(
	ctx context.Context,
	u uow.UnitOfWork,
	order *grpcclient.OrderResponse,
	provider domain.PaymentProvider,
	externalID string,
) (*domain.Payment, error) {
	p, err := u.Payments().GetByOrderIDForUpdate(ctx, order.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	if p != nil && p.Status == domain.PaymentStatusSucceeded {
		return nil, domain.ErrOrderAlreadyPaid
	}
	if p == nil || p.Status == domain.PaymentStatusCancelled || p.Status == domain.PaymentStatusFailed || p.Status == domain.PaymentStatusRefunded {
		p, err = domain.NewPayment(
			order.ID,
			order.BuyerUserID,
			order.TotalAmount,
			order.Currency,
			provider,
			fmt.Sprintf("%s:%s", provider, externalID),
		)
		if err != nil {
			return nil, err
		}
		if err := p.MarkProcessing(externalID, ""); err != nil {
			return nil, err
		}
		if err := u.Payments().Create(ctx, p); err != nil {
			return nil, err
		}
		return p, nil
	}
	if p.Status == domain.PaymentStatusPending || p.Status == domain.PaymentStatusProcessing {
		if p.Provider != provider || p.ExternalID != externalID {
			if err := p.ReassignProvider(provider, externalID); err != nil {
				return nil, err
			}
			if err := u.Payments().Update(ctx, p); err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}
