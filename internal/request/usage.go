package request

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// matchWindow là biên độ thời gian cho phép khi ghép một bản ghi mức dùng về
// đúng request. Hai giây: đủ rộng để chịu lệch đồng hồ giữa lúc máy chủ mở lượt
// gọi và lúc plugin mở hàng request, đủ hẹp để không vơ nhầm request kế tiếp
// của cùng một key.
const matchWindow int64 = 2000

// lateSlack là khoảng usage được phép tới SAU khi request đã chốt mà vẫn được
// ghép. Nửa giây, không hơn: đo trên dữ liệu thật, một usage tới hai giây sau
// mốc chốt thuộc về request KẾ TIẾP trên cùng credential, và cửa sổ hai giây
// đã gán nó nhầm cho request vừa xong — 13 trên 133 lượt đối chiếu sai vì thế.
const lateSlack = 500

// Lý do một lượt gọi mồ côi, ghi vào attempt_links để đếm được.
const (
	// orphanNoCandidate: không request nào của key đang mở trong cửa sổ.
	orphanNoCandidate = "no_candidate"
	// orphanAmbiguous: từ hai ứng viên trở lên, và không manh mối nào tách
	// được chúng. Không đoán.
	orphanAmbiguous = "ambiguous"
	// orphanUnknownTrace: bản ghi mang mã request gốc mà không hàng request nào
	// của key ấy có mã đó, tức lượt gọi không đi qua cổng nhận của plugin.
	// Không lùi về phép đoán: đoán ở đây chỉ có thể gán nhầm.
	orphanUnknownTrace = "trace_unknown"
)

// matchTraceID là match_method của lượt ghép theo mã request gốc: phép ghép
// DUY NHẤT được coi là chắc chắn, nên nó là điều kiện để lấy tên model và tổng
// token của lượt gọi ấy vào dòng chốt. Xem settle.
const matchTraceID = "trace_id"

// matchResult là kết quả một phép ghép, kèm bằng chứng để đếm lại được.
type matchResult struct {
	RequestID string
	Method    string
	// Candidates là số ứng viên của nhánh đã quyết định.
	Candidates int
	// Reason nói vì sao mồ côi, rỗng khi đã ghép.
	Reason string
}

// lateLookback là giới hạn dưới của mốc mở request khi nhận ngược lượt gọi tới
// sau lúc chốt. Chỉ để truy vấn đi qua chỉ mục (key_id, started_at): độ trễ từ
// lúc request mở tới lúc máy chủ gọi lên nhà cung cấp đo được lớn nhất 59.783
// mili giây, mười phút rộng gấp mười lần.
const lateLookback int64 = 10 * 60 * 1000

// divergenceFloor là ngưỡng dưới của độ lệch đáng ghi, tính bằng micro. Dưới
// ngưỡng này thì lệch chỉ là chuyện làm tròn.
const divergenceFloor int64 = 1000

// KeyNgoàiMKP là nhãn ghi vào attempts.key_id thay cho key của một lượt gọi
// không đi qua key MKP. Không mã key MKP nào trùng được nó: mã key luôn mang
// tiền tố k_ hoặc key_.
const KeyNgoàiMKP = "not-mkp-key"

// Usage chạy ở hook usage.handle. Máy chủ gửi MỘT bản ghi cho mỗi lượt nó gọi
// nhà cung cấp, qua một hàng đợi riêng. Bản ghi không mang mã request của
// plugin; từ v7.3.17 nó mang mã request HTTP gốc, xem matchTrace.
//
// Đây là đường BẰNG CHỨNG, không phải đường tiền. Nó làm bốn việc:
//
//	ghi lại lượt gọi để người vận hành soi được chuỗi lượt
//	đối chiếu với dòng đã chốt và ghi độ lệch, KHÔNG sửa tiền
//	chốt riêng một lượt KHÁC đã trả chữ rồi bị ngắt
//	chốt riêng công cụ chạy trong lượt gọi bằng một model khác, xem saveTool
//
// Hai việc cuối là chỗ duy nhất nó đụng tới tiền. Với lượt khác, nó chỉ đụng khi
// lượt đó khác hẳn lượt đã phục vụ: khác credential, có kết quả thật, và bị
// đánh dấu hỏng.
func (e *Engine) Usage(payload []byte) ([]byte, error) {
	var in UsagePayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return noChange, nil
	}
	if in.APIKey == "" {
		return noChange, nil
	}
	// Combo của chính plugin mà chưa model nào được gọi, như lượt đếm token: CPA báo một "lượt gọi"
	// mang tên plugin này, trong khi không nhà cung cấp nào được gọi.
	if in.Provider == selfProvider && in.AuthID == "" {
		return noChange, nil
	}
	// KEY KHÔNG PHẢI CỦA MKP THÌ KHÔNG LƯU NGUYÊN VĂN.
	//
	// Máy chủ gửi bản ghi cho MỌI lượt gọi, kể cả lượt xác thực bằng key gốc
	// khai trong config.yaml của máy chủ, và khi ấy APIKey chính là chuỗi key
	// bí mật. Bản trước ghi nó nguyên văn vào attempts.key_id: đo ngày
	// 2026-10-15, 51 lượt trong 30 ngày mang đúng một key gốc, không lượt nào
	// thuộc request của MKP. Lượt vẫn được ghi, vì tab Credential đếm lượt thành
	// công và hỏng của từng credential từ mọi lượt gọi; chỉ key bị thay bằng nhãn.
	if !e.làKeyMKP(in.APIKey) {
		in.APIKey = KeyNgoàiMKP
	}

	requestedAt := parseTime(in.RequestedAt)
	kq := e.match(in, requestedAt)
	attemptKey := fmt.Sprintf("%s@%d", in.AuthID, requestedAt)

	attemptID, mới, err := e.writeAttempt(in, kq.RequestID, attemptKey, requestedAt, kq.Method)
	if err != nil {
		logf("ghi lượt gọi: %v", err)
		return noChange, nil
	}
	if !mới {
		thêm, đổiVai, errTool := e.saveTool(attemptID, in, kq)
		if errTool != nil {
			logf("bản ghi thứ hai của lượt gọi %d: %v", attemptID, errTool)
		}
		if thêm {
			if đổiVai {
				e.hostArrived(kq.RequestID)
				if err := e.reconcileAttempt(in, kq.RequestID, attemptKey, requestedAt); err != nil {
					logf("đối chiếu lượt gọi %s: %v", kq.RequestID, err)
				}
			}
			if kq.RequestID != "" {
				e.settleTools(kq.RequestID, "usage")
			}
			return noChange, nil
		}
	}
	// Máy chủ phát lại một bản ghi đã có thì bằng chứng cũ giữ nguyên.
	if mới {
		// Bản ghi có mã request gốc mà không ghép được thì không đi nhận ngược
		// bằng mốc thời gian: mã ấy đã nói lượt này không thuộc request nào.
		if kq.RequestID == "" && !in.Failed && in.TraceID == "" {
			if muộn, ok := e.claimLate(attemptID, in, requestedAt); ok {
				kq = muộn
			}
		}
		e.writeLink(attemptID, in, kq, kq.RequestID != "" && e.đãChốt(kq.RequestID))
		e.writeTrace(attemptID, in)
	}
	if kq.RequestID != "" && !in.Failed && !e.discarded(kq.RequestID, in) {
		// Request có thể đang chờ chính bản ghi này để chốt. Báo SAU khi hàng
		// lượt gọi đã ghi, để phép chốt đọc lại là thấy.
		e.hostArrived(kq.RequestID)
	}
	if kq.RequestID == "" {
		// Lượt mồ côi. Vẫn giữ lại làm bằng chứng, nhưng không có gì để đối
		// chiếu và không có gì để tính.
		return noChange, nil
	}

	if err := e.reconcileAttempt(in, kq.RequestID, attemptKey, requestedAt); err != nil {
		logf("đối chiếu lượt gọi %s: %v", kq.RequestID, err)
	}
	return noChange, nil
}

