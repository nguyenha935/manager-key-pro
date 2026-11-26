// Package outcome quyết định một request là thành công, thất bại hay stream
// canceled, và khi không thành công thì vì lý do gì.
//
// ĐÚNG BA KẾT QUẢ. Bản đầu có sáu giá trị kết quả, ba trục trạng thái nằm ở ba
// bảng khác nhau, và mười hai chỗ trong mã cùng quyết định thành hay bại, trong
// đó năm chỗ không hỏi bộ giải chung. Hệ quả đo được: 55% số dòng thành công
// vẫn mang kèm một mã lỗi, và bốn cách đếm lỗi cho bốn con số khác nhau trên
// cùng một khoảng thời gian (77, 1.167, 1.248 và 0).
//
// Kết quả là ok, failed hoặc canceled. Canceled là luồng đã có đầu ra rồi đứt
// trước khung usage cuối: nó bị thu như lượt đã phục vụ, nên không được lẫn vào
// thất bại. Bản hai giá trị ghi nó là failed kèm một mã lỗi, và đo ngày
// 2026-09-26 có 18 request bị thu tiền mà log ghi thất bại.
//
// Mã lỗi đi kèm mọi kết quả không phải ok. Mỗi mã có đúng MỘT nơi sinh ra nó,
// và mọi màn hình đọc thẳng cột đã lưu chứ không tự suy diễn thêm.
package outcome

import "strings"

// Outcome là kết quả cuối cùng của một request.
type Outcome string

const (
	OK       Outcome = "ok"
	Failed   Outcome = "failed"
	Canceled Outcome = "canceled"
)

// Code là mã lỗi. Rỗng khi thành công.
type Code string

// Nhóm mã do cổng nhận request sinh ra. Chúng là quyết định của chính hệ này,
// và tại thời điểm đó chưa có lượt gọi nào tới nhà cung cấp.
const (
	CodeKeyDisabled           Code = "key_disabled"
	CodeKeyExpired            Code = "key_expired"
	CodeUserBlocked           Code = "user_blocked"
	CodeModelNotAllowed       Code = "model_not_allowed"
	CodeModelNotServed        Code = "model_not_served"
	CodeIPNotAllowed          Code = "ip_not_allowed"
	CodeRateLimited           Code = "rate_limited"
	CodeQuotaExhausted        Code = "quota_exhausted"
	CodeInsufficientBalance   Code = "insufficient_balance"
	CodeModelUnpriced         Code = "model_unpriced"
	CodeAccountingUnavailable Code = "accounting_unavailable"
)

// Nhóm mã do cổng chọn credential sinh ra.
const (
	CodeProviderNotAllowed Code = "provider_not_allowed"
	CodeBindingUnavailable Code = "binding_unavailable"
	// CodeAllowedUnavailable: danh sách cho phép của key trỏ tới credential có
	// thật, nhưng lúc này máy chủ không đưa ra cái nào. Khác hẳn
	// CodeProviderNotAllowed: key ĐƯỢC phép, chỉ là chưa có gì để dùng.
	CodeAllowedUnavailable Code = "allowed_unavailable"
)

// Nhóm mã của LỚP GÓI, tách khỏi hai mã trên và tách khỏi CodeQuotaExhausted.
//
// Vì sao phải là mã riêng: gói còn nguyên hạn mức mà không credential nào của
// nó dùng được là chuyện KHÁC HẲN hết hạn mức, và khác hẳn nhà cung cấp bị
// chặn ở tầng key. Trả chung một mã là buộc người vận hành đọc log rồi đoán,
// và đoán sai thì đi nạp thêm hạn mức cho một gói không thiếu hạn mức.
const (
	// CodePackageNoCredential: mọi credential gói ghim đều đã mất khỏi danh
	// mục hoặc đã chạm trần của chính gói.
	CodePackageNoCredential Code = "package_no_credential"
	// CodePackageModelNotAllowed: model không nằm trong gate của gói. Khác
	// CodeModelNotAllowed, đó là gate của key.
	CodePackageModelNotAllowed Code = "package_model_not_allowed"
	// CodePackageScopeEmpty: cổng nhận đã chọn gói, nhưng tới cổng chọn
	// credential thì không ứng viên nào của máy chủ thuộc phạm vi gói ấy. Đây
	// là chỗ hở đã biết: sổ credential của plugin có thể lạc hậu so với danh
	// sách ứng viên thật, vì máy chủ đã lọc theo cooldown và theo model trước
	// khi gửi sang.
	CodePackageScopeEmpty Code = "package_scope_empty"
	// CodeSourceCapReached: mọi credential còn lại cho lượt này đều đã chạm
	// trần trên nguồn (sức chứa của chính credential hoặc của cả nhà cung cấp,
	// tính chung cho mọi key).
	CodeSourceCapReached Code = "source_cap_reached"
)

