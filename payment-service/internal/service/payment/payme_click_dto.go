package payment

type PaymeRPCRequest struct {
	ID     any            `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

type PaymeRPCResponse struct {
	ID     any            `json:"id"`
	Result any            `json:"result,omitempty"`
	Error  *PaymeRPCError `json:"error,omitempty"`
}

type PaymeRPCError struct {
	Code    int               `json:"code"`
	Message map[string]string `json:"message"`
	Data    string            `json:"data,omitempty"`
}

type ClickFormRequest struct {
	ClickTransID      string `json:"click_trans_id"`
	ServiceID         string `json:"service_id"`
	ClickPaydocID     string `json:"click_paydoc_id"`
	MerchantTransID   string `json:"merchant_trans_id"`
	MerchantPrepareID string `json:"merchant_prepare_id"`
	Amount            string `json:"amount"`
	Action            string `json:"action"`
	Error             string `json:"error"`
	ErrorNote         string `json:"error_note"`
	SignTime          string `json:"sign_time"`
	SignString        string `json:"sign_string"`
}

type ClickResponse struct {
	ClickTransID      *int64 `json:"click_trans_id"`
	MerchantTransID   string `json:"merchant_trans_id"`
	MerchantPrepareID string `json:"merchant_prepare_id,omitempty"`
	MerchantConfirmID string `json:"merchant_confirm_id,omitempty"`
	Error             int    `json:"error"`
	ErrorNote         string `json:"error_note"`
}