// làKeyMKP nói chuỗi máy chủ gửi có phải mã một key của MKP không. Đọc qua kết
// nối chung, ngoài mọi giao dịch. Lỗi đọc thì coi như không phải: cái giá là
// một lượt gọi không ghép được về request của nó, còn coi nhầm là phải thì có
// thể lưu nguyên văn một key bí mật.
func (e *Engine) làKeyMKP(id string) bool {
	var có int
	if err := e.DB.SQL().QueryRow(`SELECT EXISTS(SELECT 1 FROM keys WHERE id = ?)`, id).Scan(&có); err != nil {
		logf("tra key của lượt gọi: %v", err)
		return false
	}
	return có != 0
}

// match ghép một bản ghi mức dùng về đúng request.
//
// Ba manh mối, theo thứ tự chắc chắn giảm dần: cùng key, mốc thời gian nằm
// trong biên độ, và credential trùng với credential request đã chọn. Cột
// match_method ghi lại đã ghép bằng cách nào, để chỗ nào ghép nhầm thì soi ra
// được.
//
// MỐC MỞ KHÔNG NÓI ĐƯỢC GÌ, nên ở đây không đoán bằng nó nữa.
//
// Giữa lúc request mở và lúc máy chủ gọi lên nhà cung cấp có một độ trễ, và độ
// trễ ấy không nhỏ: đo trên 10.689 cặp, trung bình 3.458 mili giây, lớn nhất
// 59.783. Đã thử hai cách xếp candidate theo mốc mở và CẢ HAI ĐỀU SAI: "lúc mở
// gần nhất" trỏ sang request mở sau, còn "thứ tự tới" trỏ sang request mở sớm
// nhất còn đang chạy, trong khi các luồng dài kết thúc không theo thứ tự mở.
//
// Tín hiệu đúng nằm trong chính báo cáo — requested_at cộng latency_ms là lúc
// lượt gọi kết thúc, lệch trung bình 85 mili giây so với lúc request chốt —
// nhưng nó chỉ dùng được LÚC CHỐT. Xem claimOrphanAttempt.
//
// Ở đây vì thế chỉ nhận khi CHẮC CHẮN: đúng một candidate cùng credential chưa
// được phục vụ. Từ hai trở lên thì để lượt ấy mồ côi, và lúc request chốt nó
// tự nhận lượt của mình.
//
// MỘT REQUEST CHỈ ĐƯỢC PHỤC VỤ MỘT LẦN, và luật ấy là manh mối thứ tư. Nó
// cũng chính là thứ đẩy hàng đợi đi khi xếp theo thứ tự tới: một request treo
// nuốt nhiều nhất MỘT lượt rồi bị loại, chứ không nuốt hết.
//
// Bản trước xếp candidate theo khoảng cách thời gian rồi trả về candidate ĐẦU
// TIÊN có credential trùng. Nhiều request của cùng một key chạy song song mà
// cùng chọn một credential thì MỌI báo cáo đều ghép vào dòng gần nhất. Đo trên
// dữ liệu thật: 225 request có từ hai lượt THÀNH CÔNG trở lên, cả 225 đều trên
// cùng một credential, và chúng là lời gọi thật chứ không phải báo cáo trùng vì
// mỗi lượt có latency riêng, ví dụ 56.012 với 5.951 và 26.443 mili giây trên
// cùng một dòng. Hệ quả đối xứng: dòng nhận thêm báo hai ba lượt, dòng bị lấy
// báo không lượt nào. Máy chủ không gửi định danh request trong bản ghi mức
// dùng nên không ghép chính xác được, nhưng luật trên loại thẳng được candidate
// đã có lượt thành công trên chính credential ấy.
//
// Luật chỉ áp cho báo cáo THÀNH CÔNG. Một request hỏng nhiều credential rồi mới
// được phục vụ là chuyện thường, nên nhiều báo cáo hỏng trên một request là
// đúng, không phải dấu hiệu ghép sai.
//
// Mọi manh mối trên chỉ là đường lùi cho bản ghi KHÔNG mang mã request gốc.
// Có mã thì matchTrace quyết định, xem đó.
func (e *Engine) match(in UsagePayload, requestedAt int64) matchResult {
	if in.TraceID != "" {
		if kq, ok := e.matchTrace(in); ok {
			return kq
		}
	}
	rows, err := e.DB.SQL().Query(`
		SELECT request_id, selected_auth_id, model_resolved
		  FROM requests
		 WHERE key_id = ? AND kind = 'chat'
		   AND started_at <= ?
		   AND (finalized_at IS NULL OR finalized_at >= ?)
		 ORDER BY ABS(started_at - ?) LIMIT 8`,
		in.APIKey, requestedAt+matchWindow, requestedAt-lateSlack, requestedAt)
	if err != nil {
		logf("tìm request cho lượt gọi: %v", err)
		return matchResult{}
	}
	// Đọc HẾT rồi đóng con trỏ trước khi hỏi tiếp. Hỏi đãCóLượtThànhCông trong
	// lúc con trỏ còn mở là một lượt ghép chiếm hai kết nối của hồ cùng lúc, và
	// khi hồ đang tắc vì chờ khoá ghi thì nó giữ một kết nối để chờ kết nối kia.
	type ứngViên struct{ id, authID, model string }
	var ds []ứngViên
	for rows.Next() {
		var c ứngViên
		if err := rows.Scan(&c.id, &c.authID, &c.model); err != nil {
			continue
		}
		ds = append(ds, c)
	}
	if err := rows.Close(); err != nil {
		logf("đóng danh sách request cho lượt gọi: %v", err)
	}

	var (
		seen       int
		byModel    string
		candidates []string
		// hỏng là mọi candidate cùng credential của một báo cáo HỎNG.
		hỏng []string
		// hợpLệ là mọi candidate cùng credential CHƯA được phục vụ. Nhiều hơn
		// một là mơ hồ, và ở đây không có cách nào phân biệt chúng.
		hợpLệ []string
		// đãPhụcVụ là candidate trùng credential nhưng ĐÃ có lượt thành công
		// trên credential ấy. Giữ lại để nếu mọi candidate đều như vậy thì vẫn
		// ghép được, nhưng ghi bằng một tên khác để đếm ra được.
		đãPhụcVụ []string
	)
	for _, c := range ds {
		id, authID, model := c.id, c.authID, c.model
		seen++
		if in.AuthID != "" && authID == in.AuthID {
			if in.Failed {
				// Lượt HỎNG không kết thúc cùng lúc request chốt, nên đường
				// nhận-lúc-chốt không áp được. Giữ đúng cách cũ: request gần
				// mốc nhất, nhưng đếm số candidate để biết lượt nào phải đoán.
				hỏng = append(hỏng, id)
				continue
			}
			if !e.đãCóLượtThànhCông(id, in.AuthID) {
				hợpLệ = append(hợpLệ, id)
				continue
			}
			đãPhụcVụ = append(đãPhụcVụ, id)
			continue
		}
		candidates = append(candidates, id)
		if byModel == "" && (in.Model == "" || tokens.SameModel(model, in.Model)) {
			byModel = id
		}
	}
	if len(hỏng) > 0 {
		return matchResult{RequestID: hỏng[0], Method: "auth_id", Candidates: len(hỏng)}
	}
	if len(hợpLệ) == 1 {
		return matchResult{RequestID: hợpLệ[0], Method: "auth_id", Candidates: 1}
	}
	if len(hợpLệ) > 1 {
		// MƠ HỒ: để mồ côi. Lúc request chốt nó tự nhận lượt của mình bằng mốc
		// kết thúc, chính xác hơn mọi phỏng đoán ở đây tới hai bậc; tới sau lúc
		// chốt thì claimLate nhận ngược bằng đúng mốc ấy.
		return matchResult{Candidates: len(hợpLệ), Reason: orphanAmbiguous}
	}
	if byModel != "" {
		return matchResult{RequestID: byModel, Method: "time_model", Candidates: len(candidates)}
	}
	// Tên model KHÔNG khớp, nhưng chỉ có đúng một request của key này trong cửa
	// sổ thời gian. Nhận, và ghi rõ đã ghép bằng đường yếu hơn.
	//
	// Tên lệch là chuyện thường chứ không phải dấu hiệu ghép sai: khách gọi
	// "claude-fable-5" còn máy chủ giải ra "claude-fable-5-1", và phép cắt hậu
	// tố không quy hai tên đó về một vì chúng là hai phiên bản khác nhau thật.
	// Từ chối ghép ở đây thì bằng chứng biến mất khỏi màn hình, mà tiền thì
	// không sai đi đâu cả: đường này chỉ ghi bằng chứng.
	if len(candidates) == 1 {
		return matchResult{RequestID: candidates[0], Method: "time_only", Candidates: 1}
	}
	// Mọi candidate trùng credential đều đã được phục vụ. Còn hai khả năng, và
	// ta không phân biệt được chúng từ payload: máy chủ báo lại một lượt cũ,
	// hoặc request thật của báo cáo này chưa kịp mở hàng. Ghép vào candidate
	// gần nhất như bản trước, nhưng ghi tên khác để đếm được bao nhiêu lượt còn
	// phải đoán, và để một bản sau có định danh request thật thì con số ấy phải
	// về không.
	if len(đãPhụcVụ) > 0 {
		return matchResult{RequestID: đãPhụcVụ[0], Method: "auth_id_guessed", Candidates: len(đãPhụcVụ)}
	}
	if seen == 0 {
		return matchResult{Reason: orphanNoCandidate}
	}
	return matchResult{Candidates: len(candidates), Reason: orphanAmbiguous}
}

