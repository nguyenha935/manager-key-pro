package core

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestChumRequestDongThoiKhongKetSo dựng lại đúng hình dạng sự cố ngày 14/10:
// một key bắn chùm request cùng lúc vào hồ kết nối cỡ thật.
//
// Phép kiểm này chạy với hồ cỡ bản thật, không phải hồ một kết nối của
// harness. Hồ một kết nối biến lỗi thành treo hẳn; hồ cỡ thật cho thấy điều
// khách gặp: request bị trả 503 sau đúng busy_timeout.
//
// Đo trên mã cũ, chùm 8 request × 5 vòng: 28/40 bị chặn, lượt nhận lâu nhất
// 19,7 giây. Mã đã sửa: 0/40, lâu nhất 0,36 giây.
func TestChumRequestDongThoiKhongKetSo(t *testing.T) {
	h := newHarness(t)
	h.db.SQL().SetMaxOpenConns(store.CỡHồ)
	h.db.SQL().SetMaxIdleConns(store.CỡHồ)
	h.attachCredit(1_000_000_000_000)

	const vòng, chùm = 5, 8
	// Một lượt nhận chờ tới busy_timeout là một lượt đã xếp hàng sau khoá ghi
	// suốt cả hạn chờ: đúng triệu chứng, dù nó có may mắn qua được.
	const chờTốiĐa = 5 * time.Second
	for v := 0; v < vòng; v++ {
		thân := make([][]byte, chùm)
		for i := range thân {
			id := fmt.Sprintf("chum-%d-%d", v, i)
			thân[i] = mustJSON(t, map[string]any{
				"RequestID": id, "TraceID": "trace-" + id, "SourceFormat": "claude",
				"Model": testModel, "RequestedModel": testModel,
				"Body": []byte(`{"messages":[]}`),
				"Metadata": map[string]any{
					"mkp.key_id": h.keyID, "mkp.user_id": h.userID,
					"request_path": "/v1/messages",
				},
			})
		}
		var (
			wg      sync.WaitGroup
			mu      sync.Mutex
			chặn    int
			lâuNhất time.Duration
		)
		for _, payload := range thân {
			wg.Add(1)
			go func(payload []byte) {
				defer wg.Done()
				bắtĐầu := time.Now()
				raw, err := h.engine.Admit(payload)
				đãChờ := time.Since(bắtĐầu)
				mu.Lock()
				defer mu.Unlock()
				lâuNhất = max(lâuNhất, đãChờ)
				if err != nil || đãChặn(raw) {
					chặn++
				}
			}(payload)
		}
		wg.Wait()
		if chặn > 0 || lâuNhất >= chờTốiĐa {
			t.Fatalf("vòng %d: %d/%d request bị chặn, lượt nhận lâu nhất %s; muốn 0 bị chặn và mọi lượt dưới %s",
				v+1, chặn, chùm, lâuNhất.Round(time.Millisecond), chờTốiĐa)
		}
	}
}
