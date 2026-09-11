package plugin

import (
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ĐƯỜNG TỰ ĐỌC / TỰ ĐẾM, NỐI VÀO CỬA KẾT TOÁN DUY NHẤT.
//
// ── CÁI GÌ ĐÃ BỊ XOÁ Ở ĐÂY ───────────────────────────────────────────────────
//
// Bản trước file này là một ĐƯỜNG TIỀN THỨ HAI song song với usage.handle, và nó
// mang theo bốn lớp vá chỉ để hai đường khỏi đạp nhau:
//
//	ClaimForEstimate + ReleaseClaim   giành khoá giữa hai đường
//	truy vấn usage_records            đếm xem host đã thu chưa
//	ChargeEstimated + EstimateRefID   một khuôn ref riêng
//	SetRecoveredCost                  ghi cost riêng cho hàng tự đếm
//
// Không lớp nào chữa được gốc: gốc là "hai đường". Giờ chỉ còn MỘT cửa CHỐT TIỀN —
// billing.Settle, gọi TỪ ĐÂY và chỉ từ đây — nên bốn lớp trên biến mất cùng lúc
// chứ không phải được vá thêm.
//
// ── VÌ SAO MỘT CỬA MỘT NGƯỜI GỌI LÀ ĐỦ ──────────────────────────────────────
//
// Vấn đề cũ không phải "ai chạy trước" mà "hai bên không biết nhau". usage.handle
// đã thôi quyết tiền: nó xuống vai ghi bằng chứng per-attempt rồi dán số đã chốt
// xuống. Nên số host KHÔNG còn vào cửa, và request.complete là chỗ DUY NHẤT chốt
// tiền — không còn hai con số tranh nhau để phải phân xử bằng hạng.
//
// Hạng nguồn (estimated/body) vẫn ghi vào hàng settlement làm NHÃN chất lượng, còn
// việc chốt tiền chỉ chạy đúng một lần mỗi request (AttemptNo=0, một handleComplete).
//
// ── VÌ SAO GỌI TỪ request.complete VẪN ĐÚNG ─────────────────────────────────
//
// Gọi sau Finalize vì lúc đó kết quả đã chốt, nên câu "đã phục vụ chưa" có câu trả
// lời xác định. Số tiền chốt ở đây là số cuối; usage.handle về sau (nếu có) chỉ
// dán lại số này xuống usage_records, không đổi nó.
func settleRecoveredRow(requestID string) {
	if app == nil || requestID == "" {
		return
	}
	// ĐỌC HÀNG SAU FINALIZE, KHÔNG DÙNG BẢN ĐỌC TRƯỚC ĐÓ.
	//
	// Vế này là lỗi tiền, không phải chi tiết kỹ thuật. handleComplete gọi
	// recoverInputTokens (đọc thân, ghi token) TRƯỚC Finalize — cố ý, vì bậc phân
	// loại coi token là bằng chứng đã phục vụ. Nên tại thời điểm đó cột outcome của
	// hàng vẫn là 'in_flight'.
	//
	// recoveredShape gác token VÀO bằng `row.Outcome == "succeeded"`. Đọc hàng bằng
	// bản cũ thì vế gác đó luôn thấy 'in_flight' và bỏ TOÀN BỘ token vào — request
	// thành ra chỉ thu token ra, đúng nhóm 32 hàng đã đo trên hệ thật
	// (126.440 micro thu được so với 440.610.919 micro của 633 hàng cùng loại).
	//
	// TestNonStreamingBodyTokensChargeInputDeterministically bắt đúng ca này: nó
	// chạy response_after rồi complete, và đòi cost > 0.
	row, errRow := app.db.RequestLogs().ByRequestID(requestID)
	if errRow != nil {
		return
	}
	// KHÔNG CÒN VẾ GÁC `row.UsageSource != "body"`, và việc bỏ nó là một sửa lỗi
	// TIỀN, không phải dọn dẹp.
	//
	// Vế cũ chặn mọi hàng mà host đã ghi bất cứ thứ gì — kể cả hàng host chỉ đọc
	// được cache mà không đọc được input. Đo 2 ngày gần nhất: đường 'body' có 59
	// hàng, 56 hàng cost = 0 dù có token. Giờ cửa tự phân xử bằng hạng, nên nộp số
	// vào luôn là an toàn: hạng thấp không bao giờ đè được hạng cao.
	shape, source, ok := recoveredShape(row)
	if !ok {
		return
	}
	rec := billing.UsageRecord{
		Provider: row.Provider,
		// Host KHÔNG gửi ExecutorType xuống hàng log (cột đó không tồn tại), nên
		// đường này KHÔNG suy quy ước từ provider — nó truyền Semantics tường minh
		// lấy từ source_format ở dưới. Xem recoveredShape.

		Model:  firstNonEmpty(row.ModelServed, row.ModelRequested),
		Alias:  row.Alias,
		APIKey: row.KeyID,
		AuthID: row.UpstreamAccount,
	}
	_, errSettle := billing.Settle(app.db, billing.SettleRequest{
		RequestID: requestID,
		Source:    source,
		Shape:     shape,
		Record:    rec,
		// attempt_no = 0: con số này thuộc CẢ REQUEST, không thuộc một lượt gọi
		// upstream nào. Cửa dùng vế đó để không cộng dồn nhóm này.
		AttemptNo: 0,
	})
	if errSettle != nil {
		log.Printf("[mkp] ket toan so tu doc: %v", errSettle)
		return
	}
	// KHÔNG CÒN GUARD `!result.Applied`, và bỏ nó là một sửa lỗi hội tụ.
	//
	// Guard cũ trả về khi lần nộp này không đổi số (đã có nguồn hạng ≥ chốt trước).
	// Nhưng dán cost lên usage_records phải chạy DÙ lần này không đổi settlement: ca
	// usage-về-trước-complete, hàng usage đã tồn tại với cost=0, và chính lần Settle
	// này (dù chỉ xác nhận lại hạng) là lúc số đã sẵn để dán. Cửa vẫn là nguồn chuẩn
	// — PasteUsageSettlement đọc thẳng từ request_settlements, không từ result.
	//
	// HOST IM LẶNG: ~5% request kết thúc mà usage.handle không hề về, nên không có
	// hàng usage_records nào để dán. Sinh MỘT hàng bằng chứng attempt_no=0 từ hàng
	// log để SUM(usage_records.cost) khớp sổ cái ngay khi request kết thúc. Host về
	// sau (nếu có) đè qua MAX(attempt_no).
	if _, errSynth := app.db.RequestLogs().SynthesizeUsageRow(requestID); errSynth != nil {
		log.Printf("[mkp] sinh hang bang chung: %v", errSynth)
	}
	// DÁN TIỀN LÊN usage_records + HÀNG LOG — vế này bắt buộc, và thiếu nó là một lỗi
	// con vừa tự tạo.
	//
	// Cửa kết toán ghi vào request_settlements, nhưng MÀN HÌNH đọc request_logs.cost
	// (dashboard, trang key, log tổng) và các trang thống kê SUM usage_records.cost.
	// Bỏ dán mà không thay bằng gì thì tiền đã trừ thật trong khi mọi chỗ hiển thị
	// vẫn đọc 0, và badge "chưa thu được" hiện trên hàng đã thu đủ.
	//
	// Đo bằng test: hàng req-dbg có settlement rank=2 cost=609000 mà
	// request_logs.cost = 0. TestNonStreamingBodyTokensChargeInputDeterministically
	// bắt đúng ca này.
	if _, errPaste := app.db.RequestLogs().PasteUsageSettlement(requestID); errPaste != nil {
		log.Printf("[mkp] dan tien len usage: %v", errPaste)
	}
	// TIỀN HIỂN THỊ LẤY TỪ SỔ CÁI, KHÔNG TỪ result. Sau khi bỏ guard !Applied, một lần
	// Settle không đổi số (đã có nguồn hạng ≥ chốt trước) trả result.CostMicro = 0 —
	// dán 0 lên hàng log là xoá số đã thu đúng. request_settlements là nguồn chuẩn:
	// đọc thẳng cost đã chốt để cột hiển thị luôn bám sổ cái.
	settled, _, has, errSettled := billing.SettledCost(app.db, requestID)
	if errSettled != nil {
		log.Printf("[mkp] doc tien da chot de dan len log: %v", errSettled)
		return
	}
	if has {
		if errCost := app.db.RequestLogs().SetRecoveredCost(requestID, row.UsageSource,
			settled, settled); errCost != nil {
			log.Printf("[mkp] dan tien len hang log: %v", errCost)
		}
	}
}

// recoveredShape đưa con số plugin tự đọc/tự đếm qua CỔNG PHÂN LOẠI.
//
// ── QUY ƯỚC LẤY TỪ ĐỊNH DẠNG KHUNG, KHÔNG TỪ TÊN PROVIDER ───────────────────
//
// Đây là chỗ bản trước sai kiểu nặng nhất: nó gán cứng `SemanticsCacheSubset` cho
// mọi hàng, với lý do "recovered_input_tokens đã gộp cache". Câu đó chỉ đúng cho
// một phần khung.
//
// Sự thật đọc từ CPA source: khung tới hook là khung ĐÃ DỊCH sang định dạng
// CLIENT (executor dịch rồi mới đẩy vào channel — claude_executor_stream.go:485;
// handlers_stream.go:435 mới gọi hook), và bản dịch ĐỔI QUY ƯỚC:
//
//	claude→openai  (claude_openai_response.go:254): prompt_tokens = input+cache → GỘP
//	openai→claude  (openai_claude_response.go:420): bung lại thành cache_*_input_tokens → TÁCH
//	claude→gemini  (claude_gemini_response.go:249): total = input+output, cache riêng
//
// Nên quy ước phải đọc từ cột response_format của hàng (định dạng khung plugin đã
// thấy). Chưa có thì để ConventionUnknown — nhánh đó vẫn thu input/output trần,
// chỉ không tính cache. Đoán một quy ước ở đây là nguy cơ thu cache hai lần.
func recoveredShape(row store.RequestLog) (billing.Shape, billing.SettleSource, bool) {
	out := row.OutputTokens
	if row.RecoveredOutputTokens > out {
		out = row.RecoveredOutputTokens
	}
	in := row.RecoveredInputTokens
	if in <= 0 && out <= 0 {
		return billing.Shape{}, 0, false
	}
	// HẠNG theo NGUỒN THẬT của con số, không theo cột usage_source (cột đó là nhãn
	// hiển thị và bị vòng gán nhãn ghi đè). 'body' = đọc được usage node thật trong
	// thân; 'estimated' = suy từ độ dài.
	source := billing.SourceEstimated
	if row.UsageSource == "body" {
		source = billing.SourceBody
	}
	raw := billing.RawTokens{OutputTokens: out}
	// TOKEN VÀO CHỈ THU KHI ĐÃ PHỤC VỤ. Một lượt ngắt sớm để lại prompt lớn và một
	// khung rỗng; thu cả prompt cho nó là biến request thất bại thành khoản nợ lớn.
	//
	// Cậu đã chốt: canceled mà token > 0 thì THU ĐÚNG TỪNG ĐÓ và nhãn nói đúng là
	// lỗi. Vế dưới làm đúng thế — token RA luôn được thu (nó là bằng chứng đã phục
	// vụ), token VÀO chỉ thu khi lượt gọi kết thúc bình thường.
	if row.Outcome == "succeeded" {
		raw.InputTokens = in
		raw.CacheReadTokens = row.CacheReadTokens
		raw.CacheCreationTokens = row.CacheCreationTokens
	}
	// QUY ƯỚC Ở ĐÂY LÀ SUBSET, VÀ ĐÓ LÀ SỰ THẬT VỀ CỘT, KHÔNG PHẢI MỘT PHỎNG ĐOÁN.
	//
	// Con từng đổi vế này sang ConventionForSourceFormat(row.SourceFormat) với lập
	// luận "khung tới hook đã dịch nên quy ước theo định dạng khung". Lập luận đó
	// đúng cho việc ĐỌC thân, nhưng SAI ở đây, vì chỗ này không đọc thân — nó đọc
	// CỘT recovered_input_tokens.
	//
	// SaveRecoveredInput (request_logs_repo.go:766) đã GỘP cache vào cột đó theo
	// đúng quy ước của thân: hình dạng Anthropic thì cộng ba khoản, hình dạng OpenAI
	// thì giữ nguyên input. Sau bước gộp, thông tin "quy ước gốc là gì" KHÔNG được
	// lưu ở đâu cả — không có cột cache_separate nào trong request_logs.
	//
	// Nên với tầng giá, con số đã gộp LUÔN mang hình dạng TẬP CON: cache là một phần
	// của nó. Áp ConventionIndependent lên nó (điều SourceFormat='claude' sẽ làm) là
	// cộng cache MỘT LẦN NỮA vào con số đã gồm cache — đúng lỗi thu hai lần 147,7
	// triệu micro. Test TestRecoveredChargeCarriesCache bắt đúng ca này: thân khai
	// 4000+36000+800, cột gộp thành 40800, và quy ước tách rời cho ra token vào
	// 40800 thay vì 4000.
	return billing.Classify(raw, billing.ConventionSubset), source, true
}

// firstNonEmpty trả giá trị đầu tiên không rỗng.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