// matchTrace ghép bản ghi về hàng request có CÙNG mã request gốc.
//
// Đây là phép ghép chính xác mà mọi manh mối của match chỉ xấp xỉ: đo ngày
// 2026-09-25 trên 3 ngày lượt gọi, các đường đoán đã ghép chéo giữa request
// song song cùng key và credential, ví dụ request gọi glm-5.3-flash nhận lượt
// gọi hy4 của request bên cạnh. Mọi lượt gọi của một request, kể cả khi combo
// hay máy chủ đổi credential, mang cùng một mã, nên chúng về cùng một hàng.
//
// MÃ CHỈ DUY NHẤT TRONG MỘT ĐỜI TIẾN TRÌNH. Ở máy chủ v7.3.7 mã là tám ký tự
// hex ngẫu nhiên (7 ngày, 16.845 hàng, không trùng), nhưng v7.3.17 dùng bộ
// đếm bắt đầu lại từ 00000001 mỗi lần khởi động: đo ngày 2026-09-25, từ lúc
// nâng lên tới 18:22 đã có 132 mã trùng trên 375 hàng qua năm lần khởi động.
// Plugin khởi động cùng tiến trình máy chủ, nên hàng mở từ lúc ấy (Epoch) là
// hàng của đúng bộ đếm đang chạy. Không có vế này thì mọi mã thấp đều gặp
// hàng cũ cùng key và thành mơ hồ.
//
// Trả ok=false CHỈ khi đọc lỗi, để match lùi về đường cũ thay vì bỏ bằng
// chứng. Không hàng nào có mã thì là mồ côi có lý do, không lùi.
func (e *Engine) matchTrace(in UsagePayload) (matchResult, bool) {
	rows, err := e.DB.SQL().Query(`
		SELECT request_id FROM requests
		 WHERE trace_id = ? AND key_id = ? AND kind = 'chat' AND started_at >= ? LIMIT 2`,
		in.TraceID, in.APIKey, e.Epoch)
	if err != nil {
		logf("tìm request theo mã gốc %s: %v", in.TraceID, err)
		return matchResult{}, false
	}
	var ids []string
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan == nil {
			ids = append(ids, id)
		}
	}
	errRows := rows.Err()
	rows.Close()
	if errRows != nil {
		logf("duyệt request theo mã gốc %s: %v", in.TraceID, errRows)
		return matchResult{}, false
	}
	switch len(ids) {
	case 0:
		return matchResult{Reason: orphanUnknownTrace}, true
	case 1:
		return matchResult{RequestID: ids[0], Method: matchTraceID, Candidates: 1}, true
	}
	return matchResult{Candidates: len(ids), Reason: orphanAmbiguous}, true
}

