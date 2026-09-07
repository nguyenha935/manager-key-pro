package logging

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Mã lỗi ổn định cho một request. Đây là thứ UI hiển thị và admin lọc theo, nên
// nó phải là MÃ, không phải câu chữ của upstream.
//
// Vì sao cần: trước đây plugin ghi thẳng thân lỗi của upstream vào
// request_logs.error_message rồi UI in nguyên xi — ra những dòng như
// `{"error":{"code":"model_cooldown","message":"All credentials for model
// claude-opus-5 are cooling down","reset_seconds":2}}`. Cột error_code thì gần
// như luôn NULL (495/501 hàng), nên badge chỉ biết nói "Thất bại · upstream" cho
// mọi loại lỗi khác nhau hoàn toàn: hết credit nhà cung cấp, model đang nguội,
// không còn auth, model bị tắt, client tự ngắt. Bốn thứ đó cần bốn cách xử lý
// khác nhau.
const (
	CodeNone = ""

	// Phía plugin quyết định.
	CodeQuotaExhausted = "quota_exhausted" // hạn mức key cạn
	CodeWalletEmpty    = "wallet_empty"    // ví user không đủ
	// CodeModelUnpriced: KHÔNG có giá cho model, nên cổng nhận không dám cho đi.
	//
	// Đây KHÔNG phải lỗi hạn mức, và trước bản này nó bị đọc thành quota_exhausted.
	// Lý do: ClassifyError với outcome 'rejected' mặc định trả quota_exhausted khi
	// không nhánh nào nhận ra câu lỗi, và không nhánh nào biết mã này tồn tại. Đo
	// trên hệ thật 2026-09-06: 26/26 hàng gpt-6-astra bị chặn vì chưa có giá đều
	// mang quota_exhausted trong DB, trong khi response gốc trả model_unpriced.
	//
	// Hai mã này dẫn tới hai hành động khác nhau hoàn toàn: quota_exhausted thì
	// admin nạp gói, model_unpriced thì admin phải thêm giá hoặc chờ sync. Trộn
	// chúng lại là dẫn admin đi sai đường.
	CodeModelUnpriced   = "model_unpriced" // model chưa có giá ở mọi nguồn
	CodeKeyDisabled     = "key_disabled"
	CodeKeyExpired      = "key_expired"
	CodeModelNotAllowed = "model_not_allowed"
	// MODEL KHÔNG NẰM TRONG DANH SÁCH HOST ĐANG PHỤC VỤ.
	//
	// Khác model_not_allowed: mã đó nói "key này không được dùng model đó" (quyết
	// định của admin), còn mã này nói "hệ không phục vụ model đó" (trạng thái của
	// host). Hai chuyện dẫn tới hai việc khác nhau — sửa danh sách của key, hay bật
	// model/thêm credential ở host.
	//
	// Đo trên hệ thật 2026-09-07: host phục vụ 27 model, còn bảng chọn của trang key
	// hiện 32 — 5 model chỉ có trong config mà host không route tới. Admin tick vào
	// một trong 5 cái đó thì key mang một model không tồn tại ở /v1/models.
	//
	// Cổng này FAIL-OPEN: không đọc được /v1/models thì cho qua. Nếu model thật sự
	// không khả dụng thì chính host từ chối — mkp chặn trước chỉ để đỡ một vòng đi ra
	// ngoài, chứ nó không phải nơi duy nhất biết.
	CodeModelNotServed     = "model_not_served"
	CodeProviderNotAllowed = "provider_not_allowed"
	CodeIPNotAllowed       = "ip_not_allowed"
	CodeRateLimited        = "rate_limited"

	// Phía CPA / nhà cung cấp.
	CodeModelCooldown   = "model_cooldown"   // mọi credential của model đang nguội
	CodeAuthUnavailable = "auth_unavailable" // không còn credential nào dùng được
	CodeUpstreamCredit  = "upstream_credit"  // api-key nhà cung cấp hết credit
	// Upstream TỪ CHỐI model này ("model is disabled: X" — kiro; "No available
	// channel for model X" — apiforcode). KHÔNG kết luận nguyên nhân sâu hơn:
	// cùng một câu có thể là ngừng phục vụ hoặc quá tải tạm thời — câu gốc của
	// upstream nằm trong error_message để admin tự đọc.
	CodeModelDisabled = "upstream_model_rejected"
	// Host thật sự chặn model trước khi gọi ra ngoài (khác upstream từ chối).
	CodeHostModelDisabled = "host_model_disabled"
	CodeUpstreamFailing   = "upstream_failing" // upstream đang lỗi, bảo retry
	CodeUpstreamTimeout   = "upstream_timeout"
	CodeUpstreamRefused   = "upstream_refused"
	// Upstream nhận request nhưng báo đang quá tải / endpoint không sẵn sàng
	// (đo được: 503 "Endpoint is unavailable", "overloaded_error", "server is
	// busy"). Khác upstream_failing: đây là trạng thái tạm thời do tải.
	CodeUpstreamOverloaded = "upstream_overloaded"
	// Gateway trước upstream trả lỗi (502 Bad Gateway — thường là trang HTML của
	// Cloudflare/nginx). Khác upstream_failing: chính upstream còn chưa nhận được
	// request, nên retry sang credential khác thường có tác dụng.
	CodeUpstreamGatewayError = "upstream_gateway_error"
	// Kết nối ĐỨT GIỮA lúc nhận phản hồi ("read: connection reset by peer",
	// "unexpected EOF"). Token có thể ĐÃ sinh — nên đây không phải "upstream
	// lỗi" mà là đường truyền gãy nửa đường.
	CodeConnectionBroken = "connection_broken"

	// Phía client.
	CodeClientCanceled = "client_canceled" // client ngắt khi CHƯA nhận được gì
	// Client đóng kết nối SAU KHI upstream đã trả kết quả (token đã sinh, tiền
	// đã thu). Đây là hành vi bình thường của client stream — không phải lỗi, và
	// nhãn phải nói rõ là đã phục vụ, nếu không admin đọc "Client ngắt" trên một
	// hàng 197k token thì tưởng mất trắng.
	CodeClientCanceledAfterServe = "client_canceled_after_serve"

	// Request từng có lượt lỗi nhưng MỘT lượt retry đã phục vụ thật (usage OK
	// mang token, tiền đã thu). Đặt ở đây vì nó là kết quả CUỐI theo bằng chứng
	// tiền/token, không phải theo câu lỗi của lượt đầu.
	CodeRetrySucceeded = "retry_succeeded"

	// ĐÃ PHỤC VỤ, MÀ LƯỢT CUỐI KHÔNG BAO GIỜ ĐƯỢC ĐÓNG BÌNH THƯỜNG.
	//
	// 'abandoned' là nhãn ExpireStaleInFlight đóng cho một lượt gọi đã đăng ký rồi
	// không bao giờ publish usage — CPA có những đường upstream gọi executor trực
	// tiếp (retry trong executor, đường credits của Antigravity) và chúng không
	// publish gì, nên chỉ còn hạn giờ đóng hộ.
	//
	// Vì sao cần một mã riêng: nhãn của REQUEST phải giữ 'succeeded' (token đã sinh,
	// tiền đã thu — đó là bậc 2 của chuẩn), nhưng nếu không có mã thì hàng rơi xuống
	// "thành công thẳng: không mã, không câu lỗi, không status". Đo trên hệ thật
	// 2026-09-06, request 930bcf82: hàng ghi succeeded sạch với 471.336 token và
	// 2.521.560 micro đã thu, trong khi lượt gọi DUY NHẤT của nó mang 'abandoned',
	// 0 token, 0 status. Admin mở modal thấy một lượt bị bỏ giữa chừng mà hàng trên
	// vẫn xanh trơn, không có gì giải thích.
	//
	// Khác CodeUpstreamNoReply: mã đó dành cho request KHÔNG có token nào. Đây là
	// request ĐÃ phục vụ — nên nó là ghi chú về chuỗi lượt gọi, không phải kết luận
	// thất bại.
	CodeLastAttemptAbandoned = "last_attempt_abandoned"

	// Không phân loại được: vẫn tốt hơn là để rỗng, vì nó nói "đã thử phân loại".
	CodeUpstreamOther = "upstream_other"
	// Upstream KHÔNG trả phản hồi nào: lượt gọi chưa bao giờ được claim bởi
	// usage.handle nên không có status, không có thân lỗi.
	CodeUpstreamNoReply = "upstream_no_reply"
	CodeNoTokens        = "no_tokens" // upstream trả về mà không có token nào
	// Upstream ĐÃ trả nội dung (thân phản hồi có "content") nhưng KHÔNG có usage
	// record nào về, nên không token nào được ghi và không đồng nào thu được.
	// Đây KHÔNG phải lỗi upstream — nó là số liệu bị mất ở đường usage, tức mất
	// doanh thu. Đo được 5 hàng dạng này trên DB thật; nhãn no_tokens che mất
	// chúng vì "không token" nghe như upstream không phục vụ.
	CodeUsageMissing = "usage_missing"
)

