package amqp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/pkg/tracing"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
)

const (
	DeadLetterExchange = "soundwave.dlx"
	DeadLetterQueue    = "soundwave.dlq"

	OrderCommandsExchange    = "order.commands"
	PaymentSagaCommandsQueue = "payment-saga-commands"
	RoutingKeyRefundPayment  = "payment.refund"
)

type OrderCommandConsumer struct {
	conn           *amqp.Connection
	paymentService PaymentService
	logger         *slog.Logger
	wg             sync.WaitGroup
}

func NewOrderCommandConsumer(conn *amqp.Connection, paymentService PaymentService, logger *slog.Logger) *OrderCommandConsumer {
	return &OrderCommandConsumer{
		conn:           conn,
		paymentService: paymentService,
		logger:         logger,
	}
}

func (c *OrderCommandConsumer) Start(ctx context.Context) error {
	ch, err := c.conn.Channel()
	if err != nil {
		return fmt.Errorf("open amqp channel: %w", err)
	}

	err = ch.ExchangeDeclare(DeadLetterExchange, "topic", true, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("declare %s exchange: %w", DeadLetterExchange, err)
	}

	dlq, err := ch.QueueDeclare(DeadLetterQueue, true, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("declare %s queue: %w", DeadLetterQueue, err)
	}

	if err := ch.QueueBind(dlq.Name, "#", DeadLetterExchange, false, nil); err != nil {
		_ = ch.Close()
		return fmt.Errorf("bind dlq %s to %s: %w", dlq.Name, DeadLetterExchange, err)
	}

	err = ch.ExchangeDeclare(OrderCommandsExchange, "direct", true, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("declare %s exchange: %w", OrderCommandsExchange, err)
	}

	queueArgs := amqp.Table{
		"x-dead-letter-exchange": DeadLetterExchange,
	}
	q, err := ch.QueueDeclare(PaymentSagaCommandsQueue, true, false, false, false, queueArgs)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("declare %s queue: %w", PaymentSagaCommandsQueue, err)
	}

	if err := ch.QueueBind(q.Name, RoutingKeyRefundPayment, OrderCommandsExchange, false, nil); err != nil {
		_ = ch.Close()
		return fmt.Errorf("bind queue %s to %s with routing key %s: %w", q.Name, OrderCommandsExchange, RoutingKeyRefundPayment, err)
	}

	msgs, err := ch.Consume(q.Name, "payment-saga-consumer", false, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("start consume messages: %w", err)
	}

	c.logger.Info("started payment saga command consumer", slog.String("queue", q.Name))

	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer func() {
			if ch != nil {
				_ = ch.Close()
			}
		}()

		for {
			select {
			case <-ctx.Done():
				c.logger.Info("stopping payment saga consumer due to context cancellation")
				return
			case msg, ok := <-msgs:
				if !ok {
					c.logger.Warn("payment saga consumer amqp channel closed, attempting to reopen")
					if ch != nil {
						_ = ch.Close()
					}
					for {
						if ctx.Err() != nil {
							return
						}
						if c.conn.IsClosed() {
							c.logger.Error("amqp connection closed, stopping payment saga consumer")
							return
						}
						newCh, err := c.conn.Channel()
						if err == nil {
							newMsgs, err := newCh.Consume(q.Name, "payment-saga-consumer", false, false, false, false, nil)
							if err == nil {
								ch = newCh
								msgs = newMsgs
								c.logger.Info("reopened payment saga consumer amqp channel")
								break
							}
							_ = newCh.Close()
						}
						select {
						case <-ctx.Done():
							return
						case <-time.After(2 * time.Second):
						}
					}
					continue
				}
				c.handleMessage(ctx, msg)
			}
		}
	}()

	return nil
}

func (c *OrderCommandConsumer) Wait() {
	c.wg.Wait()
}

func (c *OrderCommandConsumer) handleMessage(ctx context.Context, msg amqp.Delivery) {
	ctx = tracing.ExtractAMQPHeaders(ctx, msg.Headers)
	ctx, span := otel.Tracer("payment-service").Start(ctx, "amqp.consume "+msg.RoutingKey)
	defer span.End()
	if msg.RoutingKey != RoutingKeyRefundPayment {
		c.logger.Warn("unhandled routing key, rejecting to dlq", slog.String("routing_key", msg.RoutingKey))
		_ = msg.Nack(false, false)
		return
	}

	var cmd RefundCommand
	if err := json.Unmarshal(msg.Body, &cmd); err != nil {
		c.logger.Error("failed to unmarshal refund command, rejecting to dlq", slog.String("error", err.Error()))
		_ = msg.Nack(false, false)
		return
	}

	c.logger.Info("received refund command",
		slog.String("command_id", cmd.CommandID.String()),
		slog.String("saga_id", cmd.SagaID.String()),
		slog.String("order_id", cmd.OrderID.String()),
		slog.String("reason", cmd.Reason),
	)

	input := cmd.ToServiceInput()
	if err := c.paymentService.ProcessRefundCommand(ctx, input); err != nil {
		c.logger.Error("failed to process refund command",
			slog.String("order_id", cmd.OrderID.String()),
			slog.String("error", err.Error()),
		)
		if isPermanentRefundError(err) {
			_ = msg.Nack(false, false)
			return
		}
		_ = msg.Nack(false, true)
		return
	}

	_ = msg.Ack(false)
}

func isPermanentRefundError(err error) bool {
	return errors.Is(err, domain.ErrInvalidInput) ||
		errors.Is(err, domain.ErrUnsupportedProvider)
}
