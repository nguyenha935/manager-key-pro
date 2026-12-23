package request

import (
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// StaleAfter là khoảng máy chủ im lặng với một request chat mà sau đó
// SettleStale chốt nó.
//
// Một giờ, rộng hơn nhiều so với một luồng dài thật: mốc tính từ hook CUỐI
// CÙNG tìm tới request, không tính từ lúc mở, nên một luồng đang chảy chữ
// thì mỗi khung đều đặt lại mốc.
const StaleAfter = time.Hour

// noteStale là lý do ghi vào dòng chốt của request do SettleStale chốt.
const noteStale = "máy chủ không báo kết thúc request trong một giờ, plugin tự chốt theo số liệu đã gom"

// SettleStale chốt những request chat và lượt đếm mà máy chủ đã im lặng quá idle, và chốt lại
// mọi request mà lần chốt trước ghi hỏng.
//
// CHỐT LẠI thì không chờ idle và không kể loại: số liệu đã có đủ, chỉ thiếu lần
// ghi. Embeddings, Rerank, Decision và Live chỉ gọi cửa chốt đúng một lần, nên
// trước đây một lần SQLITE_BUSY ở đó giữ phần giữ chỗ của khách tới lúc khởi động
// lại, rồi hoàn nguyên một lượt đã phục vụ. Lượt đếm token cũng ghi lại ở đây.
//
// VÌ SAO CẦN. Request chat chỉ được chốt khi một hook của máy chủ tới: khung
// cuối, thân phản hồi, hoặc lượt kết thúc. Ngày 2026-11-13 plugin nghẽn mười
// một phút (14:08–14:19). Máy chủ ghi 589 lời gọi hook bị huỷ, và mười hai
// request đã trả chữ không có dòng log chốt nào, cũng không bao giờ chốt: hook
// đưa chúng tới settle đã không tới. Một request khác (00:54) thì
// có chạy tới settle, nhưng giao dịch gặp SQLITE_BUSY. settle gỡ cờ để "đường
// sau còn thử lại", mà cả ba đường đều đã đi qua rồi. Cả mười ba treo tới lần
// khởi động sau, giữ nguyên phần giữ chỗ hạn mức của khách.
//
// VÌ SAO KHÔNG GIẪM LÊN CỬA CHỐT như hai vòng quét đã bỏ (xem CloseOrphans).
// Vòng cũ đóng phần giữ chỗ BẰNG SQL, bên ngoài cửa chốt, nên hoàn trước khi
// cửa chốt kịp trừ. Hàm này không tự đụng tới tiền: nó gọi chính settle, dưới
// khoá của flow, với cờ Finalized. Một hook tới cùng lúc thì một trong hai
// thấy cờ và lui. Nó bỏ qua flow đang hẹn chốt (goroutine của finalize sẽ chốt
// trong HostWait), và chỉ xét IM LẶNG với chat và lượt đếm. Embeddings, Live và Decision do
// chính plugin phục vụ từ đầu tới cuối, và đường của chúng luôn gọi FinishEmbed,
// FinishLive hoặc FinishDecide khi thoát.
//
// Chốt THEO SỐ LIỆU ĐÃ GOM, như khi máy chủ báo lượt thất bại: đã trả chữ thì
// tính phần đã trả, chưa trả gì thì hoàn nguyên. Khác với CloseOrphans: hàm
// ấy chạy lúc khởi động, khi bộ gom số liệu đã chết theo tiến trình cũ.
//
// Dòng chốt của công cụ còn thiếu (xem settleTools) cũng được chốt nốt ở đây.
//
// Trả về số request đã chốt.
func (e *Engine) SettleStale(now int64, idle time.Duration) int {
	e.settleTools("", ByStale)
	cutoff := now - idle.Milliseconds()
	return e.settleAgain() + e.settleEach(func(f *flow) func() {
		if f.retry.Load() != nil || f.countRetry.Load() != nil || f.lastSeen.Load() > cutoff {
			return nil
		}
		switch f.Kind {
		case KindChat:
		case KindCount:
			return func() {
				v := outcome.Decide(outcome.Input{Host: outcome.HostFailed, HostError: noteStale})
				e.closeCount(f, countResult{stamp: stampInput{Outcome: v.Outcome, Code: v.Code, Detail: v.Detail,
					By: ByStale, At: now}})
			}
		default:
			return nil
		}
		return func() {
			e.settle(f, finalInput{By: ByStale, Host: outcome.HostFailed, HostError: noteStale})
		}
	})
}

// settleAgain chốt lại những request mà lần chốt trước ghi hỏng, bằng đúng số liệu
// của lần ấy.
func (e *Engine) settleAgain() int {
	return e.settleEach(func(f *flow) func() {
		if in := f.retry.Load(); in != nil {
			return func() { e.settle(f, *in) }
		}
		if r := f.countRetry.Load(); r != nil {
			return func() { e.closeCount(f, *r) }
		}
		return nil
	})
}

// settleEach chạy phép chốt mà chọn trả về cho từng request, nil là bỏ qua, và trả
// số request đã chốt.
func (e *Engine) settleEach(chọn func(*flow) func()) int {
	settled := 0
	e.flows.Range(func(_, v any) bool {
		f, ok := v.(*flow)
		if !ok {
			return true
		}
		chốt := chọn(f)
		if chốt == nil {
			return true
		}
		f.mu.Lock()
		skip := f.Finalized || f.Closing
		f.mu.Unlock()
		if skip {
			return true
		}
		chốt()
		f.mu.Lock()
		if f.Finalized {
			settled++
		}
		f.mu.Unlock()
		return true
	})
	return settled
}
