package payment

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/grpcclient"
	"github.com/Lama189/soundwave-platform/payment-service/internal/metrics"
	"github.com/Lama189/soundwave-platform/payment-service/internal/uow"
	"github.com/google/uuid"
)

func (s *Service) VerifyPaymeAuth(ctx context.Context, authHeader string) bool {
	if !strings.HasPrefix(authHeader, "Basic ") {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(authHeader[6:]))
	if err != nil {
		return false
	}
	parts := strings.SplitN(string(decoded), ":", 2)
	if len(parts) != 2 {
		return false
	}
	providedKey := parts[1]

	expectedKey := s.paymeCfg.Key
	_ = s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		k, err := u.ProviderTransactions().GetPaymeKey(ctx)
		if err != nil || k == nil {
			return err
		}
		if hmac.Equal([]byte(k.EnvFingerprint), []byte(sha256Hex(s.paymeCfg.Key))) {
			expectedKey = k.KeyValue
		}
		return nil
	})

	if expectedKey == "" {
		return false
	}
	return hmac.Equal([]byte(providedKey), []byte(expectedKey))
}

func (s *Service) HandlePaymeRPC(ctx context.Context, req PaymeRPCRequest) PaymeRPCResponse {
	start := time.Now()
	var res any
	var err error

	switch req.Method {
	case "CheckPerformTransaction":
		res, err = s.paymeCheckPerform(ctx, req.Params)
	case "CreateTransaction":
		res, err = s.paymeCreate(ctx, req.Params)
	case "PerformTransaction":
		res, err = s.paymePerform(ctx, req.Params)
	case "CancelTransaction":
		res, err = s.paymeCancel(ctx, req.Params)
	case "CheckTransaction":
		res, err = s.paymeCheck(ctx, req.Params)
	case "GetStatement":
		res, err = s.paymeGetStatement(ctx, req.Params)
	case "SetFiscalData":
		res, err = s.paymeSetFiscalData(ctx, req.Params)
	case "ChangePassword":
		res, err = s.paymeChangePassword(ctx, req.Params)
	default:
		err = &domain.PaymeError{Code: domain.PaymeErrNoSuchMethod}
	}

	metrics.ObservePaymentOperation("payme_"+req.Method, start, err)

	if err != nil {
		var pErr *domain.PaymeError
		if !errors.As(err, &pErr) {
			s.logger.ErrorContext(ctx, "unexpected payme error", slog.String("method", req.Method), slog.Any("error", err))
			pErr = &domain.PaymeError{Code: domain.PaymeErrSystemError}
		}
		return PaymeRPCResponse{
			ID: req.ID,
			Error: &PaymeRPCError{
				Code:    pErr.Code,
				Message: paymeErrorMessage(pErr.Code),
				Data:    pErr.Data,
			},
		}
	}

	return PaymeRPCResponse{
		ID:     req.ID,
		Result: res,
	}
}