// retiredCodes ánh xạ mã ĐÃ BỎ về mã hiện hành.
//
// Vì sao cần: migrate v12/v13 đổi tên các mã này TRONG request_logs, nhưng KHÔNG
// đổi trong request_attempts. Chừng nào nhãn của request được suy ra từ chính hàng
// log thì không ai thấy; từ khi nó nói theo LƯỢT CUỐI, mã cũ nằm trên attempt lại
// leo lên hàng log — đo được 16 hàng quay về 'model_disabled' ngay sau vòng gán
// nhãn đầu tiên, một mã mà bảng dịch của UI không có nên nó in ra chuỗi thô.
//
// Chuẩn hoá Ở ĐÂY chứ không ở SQL: đây là chỗ duy nhất biết bộ mã, nên một lần
// đổi tên về sau chỉ phải sửa một chỗ.
var retiredCodes = map[string]string{
	"model_disabled":          CodeModelDisabled,
	"upstream_model_disabled": CodeModelDisabled,
}

// CanonicalCode trả mã hiện hành cho một mã đọc từ DB. Mã không nằm trong danh
// sách đã bỏ thì trả về nguyên vẹn — kể cả mã lạ, vì in mã lạ vẫn hơn xoá nó.
func CanonicalCode(code string) string {
	if current, retired := retiredCodes[code]; retired {
		return current
	}
	return code
}