// writeTrace ghi hai trường máy chủ v7.3.17 gửi kèm bản ghi. Bản ghi của máy
// chủ cũ không có gì để ghi. Lỗi chỉ vào log: đây là bằng chứng.
func (e *Engine) writeTrace(attemptID int64, in UsagePayload) {
	if in.TraceID == "" && in.ResponseModel == "" {
		return
	}
	if _, err := e.DB.SQL().Exec(`
		INSERT INTO attempt_traces (attempt_id, trace_id, response_model)
		VALUES (?,?,?) ON CONFLICT (attempt_id) DO NOTHING`,
		attemptID, in.TraceID, in.ResponseModel); err != nil {
		logf("ghi mã gốc của lượt %d: %v", attemptID, err)
	}
}

// đãChốt nói request đã chốt chưa. Lỗi đọc coi như chưa: cờ này chỉ là bằng
// chứng.
func (e *Engine) đãChốt(requestID string) bool {
	var chốt int
	if err := e.DB.SQL().QueryRow(
		`SELECT finalized_at IS NOT NULL FROM requests WHERE request_id = ?`, requestID).
		Scan(&chốt); err != nil {
		return false
	}
	return chốt != 0
}

// đãCóLượtThànhCông nói request này đã có lượt gọi thành công nào trên credential
// ấy chưa. Một request chỉ được phục vụ một lần, nên có rồi là báo cáo mới KHÔNG
// thuộc về nó.
func (e *Engine) đãCóLượtThànhCông(requestID, authID string) bool {
	var có int
	err := e.DB.SQL().QueryRow(`
		SELECT EXISTS(SELECT 1 FROM attempts
		               WHERE request_id = ? AND auth_id = ? AND failed = 0)`,
		requestID, authID).Scan(&có)
	if err != nil {
		// Lỗi đọc thì cứ ghép như bản trước: mất một manh mối còn hơn mất cả
		// bằng chứng.
		logf("hỏi lượt thành công của %s: %v", requestID, err)
		return false
	}
	return có != 0
}

// writeAttempt ghi hàng lượt gọi, và trả mã hàng cùng cờ "vừa ghi mới". Máy
// chủ phát lại cùng một bản ghi là chuyện thường; lúc ấy cờ là false và mã là
// của hàng đã có.
func (e *Engine) writeAttempt(in UsagePayload, requestID, attemptKey string,
	requestedAt int64, method string) (int64, bool, error) {
	failed := 0
	if in.Failed {
		failed = 1
	}
	var reqID any
	if requestID != "" {
		reqID = requestID
	}
	res, err := e.DB.SQL().Exec(`
		INSERT INTO attempts (request_id, attempt_key, key_id, auth_id, provider,
			executor_type, model, alias, failed, failure_status, failure_body,
			input, output, reasoning, cached, cache_read, cache_creation, total,
			requested_at, latency_ms, ttft_ms, match_method, received_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (key_id, auth_id, requested_at) DO NOTHING`,
		reqID, attemptKey, in.APIKey, in.AuthID, in.Provider,
		in.ExecutorType, in.Model, in.Alias, failed, in.Failure.StatusCode,
		cap2k(in.Failure.Body),
		in.Detail.InputTokens, in.Detail.OutputTokens, in.Detail.ReasoningTokens,
		in.Detail.CachedTokens, in.Detail.CacheReadTokens, in.Detail.CacheCreationTokens,
		in.Detail.TotalTokens,
		requestedAt, in.Latency/1_000_000, in.TTFT/1_000_000, method, store.Now())
	if err != nil {
		return 0, false, fmt.Errorf("ghi hàng lượt gọi: %w", err)
	}
	n, _ := res.RowsAffected()
	var id int64
	if errID := e.DB.SQL().QueryRow(`
		SELECT id FROM attempts WHERE key_id = ? AND auth_id = ? AND requested_at = ?`,
		in.APIKey, in.AuthID, requestedAt).Scan(&id); errID != nil {
		return 0, false, fmt.Errorf("đọc mã hàng lượt gọi: %w", errID)
	}
	return id, n > 0, nil
}

// writeLink ghi bằng chứng ghép của một lượt gọi vừa tới. Lỗi chỉ được ghi
// log: đây là bằng chứng, không được làm hỏng đường ghi lượt gọi.
func (e *Engine) writeLink(attemptID int64, in UsagePayload, kq matchResult, late bool) {
	muộn := 0
	if late {
		muộn = 1
	}
	if _, err := e.DB.SQL().Exec(`
		INSERT INTO attempt_links (attempt_id, session_id, parent_session_id,
			candidates, orphan_reason, late, updated_at)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT (attempt_id) DO UPDATE SET
			candidates = excluded.candidates, orphan_reason = excluded.orphan_reason,
			late = excluded.late, updated_at = excluded.updated_at`,
		attemptID, in.SessionID, in.ParentSessionID, kq.Candidates, kq.Reason,
		muộn, store.Now()); err != nil {
		logf("ghi bằng chứng ghép của lượt %d: %v", attemptID, err)
	}
}

// markLink đổi trạng thái ghép của một lượt gọi đã có, giữ nguyên định danh
// phiên đã ghi. Hàng ghi trước khi có bảng này thì được thêm mới.
func (e *Engine) markLink(attemptID int64, candidates int, reason string) {
	if _, err := e.DB.SQL().Exec(`
		INSERT INTO attempt_links (attempt_id, candidates, orphan_reason, updated_at)
		VALUES (?,?,?,?)
		ON CONFLICT (attempt_id) DO UPDATE SET
			candidates = excluded.candidates, orphan_reason = excluded.orphan_reason,
			updated_at = excluded.updated_at`,
		attemptID, candidates, reason, store.Now()); err != nil {
		logf("ghi bằng chứng ghép của lượt %d: %v", attemptID, err)
	}
}

// claimWindow là biên độ cho phép khi một request vừa chốt đi nhận lượt gọi mồ
// côi của chính nó.
//
// Đo trên 123 cặp đã ghép đúng: |requested_at + latency_ms - finalized_at| lệch
// trung bình 85 mili giây, lớn nhất 235. Trần hai giây rộng gấp tám lần con số
// lớn nhất ấy, đủ chỗ cho một lần chốt chậm mà vẫn không với sang lượt của
// request khác.
const claimWindow int64 = 2000

