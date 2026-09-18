package core

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// usageCóThờiLượng gửi một bản ghi mức dùng kèm mốc bắt đầu và THỜI LƯỢNG.
//
// Hai con số ấy là thứ đường nhận-lúc-chốt dùng để nhận ra lượt của mình:
// cộng lại ra đúng lúc lượt gọi kết thúc, và lúc ấy lệch trung bình 85 mili
// giây so với lúc request chốt.
func (h *harness) usageCóThờiLượng(authID string, batDau, thoiLuongMs int64) {
	h.t.Helper()
	rec := map[string]any{
		"Provider": "claude", "Model": testModel, "APIKey": h.keyID,
		"AuthID": authID, "ExecutorType": "ClaudeExecutor", "Failed": false,
		"RequestedAt": fmt.Sprintf("%d", batDau),
		"Latency":     thoiLuongMs * 1_000_000,
		"TTFT":        1_000 * 1_000_000,
		"Detail": map[string]any{
			"InputTokens": int64(1000), "OutputTokens": int64(200),
			"TotalTokens": int64(1200),
		},
	}
	if _, err := h.engine.Usage(mustJSON(h.t, rec)); err != nil {
		h.t.Fatalf("bản ghi mức dùng: %v", err)
	}
}

func (h *harness) chủCủaLượtGần() (string, string) {
	h.t.Helper()
	var req, cách string
	if err := h.db.SQL().QueryRow(
		`SELECT COALESCE(request_id, ''), COALESCE(match_method, '')
		   FROM attempts ORDER BY id DESC LIMIT 1`).Scan(&req, &cách); err != nil {
		h.t.Fatalf("đọc lượt gọi gần nhất: %v", err)
	}
	return req, cách
}

// HAI REQUEST CHẠY SONG SONG: lượt gọi phải về đúng request CHỐT TRƯỚC, đi hết
// đường thật từ cổng vào tới lúc chốt.
//
// Đây là phép kiểm nối dây: nó hỏi rằng đường chốt THẬT SỰ gọi tới bước nhận
// lượt. Bỏ lời gọi ấy đi thì mọi phép kiểm đơn vị vẫn xanh, vì chúng gọi thẳng
// vào hàm nhận.
//
// Cảnh dựng lại từ máy thật: bốn request cùng key, cùng credential, mở cách
// nhau vài giây, chạy song song hơn tám mươi giây và kết thúc không theo thứ tự
// mở. Lượt gọi bị gán cho request mở sớm nhất vẫn đang chạy, nên màn hình hiện
// một lượt thành công trên một request chưa xong, còn request đã xong thì trống.
func TestHaiRequestSongSongLuotVeDungRequestChotTruoc(t *testing.T) {
	h := newHarness(t)
	credit, tokenTotal := int64(10_000_000_000), int64(1_000_000_000)
	h.attach(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &credit},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &tokenTotal},
	)
	const authID = "claude:oauth:abc"

	// Request mở TRƯỚC, và nó sẽ còn chạy khi lượt gọi kia kết thúc.
	h.admit("r-som", true, `{}`)
	h.picked("r-som", authID)
	// Request mở SAU, và chính nó sắp chốt.
	h.admit("r-sau", true, `{}`)
	h.picked("r-sau", authID)

	// Bản ghi mức dùng tới lúc CẢ HAI còn đang chạy: mơ hồ, nên phải để mồ côi.
	batDau := store.Now() - 1_000
	h.usageCóThờiLượng(authID, batDau, 900)
	if chủ, cách := h.chủCủaLượtGần(); chủ != "" {
		t.Fatalf("lượt ghép ngay vào %q bằng %q: hai request cùng chờ thì phải"+
			" để mồ côi", chủ, cách)
	}

	// r-sau chốt. Nó phải nhận đúng lượt ấy.
	h.chunk("r-sau", 0, frameStart(1000, 0))
	h.chunk("r-sau", 1, frameText("chào Cậu"))
	h.chunk("r-sau", 2, frameDelta(200))
	h.chunk("r-sau", 3, frameStop)

	chủ, cách := h.chủCủaLượtGần()
	if chủ != "r-sau" {
		t.Fatalf("lượt về tay %q, muốn r-sau: request vừa chốt phải nhận đúng"+
			" lượt của chính nó", chủ)
	}
	if cách != "finalize_latency" {
		t.Errorf("cách ghép ghi %q, muốn finalize_latency", cách)
	}

	// Và r-som, vẫn đang chạy, KHÔNG được có lượt thành công nào.
	var soLuot int
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM attempts WHERE request_id = 'r-som'`).Scan(&soLuot); err != nil {
		t.Fatal(err)
	}
	if soLuot != 0 {
		t.Errorf("request đang chạy có %d lượt gọi, muốn 0", soLuot)
	}
}