// upstreamErrorBody là hình dạng lỗi mà CPA trả xuống. Cả `code` và `type` đều
// xuất hiện tuỳ nhà cung cấp, nên đọc cả hai.
type upstreamErrorBody struct {
	Error struct {
		Code         string `json:"code"`
		Type         string `json:"type"`
		Message      string `json:"message"`
		Model        string `json:"model"`
		ResetSeconds int    `json:"reset_seconds"`
	} `json:"error"`
}

// isHTMLBody nhận ra thân lỗi là một trang HTML thay vì JSON/câu ngắn.
func isHTMLBody(body string) bool {
	head := strings.ToLower(body)
	if len(head) > 512 {
		head = head[:512]
	}
	return strings.Contains(head, "<!doctype html") || strings.Contains(head, "<html")
}

// htmlTitle bóc nội dung <title> của trang lỗi.
func htmlTitle(body string) string {
	low := strings.ToLower(body)
	start := strings.Index(low, "<title>")
	if start < 0 {
		return ""
	}
	start += len("<title>")
	end := strings.Index(low[start:], "</title>")
	if end < 0 {
		return ""
	}
	title := strings.TrimSpace(body[start : start+end])
	// Trang lỗi Cloudflare gói tiêu đề nhiều dòng/khoảng trắng.
	title = strings.Join(strings.Fields(title), " ")
	if len(title) > 120 {
		title = title[:120] + "…"
	}
	return title
}

// ClassifyError biến (outcome, http status, thân lỗi) thành một mã ổn định.
//
// Thứ tự xét có chủ đích: mã do nhà cung cấp tự khai luôn thắng, rồi tới dấu
// hiệu trong câu chữ, cuối cùng mới tới HTTP status. Đọc câu chữ là việc phải
// làm — CPA không có enum mã lỗi cho những trạng thái này, nó chỉ có văn bản.
func ClassifyError(outcome string, httpStatus int, rawBody string) string {
	body := strings.TrimSpace(rawBody)

	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "canceled":
		// Client tự ngắt. Đây KHÔNG phải lỗi hệ thống và không nên trông giống
		// lỗi upstream — nhưng token thì có thể đã bị tiêu thật.
		return CodeClientCanceled
	case "rejected":
		// Plugin tự chặn ở intercept_before; câu chữ do plugin viết nên tin được.
		if code := classifyPluginReject(body); code != CodeNone {
			return code
		}
		return CodeQuotaExhausted
	}

	if body == "" && httpStatus == 0 {
		return CodeNone
	}

	// Thân lỗi JSON của nhà cung cấp: mã tự khai là nguồn đáng tin nhất.
	var parsed upstreamErrorBody
	if strings.HasPrefix(body, "{") {
		if errUnmarshal := json.Unmarshal([]byte(body), &parsed); errUnmarshal == nil {
			if code := normalizeUpstreamCode(parsed.Error.Code); code != CodeNone {
				return code
			}
			if code := classifyMessage(parsed.Error.Message); code != CodeNone {
				return code
			}
			if code := normalizeUpstreamCode(parsed.Error.Type); code != CodeNone {
				return code
			}
		}
	}
	if code := classifyMessage(body); code != CodeNone {
		return code
	}
	return classifyStatus(httpStatus)
}