// orphanSQL tìm lượt gọi mồ côi của một cặp key và credential kết thúc quanh một mốc.
//
// Lượt mồ côi MANG mã gốc thì đã được mã ấy nói là không thuộc request nào của
// plugin, nên không nhận nó bằng mốc thời gian.
const orphanSQL = `
	SELECT id FROM attempts
	 WHERE request_id IS NULL AND key_id = ? AND auth_id = ?
	   AND failed = 0 AND latency_ms > 0
	   AND ABS(requested_at + latency_ms - ?) <= ?
	   AND NOT EXISTS (SELECT 1 FROM attempt_traces t
	                    WHERE t.attempt_id = attempts.id AND t.trace_id <> '')`

// claimOrphanAttempt cho một request vừa chốt đi nhận lượt gọi của chính nó.
//
// ĐÂY LÀ ĐƯỜNG GHÉP CHÍNH XÁC, và nó chỉ chạy được ở đây. Lúc báo cáo mức dùng
// tới, request còn đang chạy nên không có gì để đối chiếu: first_chunk_at chưa
// được ghi, finalized_at chưa có, và mốc mở thì không nói được gì vì độ trễ tới
// lúc gọi lên nhà cung cấp trung bình 3.458 mili giây. Nhưng ngay lúc chốt thì
// có: lượt gọi tự khai nó bắt đầu lúc nào và chạy bao lâu, nên cộng lại ra đúng
// lúc nó kết thúc, và lúc ấy lệch trung bình 85 mili giây so với lúc request
// chốt.
//
// Chỉ nhận lượt MỒ CÔI. Một lượt đã ghép cho request khác không bị giật lại:
// nếu phép ghép kia sai thì nó sai từ đường khác, và giật qua giật lại giữa hai
// request là cách chắc chắn nhất để không ai tin được con số nào.
//
// CHỈ NHẬN KHI ĐÚNG MỘT ỨNG VIÊN, và chỉ lượt THÀNH CÔNG. Bản trước lấy lượt
// gần mốc chốt nhất mà không hỏi còn ứng viên nào khác. Đo ngày 2026-09-25 trên
// 4.110 lần nhận: 329 lần có một lượt khác gần mốc chốt hơn lượt đã nhận, tức
// ghép chéo giữa các request song song trên cùng key và credential; ước lượng
// 195 lần ngay lúc chốt đã có từ hai lượt mồ côi trong cửa sổ. Mơ hồ thì để mồ
// côi và ghi rõ số ứng viên. Cả 4.110 lần đều là lượt thành công của request
// thành công: mốc kết thúc của một lượt HỎNG không gắn với lúc request chốt.
func (e *Engine) claimOrphanAttempt(requestID, keyID, authID string, at int64) {
	if e.DB == nil || keyID == "" || authID == "" || at <= 0 {
		return
	}
	ids, err := e.attemptIDs(orphanSQL, keyID, authID, at, claimWindow)
	if err != nil {
		logf("tìm lượt gọi mồ côi của %s: %v", requestID, err)
		return
	}
	if len(ids) == 0 {
		return
	}
	if len(ids) > 1 {
		for _, id := range ids {
			e.markLink(id, len(ids), orphanAmbiguous)
		}
		return
	}
	id := ids[0]
	in, attemptKey, err := e.loadAttempt(id)
	if err != nil {
		logf("đọc lượt gọi mồ côi %d của %s: %v", id, requestID, err)
		return
	}

	res, errUp := e.DB.SQL().Exec(`
		UPDATE attempts SET request_id = ?, match_method = 'finalize_latency'
		 WHERE id = ? AND request_id IS NULL`, requestID, id)
	if errUp != nil {
		logf("nhận lượt gọi %d về %s: %v", id, requestID, errUp)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		// Đường nhận ngược đã nhận nó trước một nhịp.
		return
	}
	e.markLink(id, 1, "")

	// Đối chiếu như đường thường. Bản ghi dựng lại từ chính hàng vừa nhận, vì
	// bản gốc đã đi qua từ lúc báo cáo tới; reconcileAttempt tự dựng hình dạng
	// token từ nó.
	if errRec := e.reconcileAttempt(in, requestID, attemptKey, 0); errRec != nil {
		logf("đối chiếu lượt gọi vừa nhận %s: %v", requestID, errRec)
	}
}

// loadAttempt dựng lại bản ghi mức dùng từ một hàng lượt gọi đã lưu, cho các
// đường đối chiếu chạy SAU lúc bản ghi gốc đã đi qua. Detail là struct ẩn danh
// của UsagePayload nên không khai riêng được một biến cùng kiểu.
func (e *Engine) loadAttempt(id int64) (UsagePayload, string, error) {
	var (
		in         UsagePayload
		attemptKey string
		failed     int
	)
	err := e.DB.SQL().QueryRow(`
		SELECT attempt_key, failed, key_id, auth_id, COALESCE(model, ''), COALESCE(alias, ''),
		       COALESCE(provider, ''),
		       COALESCE(input, 0), COALESCE(output, 0), COALESCE(reasoning, 0),
		       COALESCE(cached, 0), COALESCE(cache_read, 0), COALESCE(cache_creation, 0),
		       COALESCE(total, 0)
		  FROM attempts WHERE id = ?`, id).
		Scan(&attemptKey, &failed, &in.APIKey, &in.AuthID, &in.Model, &in.Alias, &in.Provider,
			&in.Detail.InputTokens, &in.Detail.OutputTokens, &in.Detail.ReasoningTokens,
			&in.Detail.CachedTokens, &in.Detail.CacheReadTokens,
			&in.Detail.CacheCreationTokens, &in.Detail.TotalTokens)
	in.Failed = failed != 0
	return in, attemptKey, err
}

