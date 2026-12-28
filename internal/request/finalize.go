package request

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// finalInput là bằng chứng có được tại thời điểm chốt.
type finalInput struct {
	By         string
	Host       outcome.HostOutcome
	HTTPStatus int
	HostError  string
	Body       string
	// again: lần chốt này làm lại một lần chốt mà giao dịch ghi hỏng. cut là câu trả
	// lời của restartCut ở lần đầu: khách huỷ TRƯỚC lúc tắt thì chốt lại lúc đang tắt
	// vẫn là khách huỷ, không thành lỗi hệ thống.
	again, cut bool
}

// noteRestartCut là ghi chú của dòng chốt bị cắt vì tiến trình tắt giữa chừng.
const noteRestartCut = "tiến trình tắt khi request đang chạy; lỗi hệ thống nên không thu"

// noteBrokenUpstream là ghi chú của dòng chốt đứt vì nhà cung cấp mà không ai khai
// chiều vào.
const noteBrokenUpstream = "nhà cung cấp làm đứt luồng và không khai token vào; chỉ tính phần đã trả cho khách"

// flushLimit là thời gian tối đa lúc tắt plugin chờ các lượt chốt đang dở.
// Gấp đôi busy_timeout của kết nối: một lượt chốt kẹt khoá lâu hơn thế là đã
// hỏng, và giữ tiến trình máy chủ lại chờ nó không cứu được gì.
const flushLimit = 10 * time.Second

// finalize là cửa DUY NHẤT dẫn tới settle, hàm chốt một request.
//
// Ba đường tới đây: khung kết thúc của luồng, thân phản hồi đầy đủ, và lượt kết
// thúc máy chủ báo. Đường nào tới trước thì chốt hoặc hẹn chốt. Hai đường sau
// thấy cờ và lui ngay; nếu vì tranh chấp mà cả hai cùng vào tới cửa tính tiền
// thì khoá chính của bảng chốt tiền chặn đường thứ hai lại.
//
// LƯỢT ĐÃ TRẢ CHỮ CHỜ BẢN GHI CỦA MÁY CHỦ, tối đa HostWait.
//
// Khung phản hồi chỉ mang tên người gọi đã gửi, và với combo thì máy chủ còn
// viết lại tên trong khung thành tên combo. Chỉ bản ghi của máy chủ nói model
// nào đã thật sự phục vụ. Chốt trước khi bản ghi ấy tới là chốt theo tên đã
// gọi, và combo không có giá nên lượt ấy miễn phí: đo ngày 2026-09-25 có 119
// dòng chốt combo 0 đồng.
//
// Đo trên 8.456 lượt gọi thành công đã ghép trong 2 ngày: 6.497 bản ghi (77%)
// tới TRƯỚC lúc chốt, nên lượt ấy vẫn chốt ngay tại nhịp khung cuối. Phần tới
// sau có p99 là 38 mili giây, p99,9 là 67, lâu nhất 430. Một giây rộng hơn hai
// lần con số lâu nhất.
//
// Chờ trên một luồng riêng chứ không giữ hook lại: máy chủ đợi hook khung cuối
// xong mới ghi khung ấy cho trình khách, nên giữ hook là cộng thẳng thời gian
// chờ vào phản hồi.
//
// Lượt chưa trả chữ không chờ: nó hoàn nguyên, không thu gì, nên tên model
// không đổi được đồng nào.
func (e *Engine) finalize(f *flow, in finalInput) {
	if e.HostWait <= 0 {
		e.settle(f, in)
		return
	}
	f.mu.Lock()
	if f.Finalized || f.Closing {
		f.mu.Unlock()
		return
	}
	// Đúng điều kiện settle dùng để nói lượt này đã trả chữ. Đang tắt thì cũng
	// chốt ngay: tiến trình sắp dừng, không còn ai chờ được bản ghi.
	if e.closing.Load() || f.clientGotError(in) || (f.ServedChars <= 0 && !f.Usage.RealOutput() && !f.Delivered) {
		f.mu.Unlock()
		e.settle(f, in)
		return
	}
	f.Closing = true
	target, _ := f.served()
	f.mu.Unlock()

	// Đăng ký TRƯỚC khi hỏi bản ghi đã tới chưa. Bản ghi tới đúng giữa hai bước
	// thì hoặc phép hỏi thấy nó, hoặc kênh đã được đóng cho luồng chờ; không có
	// khe nào để lọt.
	ch := make(chan struct{})
	e.waiters.Store(f.RequestID, ch)
	if e.servedAttemptLinked(f.RequestID, target) {
		e.waiters.Delete(f.RequestID)
		e.settle(f, in)
		return
	}
	e.pending.Add(1)
	go func() {
		defer e.pending.Done()
		timer := time.NewTimer(e.HostWait)
		defer timer.Stop()
		select {
		case <-ch:
		case <-timer.C:
		}
		e.waiters.Delete(f.RequestID)
		e.settle(f, in)
	}()
}