// classifyPluginReject đọc lý do plugin tự từ chối.
func classifyPluginReject(body string) string {
	low := strings.ToLower(body)
	switch {
	// MÃ DO CHÍNH PLUGIN VIẾT RA ĐỨNG TRƯỚC MỌI PHÉP ĐOÁN THEO CÂU CHỮ.
	//
	// terminateJSON đặt mã vào error.type, nên với hàng 'rejected' cái mã đó là sự
	// thật, không phải một manh mối để suy. Bản trước không có vế này: mọi mã plugin
	// tự sinh mà không khớp một chuỗi tiếng Anh nào ở dưới đều rơi về nhánh mặc định
	// quota_exhausted ở cuối ClassifyError.
	case strings.Contains(low, CodeModelUnpriced):
		return CodeModelUnpriced
	case strings.Contains(low, CodeModelNotServed):
		return CodeModelNotServed
	case strings.Contains(low, "quota") && (strings.Contains(low, "exhaust") || strings.Contains(low, "expired")):
		return CodeQuotaExhausted
	case strings.Contains(low, "wallet") || strings.Contains(low, "balance"):
		return CodeWalletEmpty
	case strings.Contains(low, "disabled"):
		return CodeKeyDisabled
	case strings.Contains(low, "expired"):
		return CodeKeyExpired
	case strings.Contains(low, "model") && strings.Contains(low, "allow"):
		return CodeModelNotAllowed
	case strings.Contains(low, "provider") && strings.Contains(low, "allow"):
		return CodeProviderNotAllowed
	case strings.Contains(low, "ip"):
		return CodeIPNotAllowed
	case strings.Contains(low, "rate") || strings.Contains(low, "rpm"):
		return CodeRateLimited
	}
	return CodeNone
}

// normalizeUpstreamCode gom các mã nhà cung cấp tự khai về mã của plugin.
func normalizeUpstreamCode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return CodeNone
	case "model_cooldown":
		return CodeModelCooldown
	case "billing_error", "insufficient_quota", "credit_exhausted":
		return CodeUpstreamCredit
	case "auth_unavailable", "no_auth_available":
		return CodeAuthUnavailable
	case "model_disabled":
		return CodeModelDisabled
	case "rate_limit_error", "rate_limit_exceeded":
		return CodeRateLimited
	case "timeout", "deadline_exceeded":
		return CodeUpstreamTimeout
	// invalid_request_error là mã bọc ngoài chung chung của CPA — nó xuất hiện
	// trên cả "model bị tắt" và "upstream đang lỗi", nên KHÔNG được dùng làm
	// kết luận; trả None để tầng đọc câu chữ quyết định.
	case "invalid_request_error", "error", "api_error":
		return CodeNone
	}
	return CodeNone
}