// claimLate là chiều NGƯỢC của claimOrphanAttempt: request đã chốt TRƯỚC khi
// bản ghi của nó tới, nên lúc chốt không có gì để nhận, còn lúc bản ghi tới
// thì match chỉ thấy các request cùng credential mở gần nhau và để mồ côi.
//
// Đo ngày 2026-09-25 trên 796 lượt thành công mồ côi: 592 lượt có đúng một
// request chốt khớp mốc kết thúc mà chưa có lượt thành công nào, và bản ghi tới
// SAU lúc chốt. 95 lượt nữa tới trước lúc chốt nhưng câu INSERT commit sau phép
// nhận lúc chốt, vì cả hai tranh một khoá ghi. Chạy ngay sau INSERT nên hai
// phía khép kín: bên nào tới sau cũng thấy bên kia.
//
// Cùng luật với claimOrphanAttempt: đúng một ứng viên thì nhận, từ hai trở lên
// thì trả lý do mơ hồ kèm số ứng viên. Trả false khi không có ứng viên nào, để
// lý do của match giữ nguyên.
func (e *Engine) claimLate(attemptID int64, in UsagePayload, requestedAt int64) (matchResult, bool) {
	latency := in.Latency / 1_000_000
	if in.AuthID == "" || latency <= 0 || requestedAt <= 0 {
		return matchResult{}, false
	}
	end := requestedAt + latency
	rows, err := e.DB.SQL().Query(`
		SELECT r.request_id FROM requests r
		 WHERE r.key_id = ? AND r.kind = 'chat'
		   AND r.started_at BETWEEN ? AND ?
		   AND r.selected_auth_id = ?
		   AND r.finalized_at BETWEEN ? AND ?
		   AND NOT EXISTS (SELECT 1 FROM attempts a
		                    WHERE a.request_id = r.request_id
		                      AND a.auth_id = ? AND a.failed = 0)`,
		in.APIKey, requestedAt-lateLookback, requestedAt+matchWindow, in.AuthID,
		end-claimWindow, end+claimWindow, in.AuthID)
	if err != nil {
		logf("tìm request đã chốt cho lượt gọi %d: %v", attemptID, err)
		return matchResult{}, false
	}
	var ids []string
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan == nil {
			ids = append(ids, id)
		}
	}
	errRows := rows.Err()
	rows.Close()
	if errRows != nil {
		logf("duyệt request đã chốt cho lượt gọi %d: %v", attemptID, errRows)
		return matchResult{}, false
	}

	switch len(ids) {
	case 0:
		return matchResult{}, false
	case 1:
		res, errUp := e.DB.SQL().Exec(`
			UPDATE attempts SET request_id = ?, match_method = 'late_latency'
			 WHERE id = ? AND request_id IS NULL`, ids[0], attemptID)
		if errUp != nil {
			logf("nhận ngược lượt gọi %d về %s: %v", attemptID, ids[0], errUp)
			return matchResult{}, false
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return matchResult{}, false
		}
		return matchResult{RequestID: ids[0], Method: "late_latency", Candidates: 1}, true
	}
	return matchResult{Candidates: len(ids), Reason: orphanAmbiguous}, true
}