// clientGotError nói trình khách chỉ nhận MÃ LỖI, không nhận được nội dung nào.
//
// Mã từ 400 trở lên một mình KHÔNG nói điều đó với một luồng. Máy chủ ghi HTTP
// 200 cùng khung đầu rồi mới đọc khung kế, nên luồng đứt giữa chừng thì khách đã
// có mọi khung trước đó kèm một khung lỗi, còn mã 500 hay 502 chỉ là kết luận nội
// bộ máy chủ báo sang đây. Đo trên CPA 8.1.2 ngày 2026-12-22: nguồn gửi bốn mẩu
// chữ rồi một khung lỗi, khách nhận HTTP 200, đủ bốn mẩu, rồi khung lỗi, trong
// khi hook nhận failed 502. Bản trước hoàn nguyên mọi lượt như vậy.
//
// Mã lỗi chỉ quyết định khi chưa khung có nội dung nào được ghi: thân lỗi không
// phải luồng, luồng hỏng trước chữ đầu tiên, hoặc máy chủ loại chính khung đầu
// tiên có nội dung sau khi hook đã thấy nó.
func (f *flow) clientGotError(in finalInput) bool {
	return in.HTTPStatus >= 400 && !f.ContentSent
}

// hostArrived đánh thức request đang chờ bản ghi thành công của nó.
func (e *Engine) hostArrived(requestID string) {
	if v, ok := e.waiters.LoadAndDelete(requestID); ok {
		if ch, isChan := v.(chan struct{}); isChan {
			close(ch)
		}
	}
}

// servedAttemptLinked nói request đã có lượt gọi thành công nào ghép về chưa; target khác rỗng
// thì phải đúng là lượt của đích ấy.
// Lỗi đọc coi như chưa: cái giá là chờ thêm, không phải chốt sai.
func (e *Engine) servedAttemptLinked(requestID, target string) bool {
	if target != "" {
		_, ok := e.servedOf(requestID, target)
		return ok
	}
	var có int
	if err := e.DB.SQL().QueryRow(`
		SELECT EXISTS(SELECT 1 FROM attempts WHERE request_id = ? AND failed = 0)`,
		requestID).Scan(&có); err != nil {
		return false
	}
	return có != 0
}

// Flush chốt ngay mọi request đang chờ bản ghi rồi đợi chúng chốt xong, tối đa
// flushLimit. Gọi lúc tắt plugin: request đang chờ mà tiến trình dừng thì bộ
// gom số liệu chết theo, và lần khởi động sau chỉ hoàn nguyên được nó.
//
// Bật cờ closing TRƯỚC khi đánh thức, để lượt chốt nào chạy từ đây biết máy
// chủ đang tắt; xem restartCut trong settle.
func (e *Engine) Flush() {
	e.closing.Store(true)
	e.waiters.Range(func(k, _ any) bool {
		if id, ok := k.(string); ok {
			e.hostArrived(id)
		}
		return true
	})
	done := make(chan struct{})
	go func() {
		e.pending.Wait()
		// Lượt mà lần chốt trước ghi hỏng đang chờ vòng SettleStale, và sẽ không có
		// vòng nào nữa.
		e.settleAgain()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(flushLimit):
		logf("tắt plugin khi còn lượt chốt chưa xong sau %s", flushLimit)
	}
}