// classifyMessage đọc dấu hiệu trong câu chữ. Đây là đường duy nhất cho những
// trạng thái CPA chỉ diễn đạt bằng văn bản.
func classifyMessage(msg string) string {
	low := strings.ToLower(msg)
	if low == "" {
		return CodeNone
	}
	switch {
	case strings.Contains(low, "context canceled"), strings.Contains(low, "client disconnected"):
		return CodeClientCanceled
	// auth_unavailable phải xét TRƯỚC cooldown: câu thật của CPA là
	// "auth_unavailable: no auth available (...); check Claude auth/key session
	// and cooldown state via /v0/management/auth-files" — nó CÓ chữ "cooldown"
	// nhưng nguyên nhân là hết credential, không phải model đang nguội.
	case strings.Contains(low, "auth_unavailable"), strings.Contains(low, "no auth available"):
		return CodeAuthUnavailable
	case strings.Contains(low, "cooling down"), strings.Contains(low, "cooldown"):
		return CodeModelCooldown
	case strings.Contains(low, "credit exhausted"), strings.Contains(low, "insufficient credit"),
		strings.Contains(low, "quota exceeded"):
		return CodeUpstreamCredit
	case strings.Contains(low, "model is disabled"), strings.Contains(low, "model disabled"),
		strings.Contains(low, "no available channel for model"),
		strings.Contains(low, "model_not_found"):
		// Câu chữ của NHÀ CUNG CẤP khi họ từ chối model. Chỉ nói đúng điều đó:
		// upstream từ chối model — KHÔNG phán "ngừng" hay "đóng", vì không đọc
		// được ý định của họ; câu gốc vẫn nằm trong error_message.
		return CodeModelDisabled
	// Trang lỗi HTML của gateway (Cloudflare/nginx): mã nằm trong <title>.
	case strings.Contains(low, "502 bad gateway"), strings.Contains(low, "bad gateway"):
		return CodeUpstreamGatewayError
	case strings.Contains(low, "504 gateway"), strings.Contains(low, "gateway time-out"),
		strings.Contains(low, "gateway timeout"):
		return CodeUpstreamTimeout
	// Đứt kết nối giữa response: xét TRƯỚC mọi luật 5xx, vì câu này thường đi
	// kèm status 500 do host quy đổi — mà nguyên nhân là đường truyền, không
	// phải upstream trả lỗi.
	case strings.Contains(low, "connection reset by peer"), strings.Contains(low, "read: connection reset"),
		strings.Contains(low, "unexpected eof"), strings.Contains(low, "broken pipe"),
		strings.Contains(low, "http2: client connection lost"):
		return CodeConnectionBroken
	// Quá tải / endpoint chưa sẵn sàng: upstream NHẬN request rồi báo bận.
	case strings.Contains(low, "overloaded"), strings.Contains(low, "endpoint is unavailable"),
		strings.Contains(low, "server is busy"), strings.Contains(low, "capacity"),
		strings.Contains(low, "try again later") && !strings.Contains(low, "rate limit"):
		return CodeUpstreamOverloaded
	case strings.Contains(low, "upstream provider is failing"), strings.Contains(low, "please retry"):
		return CodeUpstreamFailing
	case strings.Contains(low, "timeout"), strings.Contains(low, "deadline exceeded"):
		return CodeUpstreamTimeout
	case strings.Contains(low, "connection refused"), strings.Contains(low, "no such host"):
		return CodeUpstreamRefused
	case strings.Contains(low, "rate limit"):
		return CodeRateLimited
	case strings.Contains(low, "all quota packages"):
		return CodeQuotaExhausted
	}
	return CodeNone
}

// classifyStatus là đường cuối: HTTP status nói được loại lỗi ở mức thô.
func classifyStatus(status int) string {
	switch {
	case status == 0:
		return CodeUpstreamOther
	case status == 402:
		return CodeUpstreamCredit
	case status == 408 || status == 504:
		return CodeUpstreamTimeout
	case status == 429:
		return CodeRateLimited
	case status == 503:
		// 503 = service unavailable. Trước đây trả auth_unavailable, nhưng đó là
		// kết luận về NGUYÊN NHÂN mà status không nói. Câu chữ có chữ
		// "auth_unavailable"/"no auth available" thì classifyMessage đã bắt
		// TRƯỚC khi tới đây; còn lại 503 nghĩa là upstream đang không phục vụ.
		return CodeUpstreamOverloaded
	case status == 502:
		return CodeUpstreamGatewayError
	case status == statusClientClosed:
		// 499 nằm trong dải 4xx nhưng là quy ước của nginx cho "client đóng kết
		// nối". Để nó rơi xuống nhánh `>= 400` là gán upstream_other cho một lượt
		// mà upstream không hề từ chối gì — đúng nhóm hàng đo được trên DB thật.
		return CodeClientCanceled
	case status >= 500:
		return CodeUpstreamFailing
	case status >= 400:
		return CodeUpstreamOther
	}
	return CodeNone
}

// ErrorSummary rút một câu ngắn, đã bỏ JSON bọc ngoài, để hiện cạnh mã lỗi.
// UI vẫn giữ được nguyên văn ở phần chi tiết; đây là bản đọc được.
func ErrorSummary(rawBody string) string {
	body := strings.TrimSpace(rawBody)
	if body == "" {
		return ""
	}
	// Thân lỗi là TRANG HTML (Cloudflare/nginx trả 502/503 kèm cả trang): in
	// nguyên "<!DOCTYPE html>…" vào bảng log là vô nghĩa. Bóc <title> ra — đó
	// đúng là câu upstream muốn nói ("502 Bad Gateway").
	if isHTMLBody(body) {
		if title := htmlTitle(body); title != "" {
			return title
		}
		return "upstream trả về trang lỗi HTML"
	}
	if strings.HasPrefix(body, "{") {
		var parsed upstreamErrorBody
		if errUnmarshal := json.Unmarshal([]byte(body), &parsed); errUnmarshal == nil {
			msg := strings.TrimSpace(parsed.Error.Message)
			if msg != "" {
				if parsed.Error.ResetSeconds > 0 {
					return fmt.Sprintf("%s (mở lại sau %ds)", msg, parsed.Error.ResetSeconds)
				}
				return msg
			}
		}
	}
	if len(body) > 200 {
		return body[:200] + "…"
	}
	return body
}