// attemptIDs chạy một câu hỏi trả cột id của attempts và đóng con trỏ trước
// khi trả, để bên gọi ghi tiếp mà không giữ một con trỏ đọc đang mở.
func (e *Engine) attemptIDs(query string, args ...any) ([]int64, error) {
	rows, err := e.DB.SQL().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if errScan := rows.Scan(&id); errScan != nil {
			return nil, errScan
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// reconcileAttempt quyết định làm gì với một lượt gọi đã ghép được.
func (e *Engine) reconcileAttempt(in UsagePayload, requestID, attemptKey string, requestedAt int64) error {
	result, ratio := e.reconcileUpstream(in, requestID)
	shape, realOutput := result.Shape, result.RealOutput

	if !in.Failed {
		// Đích combo đã bị bỏ: khách không nhận gì từ nó, nên nó không trả tiền và cũng không có
		// gì để so với dòng chốt.
		if e.discarded(requestID, in) {
			return nil
		}
		// Lượt thành công mà request đã HOÀN NGUYÊN: nhà cung cấp đã xử lý nó
		// nhưng không chữ nào tới người dùng. Xem settleConsumed.
		if e.servedKind(requestID) == money.KindReleased && declaredInput(in) > 0 {
			return e.settleConsumed(in, requestID, result, ratio, "usage")
		}
		// Còn lại là chính lượt đã phục vụ, hoặc rất gần nó. Chỉ đối chiếu và
		// ghi độ lệch, TUYỆT ĐỐI không đụng tiền.
		return e.noteDivergence(in, requestID, attemptKey, shape)
	}
	if !realOutput {
		// Hỏng và không trả được chữ nào: chỉ là bằng chứng.
		return nil
	}

	// Hỏng NHƯNG đã trả chữ. Nếu đây là một lượt KHÁC lượt đã phục vụ thì
	// người dùng đã nhận chữ từ nó và nhà cung cấp đã tính tiền, nên hệ này
	// cũng phải tính. Cùng credential thì nó chính là lượt đã chốt rồi.
	//
	// Combo do chính plugin chạy thì không có lượt thứ hai nào như vậy: nó chỉ đổi đích khi
	// khách chưa nhận byte nào.
	if _, own := e.servedCombo(requestID); own {
		return e.noteDivergence(in, requestID, attemptKey, shape)
	}
	var selected string
	if err := e.DB.SQL().QueryRow(
		`SELECT selected_auth_id FROM requests WHERE request_id = ?`, requestID).
		Scan(&selected); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("đọc credential đã chọn: %w", err)
	}
	if in.AuthID == "" || in.AuthID == selected {
		return e.noteDivergence(in, requestID, attemptKey, shape)
	}

	key, user, overflow, err := e.ownerOf(requestID)
	if err != nil {
		return err
	}
	model := attemptModel(in)
	resolved, provider, multiplier, errPrice := e.attemptPrice(in, model, key)
	if errPrice != nil {
		return errPrice
	}

	return e.DB.Tx(func(tx *sql.Tx) error {
		_, err := money.Settle(tx, e.Ledger, money.SettleInput{
			RequestID:  requestID,
			AttemptKey: attemptKey,
			Kind:       money.KindInterrupted,
			KeyID:      key, UserID: user,
			Model: model, AuthID: in.AuthID, Provider: provider,
			Shape: shape, TokenSource: string(result.Source), TokenNote: result.Note,
			Price: resolved, Multiplier: multiplier,
			TokenRatio: pricing.TokenRatio{
				Input: ratio.Input, Output: ratio.Output, Source: ratio.Source,
			},
			OverflowToWallet: overflow,
			SettledBy:        "usage",
		})
		return err
	})
}

// attemptPrice là giá và hệ số cho dòng chốt của một lượt gọi, qua ĐÚNG hai cửa
// mà đường nhận request và đường chốt lúc kết thúc dùng: ResolveForBilling cho
// đơn giá và settleProvider cho tên tra hệ số.
//
// Bản trước tra bằng Resolve, nên model chưa có giá trả lỗi và lượt ấy không
// được chốt gì, trong khi đường nhận request phục vụ nó miễn phí và vẫn trừ
// token, lượt của gói.
func (e *Engine) attemptPrice(in UsagePayload, model, keyID string) (pricing.Resolved, string, float64, error) {
	resolved, err := pricing.ResolveForBilling(e.DB, model)
	if err != nil {
		return pricing.Resolved{}, "", 0, fmt.Errorf("tra giá %s cho lượt gọi: %w", model, err)
	}
	provider := e.settleProvider(in.AuthID, in.Provider)
	return resolved, provider, pricing.EffectiveMultiplier(e.DB, provider, in.AuthID, keyID), nil
}

// noteConsumed là ghi chú hằng của dòng consumed_no_output, để đếm được.
const noteConsumed = "nhà cung cấp đã xử lý lượt gọi nhưng không chữ nào tới người dùng; chỉ thu chiều vào theo lời khai"

// settleConsumed chốt CHIỀU VÀO của một lượt gọi mà nhà cung cấp đã xử lý
// nhưng không chữ nào tới người dùng.
//
// Chính sách đã chốt ngày 2026-09-25: có lượt gọi THÀNH CÔNG và host khai token
// vào thì thu chiều vào, kể cả phần đệm, theo đúng lời khai; phần ra không thu.
// Upstream từ chối (lượt gọi hỏng, host khai 0 token) vẫn hoàn nguyên như cũ,
// vì nhà cung cấp không xử lý gì và người dùng không nhận gì. Đo lúc thêm: trên
// 1.328 dòng hoàn nguyên, 1.089 dòng chỉ có lượt gọi hỏng với 0 token, 244 dòng
// không có lượt gọi nào, và 20 dòng có lượt gọi thành công, 19 trong đó host
// khai token (ví dụ 122.464 token vào cho một request thật).
//
// Dòng hoàn nguyên giữ nguyên: nó đã trả phần giữ chỗ. Dòng này là dòng thứ
// hai, khoá AttemptKeyConsumed, và trừ thẳng như dòng của lượt bị ngắt.
func (e *Engine) settleConsumed(in UsagePayload, requestID string, result tokens.Result,
	ratio tokens.Ratios, by string) error {
	shape := inputOnly(result.Shape)
	if shape.Total <= 0 {
		return nil
	}
	key, user, overflow, err := e.ownerOf(requestID)
	if err != nil {
		return err
	}
	model := attemptModel(in)
	resolved, provider, multiplier, errPrice := e.attemptPrice(in, model, key)
	if errPrice != nil {
		return errPrice
	}
	note := noteConsumed
	if result.Note != "" {
		note += "; " + result.Note
	}
	return e.DB.Tx(func(tx *sql.Tx) error {
		_, err := money.Settle(tx, e.Ledger, money.SettleInput{
			RequestID:  requestID,
			AttemptKey: money.AttemptKeyConsumed,
			Kind:       money.KindConsumedNoOutput,
			KeyID:      key, UserID: user,
			Model: model, AuthID: in.AuthID, Provider: provider,
			Shape: shape, TokenSource: string(result.Source), TokenNote: note,
			Price: resolved, Multiplier: multiplier,
			TokenRatio: pricing.TokenRatio{
				Input: ratio.Input, Output: ratio.Output, Source: ratio.Source,
			},
			OverflowToWallet: overflow,
			SettledBy:        by,
		})
		return err
	})
}

// inputOnly bỏ mọi khoản không phải chiều vào.
func inputOnly(s tokens.Shape) tokens.Shape {
	s.Output, s.Reasoning, s.Unclassified = 0, 0, 0
	s.Total = s.UncachedInput + s.CacheRead + s.CacheWrite
	return s
}

// consumeLinked chạy khi một request vừa HOÀN NGUYÊN, lúc chốt hoặc lúc khởi
// động: nếu nó đã có lượt gọi thành công mà host khai token vào thì chốt chiều
// vào của lượt ấy. Lượt tới sau lúc này thì reconcileAttempt tự lo.
func (e *Engine) consumeLinked(requestID, by string) {
	ids, err := e.attemptIDs(`
		SELECT id FROM attempts
		 WHERE request_id = ? AND failed = 0 AND `+attemptHasInput+`
		 ORDER BY id`, requestID)
	if err != nil {
		logf("tìm lượt gọi đã xử lý của %s: %v", requestID, err)
		return
	}
	for _, id := range ids {
		in, _, err := e.loadAttempt(id)
		if err != nil {
			logf("đọc lượt gọi %d của %s: %v", id, requestID, err)
			return
		}
		if e.discarded(requestID, in) {
			continue
		}
		result, ratio := e.reconcileUpstream(in, requestID)
		if err := e.settleConsumed(in, requestID, result, ratio, by); err != nil {
			logf("chốt chiều vào đã xử lý của %s: %v", requestID, err)
		}
		return
	}
}

// servedKind đọc loại của dòng chốt chính của request, rỗng khi chưa chốt.
func (e *Engine) servedKind(requestID string) string {
	var kind string
	_ = e.DB.SQL().QueryRow(`
		SELECT kind FROM settlements WHERE request_id = ? AND attempt_key = ?`,
		requestID, money.AttemptKeyServed).Scan(&kind)
	return kind
}

// declaredInput là tổng token vào host khai trong bản ghi, kể cả phần đệm.
func declaredInput(in UsagePayload) int64 {
	read, _ := cacheReadOf(in)
	return in.Detail.InputTokens + read + in.Detail.CacheCreationTokens
}

// cacheReadOf là số token đọc từ đệm trong bản ghi của máy chủ, và cho biết cột
// CachedTokens có thật sự nói về phần đọc hay không.
//
// Lượt Claude chỉ GHI đệm, tức lượt đầu của mọi hội thoại, thì máy chủ chép phần ghi
// sang CachedTokens. Đọc nó thành phần đọc là đếm hai lần, tổng không còn khớp và cả
// bản ghi bị bỏ. Đo trên bản chạy thật ngày 2026-12-23: 1.487 trên 1.487 lượt như vậy
// có CachedTokens bằng đúng CacheCreationTokens.
func cacheReadOf(in UsagePayload) (read int64, cached bool) {
	d := in.Detail
	if d.CacheReadTokens == 0 && d.CachedTokens == d.CacheCreationTokens {
		return 0, false
	}
	return max64(d.CacheReadTokens, d.CachedTokens), d.CachedTokens > 0
}

// noteDivergence ghi độ lệch giữa lời khai của máy chủ và con số đã chốt.
//
// Chỉ GHI, không sửa. Con số đã chốt là con số đã thu, và sửa nó sau khi người
// vận hành đã nhìn thấy là đúng thứ bản này sinh ra để chấm dứt.
func (e *Engine) noteDivergence(in UsagePayload, requestID, attemptKey string, shape tokens.Shape) error {
	var rateJSON string
	var multiplier float64
	var cost int64
	err := e.DB.SQL().QueryRow(`
		SELECT rate_json, multiplier, cost_micro FROM settlements
		 WHERE request_id = ? AND attempt_key = ?`, requestID, money.AttemptKeyServed).
		Scan(&rateJSON, &multiplier, &cost)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("đọc dòng đã chốt: %w", err)
	}
	rate, ok := pricing.ParseSnapshot(rateJSON)
	if !ok {
		return nil
	}

	claimed := pricing.Cost(shape, rate, multiplier)
	diff := claimed - cost
	if diff < 0 {
		diff = -diff
	}
	// Dưới ngưỡng thì im lặng: lệch nhỏ là chuyện làm tròn, và một cột đầy số
	// vụn thì không ai đọc.
	if diff < divergenceFloor && (cost == 0 || diff*100 < cost) {
		return nil
	}
	// Đóng dấu theo ĐÚNG LƯỢT, không theo credential. Thiếu attempt_key thì một
	// request gọi cùng credential nhiều lần bị đóng CÙNG MỘT con số lệch lên mọi
	// hàng: đo được 46 nhóm, 102 hàng, trong đó có cặp một hàng 38.001 token và
	// hàng kia 99.916 token cùng mang một con số.
	if _, err := e.DB.SQL().Exec(`
		UPDATE attempts SET divergence_micro = ?
		 WHERE request_id = ? AND attempt_key = ?`, diff, requestID, attemptKey); err != nil {
		return fmt.Errorf("ghi độ lệch: %w", err)
	}
	return nil
}