// settle là hàm DUY NHẤT chốt một request, và là hàm duy nhất được phép gọi
// tới cửa tính tiền.
//
// Mọi thứ nằm trong MỘT giao dịch: dòng chốt tiền, phần giữ chỗ, sổ hạn mức, sổ
// ví, và hàng trạng thái request. Nửa vời ở đây là sai số vĩnh viễn.
func (e *Engine) settle(f *flow, in finalInput) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Finalized {
		return
	}

	// Lượt gọi đã phục vụ, nếu nó ghép về CHẮC CHẮN, và model của nó. Đọc
	// trước khi mở giao dịch, cùng lý do với hệ số giá bên dưới.
	comboTarget, ownCombo := f.served()
	var (
		att    servedLink
		hasAtt bool
	)
	// Combo mà không đích nào trả lời thì không lượt gọi nào được đứng tên nó.
	if !ownCombo || comboTarget != "" {
		att, hasAtt = e.servedOf(f.RequestID, comboTarget)
	}
	model, price, modelNote := e.realModel(f, att, hasAtt)
	// Chưa biết credential mà lượt đã phục vụ thì biết: lấy của nó, TRƯỚC mọi
	// thứ đọc nhà cung cấp bên dưới (quy ước token, hệ số giá, dòng chốt). Đây
	// là lưới đỡ cho combo khi hook chọn credential không về tới request gốc,
	// xem lookupByTrace; thiếu nó thì hệ số của nhà cung cấp và credential bị
	// bỏ qua, và dòng chốt không nói được lượt ấy đi qua đâu.
	servedAuth := att.In.AuthID
	if servedAuth == "" && comboTarget != "" {
		servedAuth = e.comboAuth(f.RequestID, comboTarget)
	}
	if f.SelectedAuthID == "" && servedAuth != "" {
		f.SelectedAuthID = servedAuth
		f.Provider = e.providerOf(servedAuth)
		f.AuthLabel, f.AuthBaseURL = e.authFacts(servedAuth)
	}

	ratio := tokens.RatioFor(f.SourceFormat, model)
	// Số máy chủ tự đếm ở khung mở đầu: chỉ có nghĩa với luồng đã dịch sang
	// định dạng Claude. Ghi lại để học hệ số, và tra hệ số đã học cho model.
	serverCount := int64(0)
	if tokens.OpeningIsServerCount(f.SourceFormat, f.Provider) {
		serverCount = f.Usage.OpeningInput
	}
	openingFactor, _ := tokens.OpeningFactorFor(model)
	// Lời khai của lượt gọi đã phục vụ, dựng qua đúng pipeline ấy. Nó phân xử
	// chiều vào khi khung phản hồi khai thiếu hoặc chia thiếu, và là thứ để ghi
	// độ lệch sau khi chốt. Có từ hai lượt thành công thì không biết lượt nào đã
	// trả chữ, nên bản ghi không được phân xử.
	var (
		host      tokens.Result
		hostClaim *tokens.Shape
	)
	if hasAtt {
		host, _ = e.reconcileUpstream(att.In, f.RequestID)
		if att.Unique {
			hostClaim = tokens.HostClaim(host)
		}
	}
	result := tokens.Reconcile(tokens.ReconcileInput{
		Usage:           f.Usage,
		ServedChars:     f.ServedChars,
		RequestChars:    f.RequestChars,
		RequestBytes:    f.RequestBytes,
		HasCacheControl: f.HasCacheControl,
		ImageTokens:     f.ImageTokens,
		SourceFormat:    f.SourceFormat,
		Provider:        f.Provider,
		// Tỷ lệ quy đổi ĐO ĐƯỢC từ dữ liệu của chính hệ, không còn là một hằng
		// 4,0 chung cho mọi model và mọi ngôn ngữ. Đọc từ bộ nhớ chứ không hỏi
		// cơ sở dữ liệu: đây là đường nóng của một request thật.
		Ratio:         ratio,
		OpeningFactor: openingFactor,
		Delivered:     f.Delivered,

		MeasuredInput:  f.MeasuredInput,
		MeasuredOutput: f.MeasuredOutput,

		Host: hostClaim,
	})
	if modelNote != "" {
		result.Note = tokens.JoinNote(result.Note, modelNote)
	}
	// Nối SAU Reconcile, như ghi chú về model: nó không thay con số nào, nên
	// không được hạ nguồn token xuống ước lượng.
	if f.UsageNote != "" {
		result.Note = tokens.JoinNote(result.Note, f.UsageNote)
	}
	if f.clientGotError(in) {
		result.RealOutput = false
	}
	// BỊ CẮT VÌ CHÍNH TIẾN TRÌNH ĐANG TẮT: lỗi hệ thống, không thu gì, kể cả
	// chiều vào. Máy chủ gửi cùng một nhãn "canceled" cho khách tự ngắt và cho
	// lúc chính nó dừng, nên chỉ cờ closing phân biệt được hai ca. Đo ngày
	// 2026-09-25 trên 95 lần máy chủ dừng: 122 request đang chạy được đóng lúc
	// khởi động lại với 0 đồng, còn 4 request bị thu 6.776.208 micro chỉ vì báo
	// kết thúc của chúng tới kịp trước khi plugin tắt.
	//
	// Luồng đã gửi chữ mà báo failed trong lúc tắt cũng vậy: máy chủ huỷ mọi lời gọi
	// đang mở, và lời gọi ấy có thể kết thúc bằng lỗi "context canceled" kèm mã 500
	// trước khi máy chủ kịp gọi nó là bị huỷ.
	restartCut := e.closing.Load() && (in.Host == outcome.HostCanceled ||
		(in.Host == outcome.HostFailed && f.ContentSent))
	if in.again {
		restartCut = in.cut
	}
	if restartCut {
		result.RealOutput = false
		result.Note = tokens.JoinNote(result.Note, noteRestartCut)
	}
	// Luồng đứt vì NHÀ CUNG CẤP mà không ai khai chiều vào: khách trả phần đã nhận, không
	// trả cho một con số đoán. Số đoán lấy từ độ dài thân và tính trọn theo giá thường,
	// trong khi hội thoại dài thường đọc gần hết từ đệm. Khách tự ngắt thì vẫn tính như
	// trước: request đã chạy đúng ý họ tới lúc ấy. Lượt Live cũng giữ: chiều vào của nó là
	// chữ và âm thanh khách gửi trong chính lượt ấy, đo được chứ không đoán.
	//
	// Hai ca mang nhãn failed mà không phải lỗi của nhà cung cấp: lượt máy chủ im luôn,
	// vòng dọn đóng hộ; và khách tự ngắt nhưng lỗi đọc luồng về trước nhãn canceled.
	brokenUpstream := in.Host == outcome.HostFailed && in.By != ByStale &&
		!strings.Contains(strings.ToLower(in.HostError), "context canceled")
	if brokenUpstream && f.Kind != KindLive && result.RealOutput && result.InputGuessed {
		result.DropInput(noteBrokenUpstream)
	}
	verdict := outcome.Decide(outcome.Input{
		Host:          in.Host,
		HTTPStatus:    in.HTTPStatus,
		HostError:     in.HostError,
		PluginRefusal: f.SchedulerRefusal,
		RealOutput:    result.RealOutput,
	})
	if restartCut {
		verdict = outcome.Verdict{Outcome: outcome.Failed, Code: outcome.CodePluginRestarted,
			Detail: verdict.Detail}
	}

	// Ba loại dòng chốt, và chúng nói đúng ba chuyện khác nhau:
	//   served      đã phục vụ và thành công (kết quả ok)
	//   interrupted đã trả đầu ra rồi mới đứt, VẪN tính tiền (kết quả
	//               canceled: có đầu ra thì Decide chỉ trả ok hoặc canceled)
	//   released    chưa trả được gì, hoàn nguyên phần giữ chỗ (kết quả failed)
	kind := money.KindReleased
	if result.RealOutput {
		kind = money.KindServed
		if verdict.Outcome != outcome.OK {
			kind = money.KindInterrupted
		}
	}

	// HỆ SỐ GIÁ TÍNH LẠI Ở ĐÂY, không dùng con số của cổng vào.
	//
	// Ba phạm vi hệ số nhân chồng lên nhau: nhà cung cấp và credential là giá
	// vốn, key là hợp đồng với khách. Cổng vào chỉ biết được mã key, vì lúc ấy
	// máy chủ chưa chọn credential nào. Dùng lại con số của cổng vào là lặng lẽ
	// vứt hai tầng giá vốn đi.
	//
	// Đo trên production ngày 15/09: một hệ số nhà cung cấp đặt bằng 100 mà cả
	// 1.571 dòng chốt vẫn ghi hệ số 1, kể cả hai lượt đi qua đúng nhà cung cấp
	// đó sau khi hệ số đã đặt.
	//
	// Tính TRƯỚC khi mở giao dịch: hàm này đọc qua kết nối chung, và đọc bằng
	// một kết nối khác trong lúc giao dịch ghi đang giữ khoá là đúng cách chuốc
	// lấy SQLITE_BUSY.
	multiplier := pricing.EffectiveMultiplier(e.DB, f.Provider, f.SelectedAuthID, f.KeyID)
	// Ảnh chụp đơn giá phải mang chính hệ số và bậc giá vừa dùng để tính tiền, nếu
	// không hàng chốt không dựng lại được phép tính của chính nó.
	price.Rate = price.Rate.For(result.Shape)
	snapshot := pricing.Snapshot(price, multiplier, pricing.TokenRatio{
		Input: ratio.Input, Output: ratio.Output, Source: ratio.Source,
	})
	// Tên thật đi vào hàng request thay cho tên đã giải lúc nhận; tên người gọi
	// gửi vẫn nằm nguyên ở model_requested. Tên không đổi thì không ghi gì.
	realName := ""
	if model != f.ModelResolved {
		realName = model
	}

	at := store.Now()
	err := e.DB.Tx(func(tx *sql.Tx) error {
		if _, errSettle := money.Settle(tx, e.Ledger, money.SettleInput{
			RequestID:        f.RequestID,
			AttemptKey:       money.AttemptKeyServed,
			Kind:             kind,
			KeyID:            f.KeyID,
			UserID:           f.UserID,
			Model:            model,
			AuthID:           f.SelectedAuthID,
			Provider:         f.Provider,
			Shape:            result.Shape,
			TokenSource:      string(result.Source),
			TokenNote:        result.Note,
			ServedChars:      f.ServedChars,
			Price:            price,
			Multiplier:       multiplier,
			RateSnapshot:     snapshot,
			OverflowToWallet: f.OverflowToWallet,
			SettledBy:        in.By,
			At:               at,
		}); errSettle != nil {
			return errSettle
		}

		// finalized_at đặt ĐÚNG BẰNG settled_at: hai con số này lệch nhau là
		// dấu hiệu tiền chốt sau khi log đã hiện, thứ bản trước làm suốt.
		if errStamp := stampTx(tx, f.RequestID, stampInput{
			Outcome: verdict.Outcome, Code: verdict.Code, Detail: verdict.Detail,
			HTTPStatus: in.HTTPStatus, By: in.By, At: at,
			AuthID: f.SelectedAuthID, AuthLabel: f.AuthLabel,
			AuthBaseURL: f.AuthBaseURL, AuthProvider: f.Provider,
			AuthFinal:  ownCombo,
			FirstChunk: f.FirstChunkAt, ModelResolved: realName,
		}); errStamp != nil {
			return errStamp
		}
		if ownCombo {
			if errCombo := writeCombo(tx, f.RequestID, comboTarget); errCombo != nil {
				return errCombo
			}
		}

		if serverCount > 0 {
			if _, errCount := tx.Exec(`
				INSERT INTO request_opening_counts (request_id, opening_input) VALUES (?, ?)
				ON CONFLICT(request_id) DO UPDATE SET opening_input = excluded.opening_input`,
				f.RequestID, serverCount); errCount != nil {
				return fmt.Errorf("ghi số máy chủ tự đếm: %w", errCount)
			}
		}

		if f.LogMode == logErrorOnly && verdict.Outcome == outcome.OK {
			if _, errBody := tx.Exec(
				`UPDATE request_bodies SET request_excerpt = '' WHERE request_id = ?`,
				f.RequestID); errBody != nil {
				return fmt.Errorf("bỏ bản chụp của lượt thành công: %w", errBody)
			}
		} else if f.giữNộiDung() {
			body := in.Body
			if body == "" {
				body = string(f.ResponseBuf)
			}
			if body != "" {
				if _, errBody := tx.Exec(
					`UPDATE request_bodies SET response_excerpt = ? WHERE request_id = ?`,
					cap32(body), f.RequestID); errBody != nil {
					return fmt.Errorf("ghi bản chụp phản hồi: %w", errBody)
				}
			}
		}

		// Dọn bản chụp quá hạn, mỗi lần một ít. Rải đều theo lưu lượng thay vì
		// một vòng quét riêng: không có luồng nền nào, và chi phí mỗi request
		// có trần cứng.
		if _, errPurge := tx.Exec(`
			DELETE FROM request_bodies WHERE request_id IN (
				SELECT request_id FROM request_bodies WHERE purge_after < ? LIMIT 50)`,
			at); errPurge != nil {
			return fmt.Errorf("dọn bản chụp quá hạn: %w", errPurge)
		}
		return nil
	})
	if err != nil {
		// Không đánh dấu đã chốt, và gỡ cả cờ hẹn chốt: để đường sau còn thử
		// lại, chậm nhất là vòng SettleStale kế tiếp. Hàng còn treo sẽ được đóng
		// lúc khởi động lần sau nếu không đường nào thành công.
		f.Closing = false
		in.again, in.cut = true, restartCut
		f.retry.Store(&in)
		logf("chốt request %s: %v", f.RequestID, err)
		return
	}

	// Lượt gọi đã phục vụ tới TRƯỚC lúc chốt thì phép đối chiếu lúc nó tới
	// chưa có dòng chốt nào để so. Ghi độ lệch ở đây.
	if hasAtt {
		if errDiv := e.noteDivergence(att.In, f.RequestID, att.Key, host.Shape); errDiv != nil {
			logf("ghi độ lệch của %s: %v", f.RequestID, errDiv)
		}
	}

	// REQUEST VỪA CHỐT ĐI NHẬN LƯỢT GỌI CỦA CHÍNH NÓ.
	//
	// Chạy SAU giao dịch chứ không trong nó: phép đối chiếu đọc dòng đã chốt,
	// và đọc bằng một kết nối khác trong lúc giao dịch ghi còn giữ khoá là đúng
	// cách chuốc lấy SQLITE_BUSY.
	e.claimOrphanAttempt(f.RequestID, f.KeyID, f.SelectedAuthID, at)

	// Request vừa hoàn nguyên mà đã có lượt gọi nhà cung cấp xử lý: chốt chiều
	// vào của lượt ấy. Xem settleConsumed. Bị cắt vì tiến trình tắt thì không.
	if kind == money.KindReleased && !restartCut {
		e.consumeLinked(f.RequestID, in.By)
	}
	e.settleTools(f.RequestID, in.By)

	// DỌN GÓI ĐANG CHỜ XOÁ, cũng sau giao dịch và cùng một lý do.
	//
	// Lượt chốt vừa rồi có thể đã làm cạn dòng cuối của một gói admin đã xoá,
	// và đây là chỗ biết điều đó vừa xảy ra. Lỗi CHỈ vào log: đây là việc dọn
	// nhà, không được phép làm hỏng một lượt đã chốt xong. Vòng định kỳ trong
	// core là lưới đỡ, và nó cũng là thứ bắt ca dòng cạn trên đường usage —
	// đường ấy không đi qua đây.
	if err := plans.SweepPurgedForKey(e.DB, f.KeyID); err != nil {
		logf("quét gói chờ xoá của key %s: %v", f.KeyID, err)
	}

	f.Finalized = true
	e.forget(f.RequestID)
}
