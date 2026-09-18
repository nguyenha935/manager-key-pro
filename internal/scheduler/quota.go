package scheduler

import (
	"log"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/quota"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// SettingBỏQuaĐãCạn là khoá cài đặt của nút "bỏ qua credential nhà cung cấp
// khai đã dùng hết". MẶC ĐỊNH TẮT.
//
// Vì sao phải có nút chứ không bật sẵn: con số là của nhà cung cấp, và nó chỉ
// đúng bằng lần đọc gần nhất. Bật nó lên là để một bản chụp quyết định lưu
// lượng có đi hay không, nên đó phải là một lựa chọn người vận hành gõ ra, chứ
// không phải hành vi mặc định của hệ.
//
// Phần CPA làm không thay được việc này và ngược lại. CPA phản ứng SAU khi ăn
// 429: nó hạ cooldown cho credential rồi tự phục hồi ở mốc của nó. Nút này
// chặn TRƯỚC, bằng con số nhà cung cấp tự khai, nên nó tiết kiệm đúng cái lượt
// gọi chắc chắn sẽ bị từ chối. Hai cơ chế không trùng nhau, và cái này không
// tắt cái kia.
const SettingBỏQuaĐãCạn = "skip_exhausted_credentials"

// trầnĐãCạn là mức phần trăm coi là "nhà cung cấp khai đã dùng hết".
//
// Đúng 100, không phải 99 hay 95: nút này nói "đã dùng HẾT", và một ngưỡng
// thấp hơn là một trần ngầm mà người vận hành không đặt và không thấy. Muốn
// chặn sớm hơn thì đặt trần phần trăm trên chính ràng buộc của key, chỗ có con
// số hiện ra trên màn hình.
const trầnĐãCạn = 100

// bỏQuaĐãCạnBật đọc nút cài đặt. Thiếu hàng là chưa ai đặt, tức TẮT.
//
// Đọc một hàng theo khoá chính trên một bảng vài chục hàng, mỗi lượt chọn
// credential một lần, và chỉ với lưu lượng thật sự mang key của plugin. Đường
// này đã đọc bảng keys và bảng ràng buộc rồi, nên một hàng nữa không đổi gì.
func bỏQuaĐãCạnBật(db *store.DB) bool {
	if db == nil {
		return false
	}
	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingBỏQuaĐãCạn).Scan(&raw); err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// bỏỨngViênĐãCạn lọc danh sách ứng viên của máy chủ theo nút cài đặt.
//
// Trả về (danh sách còn lại, có bỏ ai không). KHÔNG BAO GIỜ trả về rỗng: xem
// cònChỗTheoTrần để biết vì sao mọi cửa ở nhánh này đều nghiêng về phía cho
// qua.
func bỏỨngViênĐãCạn(db *store.DB, list []Candidate) ([]Candidate, bool) {
	giữ := make([]Candidate, 0, len(list))
	for _, cand := range list {
		if cònChỗTheoTrần(db, cand.ID, trầnĐãCạn) {
			giữ = append(giữ, cand)
		}
	}
	if len(giữ) == 0 || len(giữ) == len(list) {
		return list, false
	}
	return giữ, true
}

// bỏRàngBuộcĐãCạn là cùng phép lọc, trên các ứng viên đã khớp ràng buộc.
//
// Cạn cả thì giữ nguyên chứ không trả rỗng, vì rỗng ở đường có ràng buộc là
// một lần từ chối 503 cho cả key. Một nút bật lên để tiết kiệm lượt gọi không
// được biến thành nút cắt lưu lượng.
func bỏRàngBuộcĐãCạn(db *store.DB, list []weighted) []weighted {
	giữ := make([]weighted, 0, len(list))
	for _, e := range list {
		if cònChỗTheoTrần(db, e.candidate.ID, trầnĐãCạn) {
			giữ = append(giữ, e)
		}
	}
	if len(giữ) == 0 {
		return list
	}
	return giữ
}

// quotaPercentCònChỗ nói ứng viên còn được dùng theo trần phần trăm hạn mức mà
// NHÀ CUNG CẤP công bố.
//
// Khác hẳn trần thủ công. Trần thủ công đếm phần CHÍNH key này đã tiêu qua
// CHÍNH credential này; ở đây con số là của nhà cung cấp, nên nó gồm cả phần
// tiêu qua đường khác: credential dùng chung với máy khác, hay một lượt gọi
// tay, đều nằm trong đó.
func quotaPercentCònChỗ(db *store.DB, b Binding) bool {
	if b.CapAmount <= 0 {
		// Trần không có con số là trần chưa đặt xong.
		return true
	}
	return cònChỗTheoTrần(db, b.AccountRef, float64(b.CapAmount))
}

// cònChỗTheoTrần là phép canh dùng chung của trần phần trăm trên ràng buộc và
// của nút bỏ qua credential đã cạn. Một phép canh, một chỗ sửa.
//
// BỐN CỬA CHO QUA, và cả bốn đều nghiêng về phía cho qua. Lý do: chặn oan làm
// mất lưu lượng ngay và không ai thấy vì sao, còn cho qua oan chỉ tiêu thêm
// một phần của hạn mức mà nhà cung cấp tự chặn ở đầu kia.
//
//  1. Lỗi đọc thì cho qua và để lại dấu.
//  2. Chưa có bể nào thì cho qua. Bản chụp chỉ có sau lần dò đầu, và vòng làm
//     mới chạy sau khi ràng buộc được đặt, nên phút đầu tiên luôn trống.
//  3. Bể mà nhà cung cấp KHÔNG khai con số thì bỏ qua bể đó. Đây là cửa quan
//     trọng nhất: một API im lặng mà bị đọc thành 0 phần trăm còn lại sẽ chặn
//     sạch mọi credential của nhà cung cấp ấy.
//  4. Bể đã qua mốc làm mới thì bỏ qua. Hạn mức đã về đầy, nên một con số 100
//     phần trăm của kỳ trước mà vẫn chặn là chặn oan trọn một kỳ mới.
//
// CHẶN khi BẤT KỲ bể còn hạn nào đã tới trần. Một credential có cửa sổ 5 giờ
// cạn thì không phục vụ được ngay bây giờ, dù cửa sổ tuần còn dư, và ngược lại
// cũng vậy.
//
// KHÔNG XÉT MODEL CỦA REQUEST, và đó là một giới hạn đo được chứ không phải một
// chỗ bỏ sót. Số đo trên dữ liệu thật ngày 2026-09-18: scope của bể mang giá
// trị rỗng, "primary", "secondary", "requests", "credits", "CREDIT", "3p-5h",
// "3p-weekly", "gemini-5h", "gemini-weekly". Đó là TÊN CỬA SỔ hoặc TÊN HỌ
// MODEL của từng nhà cung cấp, không phải tên model máy chủ phục vụ, nên không
// có phép ghép nào từ scope sang req.Model mà không phải đoán. Đoán ở đây là
// chặn oan hoặc cho qua oan mà không ai truy được vì sao.
//
// KHÔNG có cầu dao đếm 429 ở đây, khác 9router. Họ cần nó vì API hạn mức của
// Google báo còn quota trong khi endpoint sinh nội dung vẫn trả 429, và họ
// không có ai khác lo việc ấy. Ở đây máy chủ đã hạ cooldown cho credential trả
// 429 và gửi trạng thái ấy sang qua unavailable cùng retry_after, và
// catalog.Ready đã tôn trọng nó. Thêm một cầu dao thứ hai là để hai cơ chế
// cùng chặn một thứ, và khi chúng lệch nhau thì không ai gỡ được.
func cònChỗTheoTrần(db *store.DB, authID string, trần float64) bool {
	rows, errLoad := quota.Load(db, authID)
	if errLoad != nil {
		log.Printf("[mkp] không đọc được hạn mức của %s, bỏ qua trần: %v", authID, errLoad)
		return true
	}
	now := store.Now()
	for _, r := range rows {
		pct, có := r.PercentUsed()
		if !có {
			continue
		}
		if r.Observation.Stale(now) {
			continue
		}
		if pct >= trần {
			return false
		}
	}
	return true
}
