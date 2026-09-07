package logging

import (
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/requeststate"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// CHUẨN PHÂN LOẠI KẾT QUẢ MỘT REQUEST
//
// Một request có thể đi qua nhiều lượt gọi (CPA đổi credential khi một lượt
// lỗi). Câu hỏi "request này kết thúc thế nào" vì thế phải có MỘT quy tắc, và
// quy tắc đó là: NÓI THEO LƯỢT FALLBACK CUỐI.
//
// Vì sao cần viết lại: bản trước quyết định bằng EXISTS(bất kỳ lượt nào), nên
// đo được trên DB thật 1.327 hàng ghi 'failed' trong khi lượt cuối là
// 'abandoned', 22 hàng ghi 'succeeded' mà lượt cuối bị bỏ giữa đường, và 3 hàng
// ghi 'failed' dù lượt cuối THÀNH CÔNG.
//
// Và mã lỗi thì bị 'no_tokens' chiếm chỗ: lượt 'abandoned' không bao giờ có
// http_status (1.771/1.771 hàng) và gần như không bao giờ có error_code
// (1.736/1.740 rỗng), nên chuỗi COALESCE cũ rơi xuống bậc cuối là 'no_tokens'.
// Kết quả: 390/754 hàng 'no_tokens' có error_message NÓI RÕ nguyên nhân khác
// ("The upstream provider is failing right now" 147 hàng, "context canceled"
// 103, "model is disabled: claude-fable-5" 29). Nguyên nhân nằm ngay trên cùng
// hàng đó mà nhãn vẫn nói "không token".
//
// 'no_tokens' từ nay là bậc CUỐI CÙNG — nghĩa "không nguồn nào biết nguyên
// nhân", không phải một chẩn đoán.

// FinalEvidence gom mọi bằng chứng có thể có về kết cục của một request. Không
// field nào là bắt buộc: thiếu nguồn nào thì bậc đó bị bỏ qua.
type FinalEvidence struct {
	// CPA tự báo gì. Đây là ý kiến của host, KHÔNG phải kết luận: host báo
	// 'succeeded' cho cả request mà client nhận 200 rỗng.
	HostOutcome string
	HostStatus  int
	HostError   string

	// Lượt fallback CUỐI — nguồn ưu tiên số một.
	HasLastAttempt bool
	LastOutcome    string
	LastStatus     int
	LastCode       string
	LastMessage    string

	// Bằng chứng tiền/token: có lượt nào sinh token không.
	AnyOutputServed bool
	// AnyTokensServed is the legacy name retained for relabel callers compiled
	// against the previous evidence struct. It is normalized immediately and
	// never treated as a separate rule.
	AnyTokensServed       bool
	TokenSource           string
	TokenQuality          string
	AnyBilledUsage        bool
	ProviderOutputTokens  int64
	RecoveredOutputTokens int64

	// HadFailedAttemptBeforeServe: trong chuỗi attempt của request này CÓ một lượt
	// 'failed' TRƯỚC lượt thành công đầu tiên. Đây là bằng chứng DUY NHẤT hợp lệ
	// cho nhãn retry_succeeded.
	//
	// Vì sao phải là một field riêng: nhãn đó là khẳng định về CHUỖI, còn
	// HostOutcome và LastOutcome chỉ nói về host và về LƯỢT CUỐI. Suy từ
	// "host báo failed" là suy từ trạng thái ra đời TRƯỚC KHI usage record về —
	// đo trên dữ liệu thật: 23/24 hàng gán kiểu đó chỉ có ĐÚNG MỘT attempt
	// succeeded không mã lỗi, nên modal mở ra không có log lỗi nào để hiện.
	HadFailedAttemptBeforeServe bool

	// ResponseHasContent: thân phản hồi đã lưu (chế độ log full) có nội dung do
	// model sinh. Nếu có content mà không token nào được ghi thì token đã MẤT ở
	// đường usage — đó là usage_missing, không phải "upstream không phục vụ".
	ResponseHasContent bool
}

// FinalVerdict là kết luận: bốn thứ đi thành một bộ, không được lệch nhau.
type FinalVerdict struct {
	Outcome           string
	Code              string
	Type              string
	Message           string
	HTTPStatus        int
	UpstreamAttempted bool
	UpstreamServed    bool
	Billable          bool
	TokenSource       string
	TokenQuality      string
	BillingStatus     string
	Settlement        string
}

// ClassifyFinal áp chuẩn trên cho một request.
//
// Thứ tự OUTCOME:
//  1. 'rejected' do plugin tự chặn: đã chốt ở admission, không bàn lại.
//  2. Có token ở bất kỳ lượt nào → 'succeeded'. Tiền đã thu thì không được gọi
//     là thất bại, bất kể câu chữ của lượt nào. Nhãn là 'succeeded' nhưng MÃ vẫn
//     nói lượt cuối lỗi nếu nó lỗi thật — xem servedVerdict.
//  3. Lượt cuối 'succeeded' → 'succeeded'.
//  4. Client tự ngắt mà không lượt nào lỗi upstream → 'canceled'. Nhưng nếu chuỗi
//     bậc thang mã lỗi tìm ra một lỗi upstream THẬT (câu lỗi của host nói 502) thì
//     kết quả trở lại 'failed': kết quả và mã phải nói cùng một chuyện, hai chiều.
//  5. Còn lại → 'failed'.
//
// Thứ tự MÃ LỖI (dừng ở bậc đầu tiên có câu trả lời):
//  1. error_code của lượt cuối;
//  2. HTTP status của lượt cuối;
//  3. phân loại từ error_message của lượt cuối;
//  4. phân loại từ thân lỗi host gửi kèm — bậc CÒN THIẾU của bản cũ, chính là
//     390 hàng nói trên;
//  5. HTTP status host gửi;
//  6. có content trong thân phản hồi mà không token → usage_missing;
//  7. lượt cuối chưa bao giờ được claim → upstream_no_reply;
//  8. no_tokens.
func ClassifyFinal(ev FinalEvidence) FinalVerdict {
	if !ev.AnyOutputServed {
		ev.AnyOutputServed = ev.AnyTokensServed
	}
	host := strings.ToLower(strings.TrimSpace(ev.HostOutcome))
	// Mã đọc từ DB có thể là mã ĐÃ BỎ: migrate v12/v13 đổi tên chúng trong
	// request_logs nhưng không trong request_attempts, và bậc 1 của chuỗi dưới đây
	// đọc đúng cột đó. Chuẩn hoá ngay ở cửa vào để một mã cũ không leo lên hàng log.
	ev.LastCode = CanonicalCode(ev.LastCode)

	// 1. Plugin tự từ chối: quyết định đã đưa ra trước khi gọi upstream.
	if host == "rejected" {
		return withLifecycle(FinalVerdict{
			Outcome:    "rejected",
			Code:       ClassifyError("rejected", ev.HostStatus, ev.HostError),
			Type:       "policy",
			Message:    RedactSecrets(ErrorSummary(ev.HostError)),
			HTTPStatus: ev.HostStatus,
		}, ev)
	}

	// 2. Có token = đã phục vụ. Đây là bằng chứng mạnh nhất và nó thắng mọi câu chữ.
	if ev.AnyOutputServed {
		return servedVerdict(ev, host)
	}

	// 3-5. Không token: kết quả theo lượt cuối, rồi tới ý kiến của host.
	outcome := "failed"
	switch {
	case ev.HasLastAttempt && ev.LastOutcome == "succeeded" && ev.ResponseHasContent &&
		!hasUpstreamFault(ev):
		// THÂN CÓ NỘI DUNG = ĐÃ PHỤC VỤ. Không đọc được số KHÁC không có số.
		//
		// Bản trước giữ 'failed' với lập luận "không token nào thì không phục vụ
		// được gì". Lập luận đó SAI, và nó sai vì gộp hai chuyện khác nhau:
		// upstream không sinh gì, và đường usage của host không mang số về. Đo
		// trên hệ thật 2026-08-31/09-01: 135/135 hàng mang mã usage_missing đều
		// ghi 'failed', trong đó 123 hàng có lượt cuối tự báo 'succeeded' và thân
		// phản hồi đủ nội dung (content_block_delta / tool_calls /
		// finish_reason:"stop"). Client nhận đủ câu trả lời, admin thấy badge đỏ.
		//
		// Nguyên nhân gốc nằm ở host, không ở upstream: 38/38 hàng gpt-5.6-sol có
		// tool_calls trong thân đều 0 token, và thân của chúng KHÔNG chứa khung
		// usage nào — CPA đọc usage theo TỪNG DÒNG (ObserveOpenAIStream) trong khi
		// khung SSE của gateway này có thể trải nhiều dòng, nên khung usage bị bỏ
		// im lặng.
		//
		// Mã lỗi vẫn nói ra chuyện thiếu số (bậc 7 của resolveFailureCode trả
		// usage_missing), nhưng KẾT QUẢ phải là 'succeeded': đó là điều đã xảy ra.
		//
		// VẾ hasUpstreamFault LÀ BẮT BUỘC. Chuỗi bậc thang mã chạy SAU nhánh này
		// (resolveFailureCode ở dưới), và bậc 1-4 của nó có thể tìm ra một lỗi
		// upstream THẬT trên lượt cuối. Không có vế này thì hàng ra
		// 'succeeded' + mã upstream_gateway_error — hai ô cạnh nhau kể hai chuyện,
		// đúng lớp lỗi mà hai clause "KẾT QUẢ và MÃ phải nói CÙNG một chuyện" ở
		// dưới tồn tại để chữa. Có lỗi upstream thật thì thân có nội dung cũng
		// không đủ: một phần câu trả lời rồi upstream sập vẫn là thất bại.
		outcome = "succeeded"
	case ev.HasLastAttempt && ev.LastOutcome == "succeeded":
		// Lượt cuối tự báo thành công, không token VÀ thân cũng không có nội dung:
		// thật sự không phục vụ được gì.
		outcome = "failed"
	case host == "canceled" && !hasUpstreamFault(ev):
		outcome = "canceled"
	case host == "in_flight" || (host == "" && !ev.HasLastAttempt):
		outcome = "in_flight"
	}

	code, msg, status := resolveFailureCode(ev, outcome)
	// KẾT QUẢ và MÃ phải nói CÙNG một chuyện. Nếu chuỗi bậc thang kết luận "client
	// tự ngắt" thì kết quả là 'canceled', bất kể host báo 'failed'.
	//
	// Đo được 416 hàng ghi outcome='failed' + code='client_canceled' + câu lỗi
	// "context canceled", lượt cuối 'abandoned' — tức không lượt nào lỗi. Hai ô cạnh
	// nhau kể hai chuyện: badge đỏ "Thất bại" trong khi mã nói client tự ngắt.
	// Nhãn của host không phải bằng chứng ở đây: chính nó là thứ đang bị xét lại.
	if code == CodeClientCanceled && !hasUpstreamFault(ev) {
		outcome = "canceled"
	}
	// Và CHIỀU NGƯỢC LẠI. Nếu bậc thang tìm ra một lỗi UPSTREAM thật thì kết quả là
	// 'failed', không phải 'canceled' — bất kể host báo gì.
	//
	// Vì sao cần: nhánh 'canceled' ở trên quyết định bằng hasUpstreamFault, hàm chỉ
	// nhìn LƯỢT CUỐI. Lượt cuối 'abandoned' không mã, không status, nên hàm trả
	// false và outcome thành 'canceled'; rồi bậc 4 đọc câu lỗi của host và tìm ra
	// đúng nguyên nhân upstream. Hai ô cạnh nhau kể hai chuyện — cùng một lỗi mà
	// bản trước đã chữa theo chiều kia.
	//
	// Đo trên bản sao DB thật 2026-08-31: 6 hàng ghi outcome='canceled' mang mã
	// upstream_gateway_error / rate_limited / upstream_other, câu lỗi của host là
	// "pix4k.com | 502: Bad gateway" và "bddevlab.online | 502: Bad gateway", 0
	// token, 0 tiền. Client không ngắt gì ở đó: upstream đã trả 502.
	if errorTypeForCode(code) == "upstream" && outcome == "canceled" {
		outcome = "failed"
	}
	return withLifecycle(FinalVerdict{
		Outcome:    outcome,
		Code:       code,
		Type:       errorTypeForCode(code),
		Message:    msg,
		HTTPStatus: status,
	}, ev)
}

// servedVerdict xử lý nhánh ĐÃ PHỤC VỤ. Nó vẫn phải nói lên chuyện request này
// từng lỗi hoặc client đã ngắt, vì đó là thông tin thật — nhưng nhãn không được
// làm admin tưởng mất tiền.
func servedVerdict(ev FinalEvidence, host string) FinalVerdict {
	// Có token không xoá được lỗi upstream. Một stream có thể đã trả một phần
	// rồi mới nhận 5xx/EOF; request vẫn failed, còn token đã có bằng chứng vẫn
	// được charge ở tầng attempt.
	if hasUpstreamFault(ev) {
		code, msg, status := resolveFailureCode(ev, "failed")
		return withLifecycle(FinalVerdict{Outcome: "failed", Code: code, Type: errorTypeForCode(code), Message: msg, HTTPStatus: status}, ev)
	}
	switch {
	case host == "canceled":
		// Client đóng kết nối SAU KHI upstream đã trả kết quả: token đã sinh, tiền
		// đã thu. Đây là hành vi bình thường của client stream.
		return withLifecycle(FinalVerdict{
			Outcome: "canceled",
			Code:    CodeClientCanceledAfterServe,
			Type:    "client",
			Message: "",
		}, ev)
	case ev.HadFailedAttemptBeforeServe:
		// Thử lại THẬT: chuỗi attempt có lượt lỗi trước lượt thành công.
		//
		// Điều kiện là bằng chứng CHUỖI, không phải HostOutcome. Bản trước dùng
		// `host == "failed" || ev.LastOutcome == "failed"` và nó sai gần như hoàn
		// toàn: host báo 'failed' vì request.complete chạy TRƯỚC khi usage record
		// về, tức nhãn ra đời trước số liệu. Đo được hàng 39146 (sinh 22:09:54,
		// sau khi đã sửa nhánh SQL) vẫn mang nhãn này với ĐÚNG MỘT attempt
		// succeeded không mã lỗi — mở modal ra không có log lỗi nào để hiện.
		return withLifecycle(FinalVerdict{
			Outcome: "succeeded",
			Code:    CodeRetrySucceeded,
			Type:    "retry",
			Message: "",
		}, ev)
	}
	// ĐÃ PHỤC VỤ, MÀ LƯỢT CUỐI VẪN LỖI. Đây là chuyện thật và phải nói ra.
	//
	// Hình dạng: CPA phục vụ xong ở lượt 1 rồi vẫn thử tiếp một credential nữa và
	// lượt đó lỗi — nên HadFailedAttemptBeforeServe là FALSE (lỗi nằm SAU thành
	// công, không phải trước) và hàng rơi xuống nhánh "thành công thẳng", mất sạch
	// mã lỗi. Đo trên DB thật 2026-08-31: 11 hàng đã có token/tiền mà lượt cuối
	// mang 400/502/504 — hàng 136 (122.615 token, 621.455 micro, lượt 2 lỗi 502),
	// 42654, 43227, 59140 cùng hình dạng.
	//
	// Nhãn phải là 'succeeded' — tiền đã thu thì không được gọi là thất bại, đó là
	// bậc 2 của chuẩn. Nhưng MÃ nói lượt cuối đã lỗi, và HTTP status đi kèm cùng
	// một nguồn với mã. Không có nó thì bảng log nói "thành công" trơn cho một
	// request mà admin cần biết là đã phải đổi tài khoản.
	// MÃ LỖI CỦA MỘT LƯỢT KHÔNG ĐƯỢC ĐEO LÊN HÀNG REQUEST.
	//
	// Bản trước, khi lượt CUỐI lỗi mà request đã phục vụ xong, trả về
	// outcome='succeeded' KÈM mã lỗi của lượt đó. Kết quả là những hàng tự phủ định:
	// đo trên hệ thật 2026-09-01 — succeeded/model_cooldown, succeeded/upstream_other,
	// succeeded/rate_limited. Một request đã phục vụ xong không "đang nguội" và không
	// "quá tần suất"; cái nguội là một CREDENTIAL trong chuỗi.
	//
	// Nó còn gây hai hỏng nữa, cả hai đo được:
	//   - chấm màu và bậc thang phân loại đọc error_type, nên hàng succeeded mang
	//     error_type='upstream' bị đường tự đếm loại hẳn — 10/12 hàng chết đúng vì vế
	//     đó;
	//   - hai vòng janitor cùng ghi cặp error_code/error_type (vòng gán nhãn và vòng
	//     gán nhãn thử lại), mỗi vòng một con trỏ, nên cùng một kết quả hiện hai nhãn
	//     khác nhau tuỳ hàng nào chạy sau.
	//
	// Mã lỗi của từng lượt vẫn còn NGUYÊN ở request_attempts — đúng chỗ của nó, và
	// modal "lượt gọi" đã hiện cả chuỗi. Hàng request chỉ nói kết quả của REQUEST.
	//
	// Ngoại lệ duy nhất giữ lại là client ngắt sau khi đã phục vụ: đó là kết luận về
	// chính REQUEST này (client đóng kết nối), không phải lỗi của một credential.
	if ev.HasLastAttempt && ev.LastOutcome == "failed" {
		if code, _, _ := resolveFailureCode(ev, "succeeded"); code == CodeClientCanceled {
			return withLifecycle(FinalVerdict{
				Outcome: "succeeded",
				Code:    CodeClientCanceledAfterServe,
				Type:    "client",
			}, ev)
		}
	}
	// Thành công thẳng: KHÔNG mã lỗi, KHÔNG câu lỗi, KHÔNG mã HTTP.
	//
	// HTTPStatus để 0 có chủ đích: thành công thì HTTP luôn 200, in nó ra cạnh
	// badge xanh là một ô thừa trên mọi hàng log.
	return withLifecycle(FinalVerdict{Outcome: "succeeded"}, ev)
}

// withLifecycle is the sole request-level state/accounting resolver. The code
// classifier above only explains an error; it cannot override lifecycle facts.
func withLifecycle(v FinalVerdict, ev FinalEvidence) FinalVerdict {
	upstreamFault := hasUpstreamFault(ev)
	hostErrorIsClientCancel := isClientCode(ClassifyError(ev.HostOutcome, ev.HostStatus, ev.HostError))
	if !upstreamFault && strings.EqualFold(ev.HostOutcome, "failed") &&
		ev.LastOutcome != "succeeded" && !ev.AnyOutputServed && !hostErrorIsClientCancel {
		upstreamFault = true
	}
	clientCanceled := !upstreamFault && (strings.EqualFold(ev.HostOutcome, "canceled") ||
		isClientCode(CanonicalCode(v.Code)))
	providerOutput, recoveredOutput := ev.ProviderOutputTokens, ev.RecoveredOutputTokens
	responseContent := ev.ResponseHasContent
	if ev.AnyOutputServed && providerOutput == 0 && recoveredOutput == 0 {
		responseContent = true
	}
	d := requeststate.Resolve(requeststate.Evidence{
		HostOutcome:                 ev.HostOutcome,
		UpstreamAttempted:           ev.HasLastAttempt,
		HasLastAttempt:              ev.HasLastAttempt,
		LastOutcome:                 ev.LastOutcome,
		HadFailedAttemptBeforeServe: ev.HadFailedAttemptBeforeServe,
		UpstreamFault:               upstreamFault,
		ClientCanceled:              clientCanceled,
		ProviderOutputTokens:        providerOutput,
		RecoveredOutputTokens:       recoveredOutput,
		ResponseHasContent:          responseContent,
		UsageBilled:                 ev.AnyBilledUsage,
	})
	v.Outcome = d.Outcome
	v.UpstreamAttempted = d.UpstreamAttempted
	v.UpstreamServed = d.UpstreamServed
	v.Billable = d.Billable
	v.TokenSource = d.TokenSource
	v.TokenQuality = d.TokenQuality
	v.BillingStatus = d.BillingStatus
	v.Settlement = d.Settlement
	switch d.Outcome {
	case "in_flight":
		v.Code, v.Type, v.Message, v.HTTPStatus = "", "", "", 0
	case "canceled":
		message := v.Message
		v.Code, v.Type, v.Message, v.HTTPStatus = CodeClientCanceled, "client", message, 0
		if d.UpstreamServed {
			v.Code = CodeClientCanceledAfterServe
		}
	case "succeeded":
		switch {
		case ev.HadFailedAttemptBeforeServe:
			v.Code, v.Type, v.Message, v.HTTPStatus = CodeRetrySucceeded, "retry", "", 0
		case ev.HasLastAttempt && ev.LastOutcome == "abandoned":
			// LƯỢT CUỐI BỊ BỎ GIỮA CHỪNG phải được nói ra ở ĐÂY, không phải ở
			// servedVerdict.
			//
			// withLifecycle là quyền CUỐI về cặp (Code, Type): nhánh 'succeeded' xoá
			// sạch mã của mọi hàng không thuộc diện retry. Nên một nhánh đặt mã ở
			// servedVerdict — chỗ trực giác nhất — bị xoá ngay sau đó, và test đỏ mà
			// mã vẫn rỗng. Đo được đúng như vậy khi làm vế này.
			//
			// Vì sao cần: 'abandoned' là nhãn ExpireStaleInFlight đóng cho lượt gọi
			// đã đăng ký mà không bao giờ publish usage. Hàng request vẫn phải là
			// 'succeeded' (token đã sinh, tiền đã thu — bậc 2 của chuẩn), nhưng nếu
			// không mã thì bảng log nói "thành công" trơn trong khi modal lượt gọi
			// hiện một lượt bị bỏ. Đo trên hệ thật 2026-09-06, request 930bcf82:
			// 471.336 token, 2.521.560 micro đã thu, lượt DUY NHẤT mang 'abandoned',
			// 0 token, 0 status.
			//
			// Type 'retry' vì đây là ghi chú về CHUỖI lượt gọi, không phải lỗi của
			// request — cùng nhóm với retry_succeeded.
			v.Code, v.Type, v.Message, v.HTTPStatus = CodeLastAttemptAbandoned, "retry", "", 0
		default:
			v.Code, v.Type, v.Message, v.HTTPStatus = "", "", "", 0
		}
	}
	return v
}

// hasUpstreamFault nói lượt cuối có dấu hiệu lỗi phía upstream hay không. Dùng
// để phân biệt "client ngắt" thật với "client ngắt vì upstream đã chết".
//
// Bằng chứng phía CLIENT không phải lỗi upstream. Hai vế dưới đây từng bỏ luật
// đó và chính chúng làm vô hiệu cái chốt "mã nói client ngắt thì kết quả là
// canceled" ở ClassifyFinal: lượt bị client cắt mang http_status=499 VÀ
// error_code=client_canceled, nên cả "LastStatus >= 400" lẫn "LastCode khác
// rỗng" đều đúng, hàm báo có lỗi upstream, và hàng nằm lại 'failed' trong khi mã
// của chính nó nói client tự ngắt. Đo trên DB thật: 62 hàng ghi
// failed + client_canceled (25 hàng sinh sau bản Q57), tất cả có total_tokens=0
// và lượt cuối mang đúng 499/client_canceled — đối chiếu 1.015 hàng gán đúng
// 'canceled'. 103 lượt gọi trong bảng mang 499, tức đây là dòng chảy liên tục
// chứ không phải dữ liệu cũ.
func hasUpstreamFault(ev FinalEvidence) bool {
	if !ev.HasLastAttempt {
		return false
	}
	if isClientCode(ev.LastCode) {
		return false
	}
	if ev.LastStatus >= 400 && ev.LastStatus != statusClientClosed {
		return true
	}
	if ev.LastCode != "" && ev.LastCode != CodeNoTokens {
		return true
	}
	return false
}

// statusClientClosed là 499 — quy ước của nginx cho "client đóng kết nối trước
// khi có phản hồi". Nó nằm trong dải 4xx nhưng KHÔNG nói gì về upstream: không
// có yêu cầu nào bị từ chối, chỉ có người gọi đi mất.
const statusClientClosed = 499

// isClientCode nhận ra các mã thuộc phía người gọi. Chúng là bằng chứng về
// CLIENT, nên không bao giờ được đọc thành dấu hiệu lỗi upstream.
func isClientCode(code string) bool {
	switch code {
	case CodeClientCanceled, CodeClientCanceledAfterServe:
		return true
	}
	return false
}

// resolveFailureCode chạy chuỗi bậc thang mã lỗi. Trả về (mã, câu, http status)
// để ba thứ luôn đến từ CÙNG một nguồn — bản cũ lấy mã ở một lượt và status ở
// lượt khác, nên hàng log hiện "Không token · 500" cho hai chuyện khác nhau.
func resolveFailureCode(ev FinalEvidence, outcome string) (string, string, int) {
	// Bậc 1: mã của chính lượt cuối.
	if ev.HasLastAttempt && ev.LastCode != "" && ev.LastCode != CodeNoTokens {
		return ev.LastCode, RedactSecrets(ErrorSummary(ev.LastMessage)), ev.LastStatus
	}
	// Bậc 2: HTTP status của lượt cuối.
	if ev.HasLastAttempt && ev.LastStatus >= 400 {
		if code := classifyStatus(ev.LastStatus); code != CodeNone {
			return code, RedactSecrets(ErrorSummary(ev.LastMessage)), ev.LastStatus
		}
	}
	// Bậc 3: câu lỗi của lượt cuối.
	//
	// KHÔNG còn lọc "câu do plugin viết" ở đây. Trước bản này billing.Charge ghi
	// "upstream trả về mà không có token nào" vào request_attempts.error_message,
	// và ClassifyError đọc câu tiếng Việt đó không khớp luật từ khoá nào nên trả về
	// upstream_other — bịa ra một lỗi upstream chưa từng có (43 hàng 'succeeded' bị
	// hạ oan ở lần quét lại). Cách chữa cũ là một danh sách câu cần lọc; cách chữa
	// GỐC là thôi viết câu đó: mã no_tokens đã nói đủ, còn cột error_message của
	// lượt gọi từ nay CHỈ chứa câu upstream. v23 dọn 85 hàng đã ghi.
	if ev.HasLastAttempt && strings.TrimSpace(ev.LastMessage) != "" &&
		ev.LastCode != CodeNoTokens {
		if code := ClassifyError("failed", ev.LastStatus, ev.LastMessage); code != CodeNone {
			return code, RedactSecrets(ErrorSummary(ev.LastMessage)), ev.LastStatus
		}
	}
	// Bậc 4: thân lỗi host gửi kèm request.complete. ĐÂY LÀ BẬC BẢN CŨ THIẾU —
	// 390 hàng 'no_tokens' có nguyên nhân thật nằm đúng ở đây.
	//
	// Cũng không còn lọc câu plugin: từ v23 HostError đọc từ cột BẤT BIẾN
	// host_error_message, cột mà chỉ đường của host ghi và không vòng dọn nào ghi
	// đè. Câu do plugin sinh không có đường nào vào được đây nữa.
	if strings.TrimSpace(ev.HostError) != "" {
		if code := ClassifyError("failed", ev.HostStatus, ev.HostError); code != CodeNone {
			return code, RedactSecrets(ErrorSummary(ev.HostError)), ev.HostStatus
		}
	}
	// Bậc 5: HTTP status host gửi.
	if ev.HostStatus >= 400 {
		if code := classifyStatus(ev.HostStatus); code != CodeNone {
			return code, RedactSecrets(ErrorSummary(ev.HostError)), ev.HostStatus
		}
	}
	// Bậc 6: client tự ngắt và không có dấu hiệu lỗi nào khác.
	if outcome == "canceled" {
		return CodeClientCanceled, "", 0
	}
	// BẬC 7 ĐÃ BỎ: 'usage_missing' là mã của thời kỳ CHƯA có đường tự đếm.
	//
	// Nó từng có nghĩa "upstream đã trả nội dung mà không nguồn nào ghi được token" —
	// một sự thật cần nói ra khi mkp chỉ có duy nhất đường usage của host. Bây giờ
	// điều kiện đó không thể đúng nữa: có nội dung nghĩa là hàng thoả HasContentEvidence,
	// và với hàng đó bậc tự đếm LUÔN đếm được từ request_bytes (đo ở intercept_before,
	// cố định trước khi upstream trả byte đầu tiên).
	//
	// Giữ nó lại là để một mã nói "mất số liệu" đứng trên hàng có số liệu nằm sẵn ở
	// cột bên cạnh — đo trên hệ thật 2026-09-01: hàng 82951 mang succeeded/usage_missing
	// với request_bytes = 1.023.264 (255.816 token) và thân 38.539 byte. Mã đó rơi
	// xuống bậc 8/bậc cuối, nơi nó thuộc về: "không nguồn nào biết".
	// Bậc 8: lượt cuối chưa bao giờ được claim → upstream không trả gì.
	if ev.HasLastAttempt && (ev.LastOutcome == "in_flight" || ev.LastOutcome == "abandoned") {
		return CodeUpstreamNoReply, "upstream không trả phản hồi nào", 0
	}
	// Bậc cuối: thật sự không nguồn nào biết.
	return CodeNoTokens, "không lượt gọi nào sinh token", 0
}

// errorTypeForCode gom mã về NHÓM, để cột error_type không còn là chuỗi tuỳ ý.
func errorTypeForCode(code string) string {
	switch code {
	case CodeNone:
		return ""
	case CodeClientCanceled, CodeClientCanceledAfterServe:
		return "client"
	case CodeRetrySucceeded:
		return "retry"
	case CodeNoTokens, CodeUpstreamNoReply, CodeUsageMissing:
		return "empty"
	case CodeLastAttemptAbandoned:
		// Ghi chú về CHUỖI lượt gọi, cùng nhóm với retry_succeeded: request đã phục
		// vụ, chỉ là lượt cuối không đóng bình thường. Rơi vào default là bị dán
		// 'upstream' — đọc như thể nhà cung cấp gây lỗi cho một request thành công.
		return "retry"
	case CodeQuotaExhausted, CodeWalletEmpty, CodeKeyDisabled, CodeKeyExpired,
		CodeModelNotAllowed, CodeProviderNotAllowed, CodeIPNotAllowed,
		// model_unpriced là quyết định của CHÍNH hệ này (chưa có giá thì không cho
		// đi), nên nó thuộc nhóm 'policy'. Rơi vào default là bị dán 'upstream' —
		// đọc như thể nhà cung cấp gây lỗi, trong khi upstream chưa hề được gọi.
		CodeModelUnpriced, CodeModelNotServed:
		return "policy"
	default:
		return "upstream"
	}
}

// ResponseHasRealContent nói thân phản hồi đã lưu có chữ do model sinh hay
// không. Chỉ có ở chế độ log full; thiếu thân thì trả false chứ không đoán.
//
// Luật thật nằm ở store.HasContentEvidence — MỘT danh sách dấu hiệu duy nhất, và
// câu SQL đọc bằng chứng theo lô được SINH RA từ chính danh sách đó. Trước bản
// này luật có hai bản viết tay (một Go ở đây, một khối LIKE trong
// RelabelCandidates) và chúng đã lệch nhau thật: bản SQL thiếu `"content":""` nên
// gán "có nội dung" cho 6 hàng mà bản Go gán "im lặng", và nhãn nhảy tuỳ theo
// đường nào chạy sau.
//
// Hàm này giữ lại làm tên gọi của tầng logging (chỗ duy nhất quyết định nhãn),
// không giữ lại một bản luật thứ hai.
func ResponseHasRealContent(body string) bool {
	return store.HasContentEvidence(body)
}
