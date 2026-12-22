package request

import "github.com/nguyenha935/manager-key-pro/internal/outcome"

// RerankResult là mọi thứ đường rerank biết sau khi đã gọi nhà cung cấp.
type RerankResult struct {
	RequestID  string
	AuthID     string
	HTTPStatus int
	Delivered  bool
	// Canceled: khách đóng kết nối trước khi có kết quả, xem ClientGone.
	Canceled      bool
	InputTokens   int64
	SearchUnits   int64
	UsageReported bool
	Refusal       outcome.Code
	Error         string
	ResponseNote  string
}

// FinishRerank chốt một lượt rerank đã mở bằng AdmitDirect.
func (e *Engine) FinishRerank(r RerankResult) {
	f, ok := e.lookup(r.RequestID)
	if !ok {
		return
	}
	if r.AuthID != "" {
		e.noteCredential(f, r.AuthID)
	}
	f.mu.Lock()
	if r.UsageReported {
		if r.InputTokens > 0 {
			f.Usage.Input, f.Usage.Total, f.Usage.HaveInput = r.InputTokens, r.InputTokens, true
			f.Usage.SawSubset = true
		}
		if r.SearchUnits > 0 {
			f.Usage.SearchUnits = r.SearchUnits
		}
	}
	f.Delivered = r.Delivered
	if r.Refusal != "" && f.SchedulerRefusal == "" {
		f.SchedulerRefusal = r.Refusal
	}
	if f.LogMode == "full" {
		f.ResponseBuf = []byte(r.ResponseNote)
	}
	f.mu.Unlock()

	host := outcome.HostSucceeded
	switch {
	case r.Canceled:
		host = outcome.HostCanceled
	case !r.Delivered:
		host = outcome.HostFailed
	}
	e.settle(f, finalInput{By: ByBody, Host: host, HTTPStatus: r.HTTPStatus, HostError: r.Error})
}
