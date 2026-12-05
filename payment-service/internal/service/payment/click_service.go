package payment

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/payment-service/internal/infrastructure/adapter/click"
	"github.com/Lama189/soundwave-platform/payment-service/internal/metrics"
	"github.com/Lama189/soundwave-platform/payment-service/internal/uow"
	"github.com/google/uuid"
)

func (s *Service) HandleClickPrepare(ctx context.Context, req ClickFormRequest) ClickResponse {
	start := time.Now()
	var errOut error
	defer func() {
		metrics.ObservePaymentOperation("click_prepare", start, errOut)
	}()

	if req.Action != "0" {
		return clickReply(req, domain.ClickErrNoAction, "", "")
	}
	if !s.verifyClickSignature(req, false) {
		return clickReply(req, domain.ClickErrSignFailed, "", "")
	}
	if req.ServiceID != s.clickCfg.ServiceID {
		return clickReply(req, domain.ClickErrBadRequest, "", "")
	}

	amountTiyin, err := click.ParseUZSAmountTiyin(req.Amount)
	if err != nil {
		return clickReply(req, domain.ClickErrWrongAmount, "", "")
	}
	orderID, err := uuid.Parse(strings.TrimSpace(req.MerchantTransID))
	if err != nil {
		return clickReply(req, domain.ClickErrNoOrder, "", "")
	}
	paydocID, err := strconv.ParseInt(strings.TrimSpace(req.ClickPaydocID), 10, 64)
	if err != nil {
		return clickReply(req, domain.ClickErrBadRequest, "", "")
	}

	order, err := s.orderClient.GetOrder(ctx, grpcclient.GetOrderRequest{OrderID: orderID})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrOrderNotFound) {
			return clickReply(req, domain.ClickErrNoOrder, "", "")
		}
		s.logger.ErrorContext(ctx, "click prepare failed to fetch order", slog.Any("error", err))
		errOut = err
		return clickReply(req, domain.ClickErrUpdateFailed, "", "")
	}
	if order.Status == "paid" {
		return clickReply(req, domain.ClickErrAlreadyPaid, "", "")
	}
	if order.Status != "pending_payment" || order.Currency != domain.CurrencyUZS {
		return clickReply(req, domain.ClickErrBadRequest, "", "")
	}
	if order.TotalAmount != amountTiyin {
		return clickReply(req, domain.ClickErrWrongAmount, "", "")
	}

	var prepareID string
	clickErr := domain.ClickSuccess

	err = s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		existing, err := u.ProviderTransactions().GetByProviderExternalIDForUpdate(ctx, domain.PaymentProviderClick, req.ClickTransID)
		if err != nil {
			return err
		}
		if existing != nil {
			if existing.State == domain.ClickStatePaid {
				clickErr = domain.ClickErrAlreadyPaid
				return nil
			}
			if existing.State == domain.ClickStateCancelled {
				clickErr = domain.ClickErrCancelled
				return nil
			}
			prepareID = existing.ID.String()
			return nil
		}

		p, err := u.Payments().GetByOrderIDForUpdate(ctx, orderID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if p != nil && p.Status == domain.PaymentStatusSucceeded {
			clickErr = domain.ClickErrAlreadyPaid
			return nil
		}

		if p == nil {
			p, err = domain.NewPayment(order.ID, order.BuyerUserID, order.TotalAmount, order.Currency, domain.PaymentProviderClick, "click:"+req.ClickTransID)
			if err != nil {
				return err
			}
			if err := p.MarkProcessing(req.ClickTransID, ""); err != nil {
				return err
			}
			if err := u.Payments().Create(ctx, p); err != nil {
				return err
			}
		} else if p.Status == domain.PaymentStatusPending {
			if err := p.MarkProcessing(req.ClickTransID, ""); err != nil {
				return err
			}
			if err := u.Payments().Update(ctx, p); err != nil {
				return err
			}
		}

		tx := domain.NewProviderTransaction(p.ID, order.ID, domain.PaymentProviderClick, req.ClickTransID, amountTiyin, domain.ClickStatePrepared, nowMs())
		tx.PaydocID = &paydocID
		if err := u.ProviderTransactions().Add(ctx, tx); err != nil {
			return err
		}
		prepareID = tx.ID.String()
		return nil
	})
	if err != nil {
		errOut = err
		s.logger.ErrorContext(ctx, "click prepare failed", slog.Any("error", err))
		return clickReply(req, domain.ClickErrUpdateFailed, "", "")
	}
	return clickReply(req, clickErr, prepareID, "")
}

