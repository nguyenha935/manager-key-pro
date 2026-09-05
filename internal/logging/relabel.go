package logging

import (
	"log"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// relabelBatchSize giữ mỗi lô nhỏ. Janitor chạy 5 phút một lần, giữa các lô CPA
// phục vụ bình thường — bài học Q49b: một câu UPDATE quét cả bảng giữ khoá ghi
// hàng phút và làm CPA trả 502.
const relabelBatchSize = 200

// relabelSweepBudget là thời gian TỐI ĐA một vòng janitor dành cho việc gán nhãn.
//
// Vì sao cần cả lô NHỎ và trần thời gian: 200 hàng mỗi 5 phút thì 34.874 hàng mất
// hơn 14 tiếng mới xong, tức admin phải đợi qua đêm mới thấy nhãn đúng. Nhưng gộp
// thành một câu quét cả bảng là đúng lỗi Q49b (khoá ghi hàng phút, CPA trả 502).
//
// Lời giải: NHIỀU lô nhỏ trong một vòng, mỗi lô một giao dịch riêng, dừng khi hết
// ngân sách. Giữa hai lô khoá được nhả nên CPA vẫn phục vụ; đo được mỗi lô chỉ
// vài chục ms trên DB thật nên 20 giây đủ đi hết bảng trong một hai vòng janitor.
const relabelSweepBudget = 20 * time.Second

// RelabelStandardVersion là PHIÊN BẢN của bộ luật gán nhãn (ClassifyFinal).
//
// TĂNG SỐ NÀY mỗi lần sửa luật. Janitor so nó với số đã lưu trong settings và đặt
// lại con trỏ khi hai số khác nhau, nên hàng cũ được gán lại bằng luật mới mà
// không cần một migration riêng chỉ để ghi số 0.
//
//	1 — bản đầu: kết quả nói theo lượt fallback CUỐI, thêm bậc đọc câu lỗi host.
//	2 — kết quả phải ĐỒNG Ý với mã: mã client_canceled thì outcome là 'canceled',
//	    không phải 'failed' (đo được 416 hàng badge đỏ "Thất bại" đứng cạnh mã nói
//	    client tự ngắt).
//	4 — nhận diện nội dung theo FRAME, gồm cả stream kiểu OpenAI và tool_use.
//	    Bản 3 chỉ nhìn frame content_block_* nên bỏ sót 287 hàng stream OpenAI
//	    (nội dung trong delta/reasoning_content) và mọi phản hồi tool_use.
//	5 — TOKEN PLUGIN TỰ CỨU cũng là bằng chứng ĐÃ PHỤC VỤ (bậc 2).
//	    Trước bản này bậc 2 chỉ hỏi request_attempts và usage_records — đúng hai
//	    đường mà số liệu bị mất. Nên 15 hàng vừa cứu được token ra (6.328 token,
//	    thân có content_block_delta + message_stop) vẫn không qua được bậc 2 và chỉ
//	    chuyển từ upstream_no_reply sang usage_missing: vẫn sai, chỉ đổi tên nhãn.
//	3 — "content":[] KHÔNG còn được coi là nội dung, và nhãn retry_succeeded phải
//	    có bằng chứng CHUỖI attempt.
//	    message_start của Claude luôn mang mảng content RỖNG, nên bậc 7
//	    (usage_missing) chặn mất bậc 8 (upstream_no_reply) trên mọi lượt gọi mà
//	    upstream chỉ mở stream rồi im lặng — đo được 30 hàng "Mất số liệu usage"
//	    có token vào 97k-270k, out = 0, KHÔNG usage record và KHÔNG tiền nào.
//	    Cùng bản này, retry_succeeded thôi suy từ HostOutcome='failed' (nhãn ra
//	    đời trước khi usage record về, sai 23/24 hàng).
//	6 — BẰNG CHỨNG PHÍA CLIENT không còn bị đọc thành lỗi upstream, và câu do
//	    CHÍNH PLUGIN viết không còn là bằng chứng.
//	    Hai lỗi cùng làm sai nhãn theo hai hướng ngược nhau:
//	    (a) hasUpstreamFault trả true cho lượt bị client cắt (http_status=499 VÀ
//	        error_code=client_canceled đều khớp hai vế của nó), nên cái chốt của
//	        bản 2 không bao giờ chạy — đo được 62 hàng 'failed'+client_canceled,
//	        25 hàng sinh sau bản trước, trên 103 lượt gọi mang 499;
//	    (b) bậc 3 và bậc 4 đọc câu tiếng Việt do plugin sinh ('upstream trả về mà
//	        không có token nào', 'request biến mất trước khi có kết quả…') bằng
//	        ClassifyError, không khớp luật từ khoá nào nên ra upstream_other — bịa
//	        ra lỗi upstream cho 43 hàng đang mang nhãn 'succeeded'.
//	    Chạy thử hai lượt trên bản sao DB thật: lượt 1 sửa 319 hàng, lượt 2 sửa 0.
//	7 — BẰNG CHỨNG KHÔNG CÒN BỊ KẾT LUẬN XOÁ. Câu lỗi của host chuyển sang cột
//	    BẤT BIẾN host_error_message (v23), nên hai hàm chỉ tồn tại để bù cho vòng
//	    tròn cũ đã BỎ: isPluginPhrase (lọc câu ở đầu vào) và recentUpgradeOnly
//	    (chặn vòng cửa sổ theo một hướng).
//	    Vòng tròn đó là: ApplyRelabel ghi đè error_message bằng câu do plugin sinh,
//	    còn evidenceOf lại đọc CHÍNH cột đó làm câu lỗi của host — lần gán thứ hai
//	    đọc bằng chứng mà lần thứ nhất đã xoá. Hệ quả đo trên bản sao DB thật: vòng
//	    cửa sổ không có chặn sửa đúng 2 hàng cần sửa nhưng LÀM SAI 18 hàng khác.
//	    Cắt ở cột thì vòng cửa sổ được HAI CHIỀU trở lại, và đó là điều kiện để 87
//	    hàng ghi 'succeeded' với 0 token / 0 tiền / 0 cứu được (id 35719–58750, nằm
//	    sau lưng con trỏ và ngoài cửa sổ 400 hàng) được xét lại đúng.
//	8 — THÂN CÓ NỘI DUNG = ĐÃ PHỤC VỤ. "Không đọc được số" thôi bị đọc thành
//	    "thất bại". Đo trên hệ thật 2026-09-01: 170 hàng mang mã usage_missing,
//	    155 hàng trong đó ghi outcome='failed' với lượt cuối tự báo 'succeeded',
//	    thân đủ nội dung, và KHÔNG lượt nào mang mã lỗi thật (0 hàng có mã ngoài
//	    ''/no_tokens). Client nhận đủ câu trả lời, admin thấy badge đỏ.
//	    Nguyên nhân nằm ở đường usage của host, không ở upstream: 38/38 hàng
//	    gpt-5.6-sol có tool_calls trong thân đều 0 token và thân KHÔNG chứa khung
//	    usage nào — CPA đọc usage theo TỪNG DÒNG (ObserveOpenAIStream +
//	    jsonPayload ở usage_helpers.go:1152) trong khi khung SSE của gateway đó
//	    trải nhiều dòng, nên khung usage bị bỏ im lặng.
//	    Mã vẫn là usage_missing — chuyện thiếu số phải nói ra; chỉ KẾT QUẢ đổi.
const RelabelStandardVersion int64 = 8

// RelabelSweep chạy nhiều lô cho tới khi hết bảng hoặc hết ngân sách thời gian.
// Trả về (số hàng ĐÃ ĐỔI, số hàng đã xét) của cả vòng.
func RelabelSweep(db *store.DB) (int, int) {
	// Luật đã đổi từ lần chạy trước? Quay lại đầu bảng.
	if db.EnsureRelabelStandard(RelabelStandardVersion) {
		log.Printf("[mkp] q51 relabel: luat gan nhan len ban %d, gan lai tu dau bang",
			RelabelStandardVersion)
	}
	deadline := time.Now().Add(relabelSweepBudget)
	totalChanged, totalSeen := 0, 0
	for time.Now().Before(deadline) {
		changed, seen := RelabelBatch(db)
		totalChanged += changed
		totalSeen += seen
		// seen == 0 nghĩa là hết ứng viên: dừng, đừng quay vòng không tải.
		if seen == 0 || db.RelabelDone() {
			break
		}
	}
	return totalChanged, totalSeen
}

// relabelRecentWindow là số hàng MỚI NHẤT được gán nhãn lại MỖI vòng janitor, bất
// kể con trỏ đã đi qua hay chưa.
//
// Vì sao cần một vòng thứ hai: con trỏ đi một chiều, nên hàng nào được xét TRƯỚC
// khi bằng chứng của nó về sẽ mang nhãn sai mãi mãi. Bằng chứng về muộn là chuyện
// thường xuyên — request.complete và usage.handle đi trên hai hàng đợi, đo được
// usage về trung bình ~1,2 giây sau khi hàng log sinh. Đo trên DB thật: hàng 47196
// và 47070 mang 'failed/client_canceled' trong khi có 183.333 / 180.813 token vào
// và đã thu 916.815 / 904.215 micro; chạy ClassifyFinal trên bằng chứng hiện tại
// của chúng cho ra 'succeeded' không mã lỗi.
//
// 400 hàng ≈ hơn một giờ lưu lượng ở nhịp hiện tại, tức mọi hàng đều được xét lại
// nhiều lần trong khoảng thời gian bằng chứng còn có thể về. Trần cứng và ORDER BY
// trên khoá chính, nên chi phí không tăng theo kích thước bảng.
const relabelRecentWindow = 400

// RelabelRecent gán lại nhãn cho cửa sổ hàng MỚI NHẤT. Trả về (số hàng ĐÃ ĐỔI,
// số hàng đã xét).
//
// KHÔNG chạm con trỏ: vòng theo con trỏ (RelabelSweep) vẫn lo phần lịch sử, vòng
// này lo phần "bằng chứng vừa về". Hai vòng dùng CÙNG câu đọc bằng chứng và CÙNG
// ClassifyFinal nên không thể gán hai nhãn khác nhau cho cùng một hàng.
//
// HAI CHIỀU từ bản 7. Trước đó nó bị chặn chỉ-được-NÂNG (recentUpgradeOnly) vì
// gán lại lần thứ hai đọc phải bằng chứng mà lần thứ nhất đã xoá — xem
// evidenceOf. Cột bất biến của v23 cắt vòng đó, nên vòng này lại được phép HẠ
// nhãn, và đó là đường duy nhất về cho 87 hàng ghi 'succeeded' mà không token,
// không tiền, không cứu được gì.
func RelabelRecent(db *store.DB) (int, int) {
	rows, errRows := db.RelabelRecentCandidates(relabelRecentWindow)
	if errRows != nil {
		log.Printf("[mkp] relabel recent candidates: %v", errRows)
		return 0, 0
	}
	if len(rows) == 0 {
		return 0, 0
	}
	decisions := make([]store.RelabelDecision, 0, len(rows))
	for _, row := range rows {
		verdict := ClassifyFinal(evidenceOf(row))
		decisions = append(decisions, store.RelabelDecision{
			LogID:        row.LogID,
			Outcome:      verdict.Outcome,
			ErrorCode:    verdict.Code,
			ErrorType:    verdict.Type,
			ErrorMessage: verdict.Message,
			HTTPStatus:   verdict.HTTPStatus,
		})
	}
	if len(decisions) == 0 {
		return 0, len(rows)
	}
	changed, errApply := db.ApplyRelabel(decisions)
	if errApply != nil {
		log.Printf("[mkp] apply relabel recent: %v", errApply)
		return 0, len(rows)
	}
	return changed, len(rows)
}

// RelabelBatch gán lại nhãn cho MỘT lô hàng log cũ, dùng ĐÚNG hàm quyết định mà
// hook request.complete dùng (ClassifyFinal).
//
// Vì sao cần: nhãn của hàng cũ do khối CASE trong SQL đặt, và khối đó quyết định
// bằng EXISTS(bất kỳ lượt nào) chứ không theo lượt fallback CUỐI. Nó cũng không
// có bậc nào đọc câu lỗi, nên 390/754 hàng 'no_tokens' trên DB thật có nguyên
// nhân thật ("The upstream provider is failing right now" 147 hàng,
// "context canceled" 103, "model is disabled: claude-fable-5" 29) nằm ngay trong
// error_message của chính hàng đó mà nhãn vẫn nói "không token".
//
// Hàm này chạy trong janitor, theo lô, con trỏ lưu ở settings nên restart không
// mất chỗ dừng. Trả về (số hàng ĐÃ ĐỔI, số hàng đã xét).
func RelabelBatch(db *store.DB) (int, int) {
	cursor := int64(db.Settings().GetInt(store.SettingRelabelCursor, 0))
	rows, errRows := db.RelabelCandidates(cursor, relabelBatchSize)
	if errRows != nil {
		log.Printf("[mkp] relabel candidates: %v", errRows)
		return 0, 0
	}
	if len(rows) == 0 {
		return 0, 0
	}
	decisions := make([]store.RelabelDecision, 0, len(rows))
	var lastID int64
	for _, row := range rows {
		lastID = row.LogID
		verdict := ClassifyFinal(evidenceOf(row))
		decisions = append(decisions, store.RelabelDecision{
			LogID:        row.LogID,
			Outcome:      verdict.Outcome,
			ErrorCode:    verdict.Code,
			ErrorType:    verdict.Type,
			ErrorMessage: verdict.Message,
			HTTPStatus:   verdict.HTTPStatus,
		})
	}
	changed, errApply := db.ApplyRelabel(decisions)
	if errApply != nil {
		log.Printf("[mkp] apply relabel: %v", errApply)
		return 0, len(rows)
	}
	if errCursor := db.AdvanceRelabelCursor(lastID); errCursor != nil {
		log.Printf("[mkp] advance relabel cursor: %v", errCursor)
	}
	return changed, len(rows)
}

// evidenceOf biến một hàng DB thành bộ bằng chứng cho ClassifyFinal.
//
// HostError đọc từ request_logs.host_error_message — cột BẤT BIẾN sinh ra ở v23,
// chỉ Finalize/ExpireStaleInFlight ghi và chỉ ghi một lần. Trước v23 nó đọc
// error_message, cột mà ApplyRelabel ở cuối chính hàm này GHI ĐÈ bằng câu do
// plugin sinh — vòng tròn đó là lý do tồn tại của isPluginPhrase (lọc câu ở đầu
// vào) và recentUpgradeOnly (chặn vòng cửa sổ theo một hướng). Cắt ở cột thì cả
// hai thành mã chết và đã bỏ cùng bản này: bằng chứng không còn đường nào bị kết
// luận xoá, nên gán nhãn lại bao nhiêu lần cũng đọc đúng một thứ.
func evidenceOf(row store.RelabelRow) FinalEvidence {
	ev := FinalEvidence{
		HostOutcome:        row.Outcome,
		HostStatus:         row.HTTPStatus,
		HostError:          row.HostErrorMessage,
		AnyTokensServed:    row.AnyTokensServed,
		ResponseHasContent: row.ResponseHasContent,
		HasLastAttempt:     row.HasLastAttempt,
		LastOutcome:        row.LastOutcome,
		LastStatus:         row.LastStatus,
		LastCode:           row.LastCode,
		LastMessage:        row.LastMessage,

		HadFailedAttemptBeforeServe: row.HadFailedAttemptBeforeServe,
	}
	// MÃ CLIENT NGẮT là bằng chứng, không phải kết luận — và nó là bằng chứng DUY
	// NHẤT còn lại về việc client đã ngắt.
	//
	// Cột outcome mang HAI việc: điều host báo, và kết luận của vòng gán nhãn. Khi
	// AttachUsage nâng một hàng 'canceled' có token lên
	// 'succeeded'/client_canceled_after_serve, nó ghi kết luận vào outcome và sự thật
	// "client đã ngắt" chỉ còn nằm ở error_code. Vòng gán nhãn sau đó đọc
	// HostOutcome='succeeded', không thấy dấu ngắt nào, và trả về "thành công thẳng"
	// — xoá luôn sự thật đó.
	//
	// Đo trên bản sao DB thật 2026-08-31: 9 hàng mang client_canceled_after_serve
	// với 35.439-265.980 token và 211.655-1.365.960 micro ĐÃ THU bị mất mã ở lần gán
	// lại. Trước đây lỗi bị che vì AttachUsage đóng dấu lại mỗi khi usage về muộn;
	// đó là một vòng ghi-đè-rồi-ghi-lại, không phải một phép sửa.
	//
	// Đọc mã ngắt thành HostOutcome='canceled' trả bằng chứng về đúng chỗ bậc 2 của
	// chuẩn (servedVerdict) tìm nó.
	if isClientCode(CanonicalCode(row.ErrorCode)) && ev.HostOutcome != "canceled" {
		ev.HostOutcome = "canceled"
	}
	// Mã cũ chỉ được tin khi nó KHÔNG phải một trong các nhãn "bó tay" — những
	// nhãn đó là kết luận của vòng trước, không phải bằng chứng.
	if row.ErrorCode != "" && !isFallbackCode(row.ErrorCode) && !ev.HasLastAttempt {
		ev.LastCode = CanonicalCode(row.ErrorCode)
		ev.HasLastAttempt = true
		ev.LastOutcome = row.Outcome
		ev.LastStatus = row.HTTPStatus
		ev.LastMessage = ev.HostError
	}
	return ev
}

// isFallbackCode nhận ra các mã "bó tay" — kết luận cuối của vòng phân loại
// trước, không phải bằng chứng về nguyên nhân.
func isFallbackCode(code string) bool {
	switch code {
	case CodeNoTokens, CodeUpstreamNoReply, CodeUsageMissing,
		CodeRetrySucceeded, CodeClientCanceled, CodeClientCanceledAfterServe:
		return true
	}
	return false
}
