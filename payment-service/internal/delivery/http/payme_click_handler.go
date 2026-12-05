package http

import (
	"encoding/json"
	"net/http"

	"github.com/Lama189/soundwave-platform/payment-service/internal/domain"
	"github.com/Lama189/soundwave-platform/payment-service/internal/service/payment"
)

type PaymeClickHandler struct {
	service            PaymeClickService
	maxWebhookBodySize int64
}

func NewPaymeClickHandler(service PaymeClickService, maxWebhookBodySize int64) *PaymeClickHandler {
	if maxWebhookBodySize <= 0 {
		maxWebhookBodySize = 1024 * 1024
	}
	return &PaymeClickHandler{
		service:            service,
		maxWebhookBodySize: maxWebhookBodySize,
	}
}

func (h *PaymeClickHandler) PaymeRPC(w http.ResponseWriter, r *http.Request) {
	if !h.service.VerifyPaymeAuth(r.Context(), r.Header.Get("Authorization")) {
		SendJSON(w, http.StatusOK, payment.PaymeRPCResponse{
			Error: &payment.PaymeRPCError{
				Code: domain.PaymeErrNoAccess,
				Message: map[string]string{
					"ru": "Недостаточно привилегий",
					"uz": "Ruxsat yo'q",
					"en": "Insufficient privileges",
				},
			},
		})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, h.maxWebhookBodySize)
	defer r.Body.Close()

	var req payment.PaymeRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		SendJSON(w, http.StatusOK, payment.PaymeRPCResponse{
			Error: &payment.PaymeRPCError{
				Code: domain.PaymeErrParseError,
				Message: map[string]string{
					"ru": "Неверный JSON",
					"uz": "JSON noto'g'ri",
					"en": "Invalid JSON",
				},
			},
		})
		return
	}

	resp := h.service.HandlePaymeRPC(r.Context(), req)
	SendJSON(w, http.StatusOK, resp)
}

func (h *PaymeClickHandler) ClickPrepare(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, h.maxWebhookBodySize)
	defer r.Body.Close()

	if err := r.ParseForm(); err != nil {
		SendJSON(w, http.StatusOK, payment.ClickResponse{
			Error:     domain.ClickErrBadRequest,
			ErrorNote: "Error in request from click",
		})
		return
	}
	req := parseClickForm(r)
	SendJSON(w, http.StatusOK, h.service.HandleClickPrepare(r.Context(), req))
}

func (h *PaymeClickHandler) ClickComplete(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, h.maxWebhookBodySize)
	defer r.Body.Close()

	if err := r.ParseForm(); err != nil {
		SendJSON(w, http.StatusOK, payment.ClickResponse{
			Error:     domain.ClickErrBadRequest,
			ErrorNote: "Error in request from click",
		})
		return
	}
	req := parseClickForm(r)
	SendJSON(w, http.StatusOK, h.service.HandleClickComplete(r.Context(), req))
}

func parseClickForm(r *http.Request) payment.ClickFormRequest {
	return payment.ClickFormRequest{
		ClickTransID:      r.PostFormValue("click_trans_id"),
		ServiceID:         r.PostFormValue("service_id"),
		ClickPaydocID:     r.PostFormValue("click_paydoc_id"),
		MerchantTransID:   r.PostFormValue("merchant_trans_id"),
		MerchantPrepareID: r.PostFormValue("merchant_prepare_id"),
		Amount:            r.PostFormValue("amount"),
		Action:            r.PostFormValue("action"),
		Error:             r.PostFormValue("error"),
		ErrorNote:         r.PostFormValue("error_note"),
		SignTime:          r.PostFormValue("sign_time"),
		SignString:        r.PostFormValue("sign_string"),
	}
}