// Nhóm mã do Decide sinh ra khi chốt một request.
const (
	// CodeInterruptedAfterOutput: đã trả đầu ra cho người dùng rồi mới đứt, đi
	// kèm kết quả Canceled. CÓ trừ tiền phần đã trả. Đây là mã thay cho cả một
	// nhóm nhãn mâu thuẫn của bản trước, nơi 42 request mang đồng thời "thành
	// công" và "lượt cuối bị bỏ".
	CodeInterruptedAfterOutput Code = "interrupted_after_output"
	// CodeClientCanceled: người dùng đóng kết nối trước khi nhận được gì.
	CodeClientCanceled      Code = "client_canceled"
	CodeUpstreamRateLimited Code = "upstream_rate_limited"
	CodeUpstreamAuth        Code = "upstream_auth"
	CodeUpstreamTimeout     Code = "upstream_timeout"
	CodeUpstreamOverloaded  Code = "upstream_overloaded"
	CodeUpstreamError       Code = "upstream_error"
	CodeUpstreamRejected    Code = "upstream_rejected"
	// CodeNoOutput: máy chủ báo xong nhưng không khung nào mang nội dung. Đo
	// ngày 2026-09-26: cả 82 lượt là luồng kiro không có một khối nội dung nào,
	// và trình khách gửi lại mỗi lượt ba lần; đó là lỗi, không phải lượt ngắn.
	CodeNoOutput Code = "no_output"
	// CodePluginRestarted: tiến trình dừng giữa chừng. Request được đóng lúc
	// tắt, hoặc ở lần khởi động sau nếu không kịp; cả hai đều không thu.
	CodePluginRestarted Code = "plugin_restarted"
)

// HostOutcome là kết quả máy chủ báo ở lượt kết thúc.
type HostOutcome string

const (
	HostSucceeded HostOutcome = "succeeded"
	HostFailed    HostOutcome = "failed"
	HostRejected  HostOutcome = "rejected"
	HostCanceled  HostOutcome = "canceled"
)

// Verdict là kết luận cuối cùng.
type Verdict struct {
	Outcome Outcome
	Code    Code
	// Detail giữ nguyên văn câu lỗi máy chủ đưa, để soi khi cần. Không dùng để
	// quyết định gì.
	Detail string
}

// Input là mọi thứ biết được tại thời điểm chốt.
type Input struct {
	Host       HostOutcome
	HTTPStatus int
	HostError  string
	// RealOutput: đã thật sự trả chữ cho người dùng hay chưa. Đây là số đo, do
	// lớp đọc token trả về, không phải suy đoán.
	RealOutput bool
	// PluginRefusal là mã CHÍNH PLUGIN NÀY đã từ chối bằng, ở cổng chọn
	// credential. Rỗng nghĩa là plugin không từ chối.
	PluginRefusal Code
}

// Decide là HÀM DUY NHẤT quyết định kết quả của một request.
//
// Thứ tự các nhánh là thứ tự ưu tiên của bằng chứng, và nó có một luật xuyên
// suốt: đã trả chữ cho người dùng thì chuyện gì xảy ra sau đó cũng không xoá
// được việc đã phục vụ. Người dùng nhận được chữ, nhà cung cấp đã tính tiền,
// nên hệ này cũng phải tính.
func Decide(in Input) Verdict {
	detail := strings.TrimSpace(in.HostError)

	if in.RealOutput {
		if in.Host == HostSucceeded || in.Host == "" {
			return Verdict{Outcome: OK}
		}
		// Đã trả đầu ra rồi mới đứt: stream canceled, có trừ tiền phần đã trả.
		return Verdict{Outcome: Canceled, Code: CodeInterruptedAfterOutput, Detail: detail}
	}

	// Chính plugin này đã từ chối thì không có gì để suy đoán: mã đã biết
	// chính xác, và request chưa từng ra tới nhà cung cấp. Suy từ mã trạng
	// thái máy chủ trả về chỉ cho ra upstream_rejected, tức đổ lỗi cho nhà
	// cung cấp về một lần chặn của chính hệ này.
	if in.PluginRefusal != "" {
		return Verdict{Outcome: Failed, Code: in.PluginRefusal, Detail: detail}
	}

	// Chưa trả được chữ nào.
	switch in.Host {
	case HostCanceled:
		return Verdict{Outcome: Failed, Code: CodeClientCanceled, Detail: detail}
	case HostSucceeded:
		// Máy chủ bảo xong mà không có chữ nào. Hiếm, và đáng nói ra.
		return Verdict{Outcome: Failed, Code: CodeNoOutput, Detail: detail}
	}
	return Verdict{Outcome: Failed, Code: codeFromFailure(in.HTTPStatus, detail), Detail: detail}
}

// codeFromFailure quy một lần hỏng về đúng một mã.
//
// Mã trạng thái được hỏi TRƯỚC câu chữ: nó là con số máy chủ ghi lại, còn câu
// chữ là thứ mỗi nhà cung cấp viết một kiểu.
func codeFromFailure(status int, detail string) Code {
	switch {
	case status == 429:
		return CodeUpstreamRateLimited
	case status == 401 || status == 403:
		return CodeUpstreamAuth
	case status == 408 || status == 504:
		return CodeUpstreamTimeout
	case status == 503 || status == 529:
		return CodeUpstreamOverloaded
	case status >= 500:
		return CodeUpstreamError
	case status >= 400:
		return CodeUpstreamRejected
	}

	// Không có mã trạng thái: đọc câu chữ. Các mẫu dưới đây lấy từ câu lỗi thật
	// đã gặp, không phải đoán.
	lowered := strings.ToLower(detail)
	switch {
	case lowered == "":
		return CodeUpstreamError
	case containsAny(lowered, "rate limit", "too many requests", "quota exceeded"):
		return CodeUpstreamRateLimited
	case containsAny(lowered, "unauthorized", "forbidden", "invalid api key", "authentication"):
		return CodeUpstreamAuth
	case containsAny(lowered, "timeout", "timed out", "deadline exceeded"):
		return CodeUpstreamTimeout
	case containsAny(lowered, "overloaded", "capacity", "unavailable", "try again"):
		return CodeUpstreamOverloaded
	case containsAny(lowered, "canceled", "cancelled", "context canceled", "client disconnected"):
		return CodeClientCanceled
	}
	return CodeUpstreamError
}

func containsAny(s string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