func (s *Service) HandleClickComplete(ctx context.Context, req ClickFormRequest) ClickResponse {
	start := time.Now()
	var errOut error
	defer func() {
		metrics.ObservePaymentOperation("click_complete", start, errOut)
	}()

	if req.Action != "1" {
		return clickReply(req, domain.ClickErrNoAction, "", "")
	}
	if !s.verifyClickSignature(req, true) {
		return clickReply(req, domain.ClickErrSignFailed, "", "")
	}
	if req.ServiceID != s.clickCfg.ServiceID {
		return clickReply(req, domain.ClickErrBadRequest, "", "")
	}

	amountTiyin, err := click.ParseUZSAmountTiyin(req.Amount)
	if err != nil {
		return clickReply(req, domain.ClickErrWrongAmount, "", "")
	}
	clickErrCode, err := strconv.Atoi(strings.TrimSpace(req.Error))
	if err != nil {
		return clickReply(req, domain.ClickErrBadRequest, "", "")
	}

	var confirmID string
	var fiscalTxID *uuid.UUID
	var orderIDForFiscal uuid.UUID
	respErr := domain.ClickSuccess

	err = s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		tx, err := u.ProviderTransactions().GetByProviderExternalIDForUpdate(ctx, domain.PaymentProviderClick, req.ClickTransID)
		if err != nil {
			return err
		}
		if tx == nil || tx.ID.String() != strings.TrimSpace(req.MerchantPrepareID) {
			respErr = domain.ClickErrNoTransaction
			return nil
		}
		if tx.AmountTiyin != amountTiyin {
			respErr = domain.ClickErrWrongAmount
			return nil
		}
		if tx.State == domain.ClickStatePaid {
			respErr = domain.ClickErrAlreadyPaid
			return nil
		}
		if tx.State == domain.ClickStateCancelled {
			respErr = domain.ClickErrCancelled
			return nil
		}

		p, err := u.Payments().GetByIDForUpdate(ctx, tx.PaymentID)
		if err != nil {
			return err
		}

		if clickErrCode < 0 {
			tx.State = domain.ClickStateCancelled
			tx.CancelTimeMs = nowMs()
			note := strings.TrimSpace(req.ErrorNote)
			if note == "" {
				note = req.Error
			}
			tx.Note = &note
			tx.UpdatedAt = time.Now().UTC()
			if err := u.ProviderTransactions().Update(ctx, tx); err != nil {
				return err
			}

			if p != nil && !p.IsTerminal() {
				if err := p.MarkFailed(note, tx.ExternalID); err != nil {
					return err
				}
				if err := u.Payments().Update(ctx, p); err != nil {
					return err
				}
				outboxEvent, err := domain.NewEvent(
					domain.AggregateTypePayment,
					p.ID,
					domain.EventTypePaymentFailed,
					domain.PaymentFailedPayload{
						PaymentID:     p.ID,
						OrderID:       p.OrderID,
						FailureReason: note,
					},
				)
				if err != nil {
					return err
				}
				if err := u.Outbox().Record(ctx, outboxEvent); err != nil {
					return err
				}
			}

			respErr = domain.ClickErrCancelled
			return nil
		}

		tx.State = domain.ClickStatePaid
		tx.PerformTimeMs = nowMs()
		tx.UpdatedAt = time.Now().UTC()
		if err := u.ProviderTransactions().Update(ctx, tx); err != nil {
			return err
		}
		confirmID = tx.ID.String()

		if p != nil && p.Status != domain.PaymentStatusSucceeded {
			if err := p.MarkSucceeded(tx.ExternalID); err != nil {
				return err
			}
			if err := u.Payments().Update(ctx, p); err != nil {
				return err
			}
			outboxEvent, err := domain.NewEvent(
				domain.AggregateTypePayment,
				p.ID,
				domain.EventTypePaymentSucceeded,
				domain.PaymentSucceededPayload{
					PaymentID:      p.ID,
					OrderID:        p.OrderID,
					PayerUserID:    p.PayerUserID,
					Amount:         p.Amount,
					Currency:       p.Currency,
					Provider:       p.Provider,
					ExternalID:     p.ExternalID,
					IdempotencyKey: p.IdempotencyKey,
				},
			)
			if err != nil {
				return err
			}
			if err := u.Outbox().Record(ctx, outboxEvent); err != nil {
				return err
			}
			fiscalTxID = &tx.ID
			orderIDForFiscal = p.OrderID
		}
		return nil
	})
	if err != nil {
		errOut = err
		s.logger.ErrorContext(ctx, "click complete failed", slog.Any("error", err))
		return clickReply(req, domain.ClickErrUpdateFailed, "", "")
	}

	if fiscalTxID != nil && s.clickFiscal != nil {
		var items []click.FiscalItem
		if order, err := s.orderClient.GetOrder(ctx, grpcclient.GetOrderRequest{OrderID: orderIDForFiscal}); err == nil && order != nil {
			for _, it := range order.Items {
				items = append(items, click.FiscalItem{
					Name:       it.ItemType,
					PriceTiyin: it.Price,
					Quantity:   1,
				})
			}
		}
		s.clickFiscal.SendReceiptAsync(*fiscalTxID, items)
	}

	return clickReply(req, respErr, "", confirmID)
}