func (s *Service) paymeCheckPerform(ctx context.Context, params map[string]any) (map[string]any, error) {
	amount, err := parsePaymeAmount(params)
	if err != nil {
		return nil, err
	}
	orderID, err := s.parsePaymeOrderID(params)
	if err != nil {
		return nil, err
	}

	order, err := s.fetchAndValidateOrderForPayme(ctx, orderID, amount)
	if err != nil {
		return nil, err
	}

	err = s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		p, err := u.Payments().GetByOrderID(ctx, orderID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if p != nil && p.Status == domain.PaymentStatusSucceeded {
			return &domain.PaymeError{Code: domain.PaymeErrOrderPaid, Data: s.paymeAccountField()}
		}

		busy, err := u.ProviderTransactions().HasActiveTransaction(ctx, orderID, domain.PaymentProviderPayme, nowMs()-domain.PaymeTimeoutMs)
		if err != nil {
			return err
		}
		if busy {
			return &domain.PaymeError{Code: domain.PaymeErrOrderBusy, Data: s.paymeAccountField()}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"allow":  true,
		"detail": s.buildPaymeDetail(order),
	}, nil
}

func (s *Service) paymeCreate(ctx context.Context, params map[string]any) (map[string]any, error) {
	paymeID, _ := params["id"].(string)
	if paymeID == "" {
		return nil, &domain.PaymeError{Code: domain.PaymeErrBadRequest}
	}
	amount, err := parsePaymeAmount(params)
	if err != nil {
		return nil, err
	}
	orderID, err := s.parsePaymeOrderID(params)
	if err != nil {
		return nil, err
	}

	order, err := s.fetchAndValidateOrderForPayme(ctx, orderID, amount)
	if err != nil {
		return nil, err
	}

	var result map[string]any
	var expiredTx bool

	err = s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		existing, err := u.ProviderTransactions().GetByProviderExternalIDForUpdate(ctx, domain.PaymentProviderPayme, paymeID)
		if err != nil {
			return err
		}
		if existing != nil {
			if existing.IsPaymeExpired(nowMs()) {
				existing.MarkPaymeCancelled(4, nowMs())
				if err := u.ProviderTransactions().Update(ctx, existing); err != nil {
					return err
				}
				expiredTx = true
				return nil
			}
			if existing.State != domain.PaymeStateCreated {
				return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
			}
			result = map[string]any{
				"create_time": existing.CreateTimeMs,
				"transaction": existing.ID.String(),
				"state":       existing.State,
			}
			return nil
		}

		p, err := u.Payments().GetByOrderIDForUpdate(ctx, orderID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		if p != nil && p.Status == domain.PaymentStatusSucceeded {
			return &domain.PaymeError{Code: domain.PaymeErrOrderPaid, Data: s.paymeAccountField()}
		}

		busy, err := u.ProviderTransactions().HasActiveTransaction(ctx, orderID, domain.PaymentProviderPayme, nowMs()-domain.PaymeTimeoutMs)
		if err != nil {
			return err
		}
		if busy {
			return &domain.PaymeError{Code: domain.PaymeErrOrderBusy, Data: s.paymeAccountField()}
		}

		if p == nil {
			p, err = domain.NewPayment(order.ID, order.BuyerUserID, order.TotalAmount, order.Currency, domain.PaymentProviderPayme, "payme:"+paymeID)
			if err != nil {
				return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
			}
			if err := p.MarkProcessing(paymeID, ""); err != nil {
				return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
			}
			if err := u.Payments().Create(ctx, p); err != nil {
				return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
			}
		} else if p.Status == domain.PaymentStatusPending {
			if err := p.MarkProcessing(paymeID, ""); err != nil {
				return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
			}
			if err := u.Payments().Update(ctx, p); err != nil {
				return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
			}
		}

		tx := domain.NewProviderTransaction(p.ID, order.ID, domain.PaymentProviderPayme, paymeID, amount, domain.PaymeStateCreated, nowMs())
		if acc, ok := params["account"].(map[string]any); ok {
			tx.RawAccount = acc
		}
		if err := u.ProviderTransactions().Add(ctx, tx); err != nil {
			return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
		}
		result = map[string]any{
			"create_time": tx.CreateTimeMs,
			"transaction": tx.ID.String(),
			"state":       tx.State,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if expiredTx {
		return nil, &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
	}
	return result, nil
}

func (s *Service) paymePerform(ctx context.Context, params map[string]any) (map[string]any, error) {
	paymeID, _ := params["id"].(string)
	if paymeID == "" {
		return nil, &domain.PaymeError{Code: domain.PaymeErrBadRequest}
	}

	var result map[string]any
	var expired bool

	err := s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		tx, err := u.ProviderTransactions().GetByProviderExternalIDForUpdate(ctx, domain.PaymentProviderPayme, paymeID)
		if err != nil {
			return err
		}
		if tx == nil {
			return &domain.PaymeError{Code: domain.PaymeErrNotFound}
		}
		if tx.IsPaymeExpired(nowMs()) {
			tx.MarkPaymeCancelled(4, nowMs())
			if err := u.ProviderTransactions().Update(ctx, tx); err != nil {
				return err
			}
			expired = true
			return nil
		}
		if tx.State == domain.PaymeStatePerformed {
			result = map[string]any{
				"transaction":  tx.ID.String(),
				"perform_time": tx.PerformTimeMs,
				"state":        tx.State,
			}
			return nil
		}
		if tx.State != domain.PaymeStateCreated {
			return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
		}

		p, err := u.Payments().GetByIDForUpdate(ctx, tx.PaymentID)
		if err != nil {
			return err
		}
		if p == nil || p.Status == domain.PaymentStatusCancelled || p.Status == domain.PaymentStatusFailed {
			return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
		}

		tx.MarkPaymePerformed(nowMs())
		if err := u.ProviderTransactions().Update(ctx, tx); err != nil {
			return err
		}

		if p.Status != domain.PaymentStatusSucceeded {
			if err := p.MarkSucceeded(tx.ExternalID); err != nil {
				return &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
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
		}

		result = map[string]any{
			"transaction":  tx.ID.String(),
			"perform_time": tx.PerformTimeMs,
			"state":        tx.State,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if expired {
		return nil, &domain.PaymeError{Code: domain.PaymeErrCannotPerform}
	}
	return result, nil
}

func (s *Service) paymeCancel(ctx context.Context, params map[string]any) (map[string]any, error) {
	paymeID, _ := params["id"].(string)
	reasonFloat, ok := params["reason"].(float64)
	if paymeID == "" || !ok {
		return nil, &domain.PaymeError{Code: domain.PaymeErrBadRequest}
	}
	reason := int(reasonFloat)

	var result map[string]any
	err := s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		tx, err := u.ProviderTransactions().GetByProviderExternalIDForUpdate(ctx, domain.PaymentProviderPayme, paymeID)
		if err != nil {
			return err
		}
		if tx == nil {
			return &domain.PaymeError{Code: domain.PaymeErrNotFound}
		}
		if tx.State == domain.PaymeStateCancelled || tx.State == domain.PaymeStateCancelPaid {
			result = map[string]any{
				"transaction": tx.ID.String(),
				"cancel_time": tx.CancelTimeMs,
				"state":       tx.State,
			}
			return nil
		}

		wasPerformed := tx.State == domain.PaymeStatePerformed
		p, err := u.Payments().GetByIDForUpdate(ctx, tx.PaymentID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}

		if wasPerformed && p != nil && p.Status == domain.PaymentStatusSucceeded {
			if err := p.MarkRefunded(); err != nil {
				return &domain.PaymeError{Code: domain.PaymeErrCannotCancel}
			}
			if err := u.Payments().Update(ctx, p); err != nil {
				return err
			}
			outboxEvent, err := domain.NewEvent(
				domain.AggregateTypePayment,
				p.ID,
				domain.EventTypePaymentRefunded,
				domain.PaymentRefundedPayload{
					PaymentID:  p.ID,
					OrderID:    p.OrderID,
					ExternalID: p.ExternalID,
				},
			)
			if err != nil {
				return err
			}
			if err := u.Outbox().Record(ctx, outboxEvent); err != nil {
				return err
			}
		} else if !wasPerformed && p != nil && (p.Status == domain.PaymentStatusPending || p.Status == domain.PaymentStatusProcessing) {
			if err := p.MarkCancelled(); err != nil {
				return &domain.PaymeError{Code: domain.PaymeErrCannotCancel}
			}
			if err := u.Payments().Update(ctx, p); err != nil {
				return err
			}
		}

		tx.MarkPaymeCancelled(reason, nowMs())
		if err := u.ProviderTransactions().Update(ctx, tx); err != nil {
			return err
		}
		result = map[string]any{
			"transaction": tx.ID.String(),
			"cancel_time": tx.CancelTimeMs,
			"state":       tx.State,
		}
		return nil
	})
	return result, err
}

func (s *Service) paymeCheck(ctx context.Context, params map[string]any) (map[string]any, error) {
	paymeID, _ := params["id"].(string)
	if paymeID == "" {
		return nil, &domain.PaymeError{Code: domain.PaymeErrBadRequest}
	}
	var result map[string]any
	err := s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		tx, err := u.ProviderTransactions().GetByProviderExternalID(ctx, domain.PaymentProviderPayme, paymeID)
		if err != nil {
			return err
		}
		if tx == nil {
			return &domain.PaymeError{Code: domain.PaymeErrNotFound}
		}
		var reason any
		if tx.CancelReason != nil {
			reason = *tx.CancelReason
		}
		result = map[string]any{
			"create_time":  tx.CreateTimeMs,
			"perform_time": tx.PerformTimeMs,
			"cancel_time":  tx.CancelTimeMs,
			"transaction":  tx.ID.String(),
			"state":        tx.State,
			"reason":       reason,
		}
		return nil
	})
	return result, err
}

func (s *Service) paymeGetStatement(ctx context.Context, params map[string]any) (map[string]any, error) {
	fromF, ok1 := params["from"].(float64)
	toF, ok2 := params["to"].(float64)
	if !ok1 || !ok2 {
		return nil, &domain.PaymeError{Code: domain.PaymeErrBadRequest}
	}
	var txs []map[string]any
	err := s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		list, err := u.ProviderTransactions().ListPaymeByPeriod(ctx, int64(fromF), int64(toF))
		if err != nil {
			return err
		}
		txs = make([]map[string]any, 0, len(list))
		for _, tx := range list {
			var reason any
			if tx.CancelReason != nil {
				reason = *tx.CancelReason
			}
			txs = append(txs, map[string]any{
				"id":           tx.ExternalID,
				"time":         tx.CreateTimeMs,
				"amount":       tx.AmountTiyin,
				"account":      tx.RawAccount,
				"create_time":  tx.CreateTimeMs,
				"perform_time": tx.PerformTimeMs,
				"cancel_time":  tx.CancelTimeMs,
				"transaction":  tx.ID.String(),
				"state":        tx.State,
				"reason":       reason,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"transactions": txs}, nil
}

func (s *Service) paymeSetFiscalData(ctx context.Context, params map[string]any) (map[string]any, error) {
	paymeID, _ := params["id"].(string)
	if paymeID == "" {
		return nil, &domain.PaymeError{Code: domain.PaymeErrBadRequest}
	}
	err := s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		tx, err := u.ProviderTransactions().GetByProviderExternalID(ctx, domain.PaymentProviderPayme, paymeID)
		if err != nil {
			return err
		}
		if tx == nil {
			return &domain.PaymeError{Code: domain.PaymeErrReceiptNotFound}
		}
		return u.ProviderTransactions().UpdateFiscalData(ctx, tx.ID, params)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"success": true}, nil
}

func (s *Service) paymeChangePassword(ctx context.Context, params map[string]any) (map[string]any, error) {
	newPass, _ := params["password"].(string)
	if strings.TrimSpace(newPass) == "" {
		return nil, &domain.PaymeError{Code: domain.PaymeErrBadRequest}
	}
	err := s.uow.Do(ctx, func(u uow.UnitOfWork) error {
		return u.ProviderTransactions().UpsertPaymeKey(ctx, &domain.PaymeKey{
			ID:             1,
			KeyValue:       newPass,
			EnvFingerprint: sha256Hex(s.paymeCfg.Key),
			UpdatedAt:      time.Now().UTC(),
		})
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"success": true}, nil
}

func (s *Service) fetchAndValidateOrderForPayme(ctx context.Context, orderID uuid.UUID, amountTiyin int64) (*grpcclient.OrderResponse, error) {
	order, err := s.orderClient.GetOrder(ctx, grpcclient.GetOrderRequest{OrderID: orderID})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrOrderNotFound) {
			return nil, &domain.PaymeError{Code: domain.PaymeErrOrderNotFound, Data: s.paymeAccountField()}
		}
		return nil, err
	}
	if order.Status == "paid" {
		return nil, &domain.PaymeError{Code: domain.PaymeErrOrderPaid, Data: s.paymeAccountField()}
	}
	if order.Status == "cancelled" {
		return nil, &domain.PaymeError{Code: domain.PaymeErrOrderClosed, Data: s.paymeAccountField()}
	}
	if order.Status != "pending_payment" {
		return nil, &domain.PaymeError{Code: domain.PaymeErrCannotPerform, Data: s.paymeAccountField()}
	}
	if order.Currency != domain.CurrencyUZS {
		return nil, &domain.PaymeError{Code: domain.PaymeErrCannotPerform, Data: s.paymeAccountField()}
	}
	if order.TotalAmount != amountTiyin {
		return nil, &domain.PaymeError{Code: domain.PaymeErrWrongAmount}
	}
	return order, nil
}

func (s *Service) buildPaymeDetail(order *grpcclient.OrderResponse) map[string]any {
	if s.fiscalCfg.DefaultIKPU == "" {
		return nil
	}
	items := make([]map[string]any, 0, len(order.Items))
	for _, it := range order.Items {
		title := it.ItemType
		if title == "" {
			title = "Товар"
		}
		items = append(items, map[string]any{
			"title":        title,
			"price":        it.Price,
			"count":        1,
			"code":         s.fiscalCfg.DefaultIKPU,
			"package_code": s.fiscalCfg.PackageCode,
			"vat_percent":  s.fiscalCfg.VATPercent,
		})
	}
	if len(items) == 0 {
		items = append(items, map[string]any{
			"title":        "Оплата заказа Soundwave",
			"price":        order.TotalAmount,
			"count":        1,
			"code":         s.fiscalCfg.DefaultIKPU,
			"package_code": s.fiscalCfg.PackageCode,
			"vat_percent":  s.fiscalCfg.VATPercent,
		})
	}
	return map[string]any{"receipt_type": 0, "items": items}
}

func (s *Service) paymeAccountField() string {
	if s.paymeCfg.AccountField != "" {
		return s.paymeCfg.AccountField
	}
	return "order_id"
}

func (s *Service) parsePaymeOrderID(params map[string]any) (uuid.UUID, error) {
	acc, ok := params["account"].(map[string]any)
	if !ok {
		return uuid.Nil, &domain.PaymeError{Code: domain.PaymeErrOrderNotFound, Data: s.paymeAccountField()}
	}
	raw, _ := acc[s.paymeAccountField()].(string)
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return uuid.Nil, &domain.PaymeError{Code: domain.PaymeErrOrderNotFound, Data: s.paymeAccountField()}
	}
	return id, nil
}