// ownerOf đọc key, chủ key, và cờ cho phép tính tiếp vào ví của một request.
func (e *Engine) ownerOf(requestID string) (keyID, userID string, overflow bool, err error) {
	if err = e.DB.SQL().QueryRow(
		`SELECT key_id, user_id FROM requests WHERE request_id = ?`, requestID).
		Scan(&keyID, &userID); err != nil {
		return "", "", false, fmt.Errorf("đọc chủ request %s: %w", requestID, err)
	}
	key, errKey := keys.ByID(e.DB, keyID)
	if errKey != nil {
		return keyID, userID, false, nil
	}
	return keyID, userID, key.OverflowToWallet, nil
}

// reconcileUpstream dựng hình dạng token từ lời khai của máy chủ, qua ĐÚNG
// tokens.Reconcile mà đường phản hồi dùng: cùng phép chọn quy ước, cùng trọng
// tài theo tổng, cùng phép kiểm chéo và cùng đường bù khi thiếu lời khai.
//
// Bản trước gọi thẳng Classify, tức một pipeline thứ hai không có trọng tài và
// không có phép bù nào, trên chính đường chốt tiền của lượt hỏng mà đã trả
// chữ. Ba công thức nằm ở ba nơi là thứ từng làm cùng một request cho hai con
// số lệch nhau tới mười tám triệu token. Và trước nữa, một bản dựng Usage mà
// không đặt hai cờ quy ước đã bỏ sạch phần đệm cùng phần suy luận: đo trên
// 1.444 lượt ghép được, 58.619.146 trong 180.759.093 token, tức 32,43 phần
// trăm.
//
// Bản ghi này là SỐ THÔ của upstream, chưa qua translator, nên quy ước đi theo
// nhà cung cấp chứ không theo định dạng trình khách: xem
// tokens.ConventionOfUpstream. Và là nhà cung cấp GHI TRONG CHÍNH BẢN GHI, không
// phải cột auth_provider của request: cột ấy là credential được chọn đầu tiên,
// còn khi lượt đầu hỏng thì bản ghi thành công đến từ credential khác. Đo ngày
// 2026-09-25: có lượt gọi mang nhà cung cấp khác dòng request, và khác cả NHÓM
// quy ước (request ghi claude, lượt phục vụ là một cổng trung gian), tức đọc theo
// request là cộng phần đệm hai lần. Cột provider có mặt ở mọi lượt gọi.
//
// Thước về thân request đọc từ dòng request. Số ký tự đã phục vụ thì KHÔNG
// truyền: nó thuộc luồng đã chốt, không thuộc riêng lượt gọi này, nên phép
// kiểm chéo chiều ra không có thước ở đây. Không đọc được dòng request thì các
// thước bằng 0 và Reconcile chỉ còn phân loại lời khai, đúng như trước.
func (e *Engine) reconcileUpstream(in UsagePayload, requestID string) (tokens.Result, tokens.Ratios) {
	var (
		format, model                   string
		reqChars, reqBytes, imageTokens int64
		hasCacheControl                 bool
	)
	if requestID != "" {
		_ = e.DB.SQL().QueryRow(`
			SELECT r.source_format, r.model_resolved, r.request_chars, r.request_bytes,
			       r.has_cache_control, COALESCE(a.image_tokens, 0)
			  FROM requests r LEFT JOIN request_attachments a ON a.request_id = r.request_id
			 WHERE r.request_id = ?`, requestID).
			Scan(&format, &model, &reqChars, &reqBytes, &hasCacheControl, &imageTokens)
	}
	ratio := tokens.RatioFor(format, model)
	return tokens.Reconcile(tokens.ReconcileInput{
		Usage:           usageOf(in),
		RequestChars:    reqChars,
		RequestBytes:    reqBytes,
		HasCacheControl: hasCacheControl,
		ImageTokens:     imageTokens,
		SourceFormat:    format,
		Provider:        in.Provider,
		Upstream:        true,
		Ratio:           ratio,
	}), ratio
}

// usageOf chép bản ghi của máy chủ sang bộ số gom được.
//
// Hai cờ suy từ TÊN TRƯỜNG máy chủ đã điền, không từ phép so số: máy chủ giữ
// riêng ba cột cho ba tên trường của ba lối khai, nên một cột khác 0 là bằng
// chứng nhà cung cấp dùng đúng lối ấy. Chúng chỉ lên tiếng khi nhà cung cấp lạ.
func usageOf(in UsagePayload) tokens.Usage {
	d := in.Detail
	cacheRead, cached := cacheReadOf(in)
	return tokens.Usage{
		Input: d.InputTokens, Output: d.OutputTokens, Reasoning: d.ReasoningTokens,
		CacheRead: cacheRead, CacheWrite: d.CacheCreationTokens, Total: d.TotalTokens,
		HaveInput:   d.InputTokens > 0 || cacheRead > 0 || d.CacheCreationTokens > 0,
		HaveOutput:  d.OutputTokens > 0,
		SawSeparate: d.CacheReadTokens > 0 || d.CacheCreationTokens > 0,
		SawSubset:   cached,
	}
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// parseTime đọc mốc thời gian máy chủ gửi dưới dạng chuỗi RFC3339.
func parseTime(raw string) int64 {
	if raw == "" {
		return store.Now()
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || t.IsZero() {
		return store.Now()
	}
	return t.UnixMilli()
}