func (s *Service) verifyClickSignature(req ClickFormRequest, withPrepareID bool) bool {
	if s.clickCfg.SecretKey == "" {
		return false
	}
	return click.VerifySignature(
		s.clickCfg.SecretKey,
		req.ClickTransID,
		req.ServiceID,
		req.MerchantTransID,
		req.MerchantPrepareID,
		req.Amount,
		req.Action,
		req.SignTime,
		req.SignString,
		withPrepareID,
	)
}

func clickReply(req ClickFormRequest, code int, prepareID, confirmID string) ClickResponse {
	var transID *int64
	if id, err := strconv.ParseInt(strings.TrimSpace(req.ClickTransID), 10, 64); err == nil {
		transID = &id
	}
	return ClickResponse{
		ClickTransID:      transID,
		MerchantTransID:   req.MerchantTransID,
		MerchantPrepareID: prepareID,
		MerchantConfirmID: confirmID,
		Error:             code,
		ErrorNote:         clickErrorNote(code),
	}
}

func clickErrorNote(code int) string {
	notes := map[int]string{
		domain.ClickSuccess:          "Success",
		domain.ClickErrSignFailed:    "SIGN CHECK FAILED!",
		domain.ClickErrWrongAmount:   "Incorrect parameter amount",
		domain.ClickErrNoAction:      "Action not found",
		domain.ClickErrAlreadyPaid:   "Already paid",
		domain.ClickErrNoOrder:       "Order does not exist",
		domain.ClickErrNoTransaction: "Transaction does not exist",
		domain.ClickErrUpdateFailed:  "Failed to update order",
		domain.ClickErrBadRequest:    "Error in request from click",
		domain.ClickErrCancelled:     "Transaction cancelled",
	}
	if n, ok := notes[code]; ok {
		return n
	}
	return "Unknown error"
}