func parsePaymeAmount(params map[string]any) (int64, error) {
	f, ok := params["amount"].(float64)
	if !ok || f <= 0 || f != float64(int64(f)) {
		return 0, &domain.PaymeError{Code: domain.PaymeErrWrongAmount}
	}
	return int64(f), nil
}

func paymeErrorMessage(code int) map[string]string {
	msgs := map[int][3]string{
		domain.PaymeErrWrongMethodType: {"Метод запроса должен быть POST", "So'rov usuli POST bo'lishi kerak", "Request method must be POST"},
		domain.PaymeErrParseError:      {"Неверный JSON", "JSON noto'g'ri", "Invalid JSON"},
		domain.PaymeErrBadRequest:      {"Неверный запрос", "So'rov noto'g'ri", "Invalid request"},
		domain.PaymeErrNoSuchMethod:    {"Метод не найден", "Usul topilmadi", "Method not found"},
		domain.PaymeErrNoAccess:        {"Недостаточно привилегий", "Ruxsat yo'q", "Insufficient privileges"},
		domain.PaymeErrSystemError:     {"Системная ошибка", "Tizim xatosi", "System error"},
		domain.PaymeErrWrongAmount:     {"Неверная сумма", "Summa noto'g'ri", "Invalid amount"},
		domain.PaymeErrNotFound:        {"Транзакция не найдена", "Tranzaksiya topilmadi", "Transaction not found"},
		domain.PaymeErrCannotCancel:    {"Заказ выполнен, отменить нельзя", "Buyurtma bajarilgan, bekor qilib bo'lmaydi", "The order is complete and cannot be cancelled"},
		domain.PaymeErrCannotPerform:   {"Невозможно выполнить операцию", "Amalni bajarib bo'lmaydi", "Unable to perform the operation"},
		domain.PaymeErrOrderNotFound:   {"Заказ не найден", "Buyurtma topilmadi", "Order not found"},
		domain.PaymeErrOrderPaid:       {"Заказ уже оплачен", "Buyurtma allaqachon to'langan", "The order is already paid"},
		domain.PaymeErrOrderClosed:     {"Время оплаты заказа вышло", "Buyurtmani to'lash vaqti tugagan", "The time to pay for this order has run out"},
		domain.PaymeErrOrderBusy:       {"Заказ уже оплачивается", "Buyurtma to'lanmoqda", "The order is already being paid"},
		domain.PaymeErrReceiptNotFound: {"Чек не найден", "Chek topilmadi", "Receipt not found"},
	}
	m, ok := msgs[code]
	if !ok {
		m = msgs[domain.PaymeErrSystemError]
	}
	return map[string]string{"ru": m[0], "uz": m[1], "en": m[2]}
}

func nowMs() int64 {
	return time.Now().UnixMilli()
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
