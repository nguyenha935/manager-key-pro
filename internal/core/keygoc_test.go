package core

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// TestLuotGoiKeyGocKhongLuuNguyenVan: máy chủ gửi bản ghi cho cả lượt xác thực
// bằng key gốc khai trong config.yaml, và khi ấy APIKey là chính chuỗi key bí
// mật. Lượt vẫn phải được ghi (tab Credential đếm lượt theo credential từ mọi
// lượt gọi), nhưng chuỗi key không được nằm ở bất kỳ cột nào của bảng.
func TestLuotGoiKeyGocKhongLuuNguyenVan(t *testing.T) {
	h := newHarness(t)
	const keyGoc = "sk-key-goc-cua-may-chu-0123456789"
	if _, err := h.engine.Usage(mustJSON(t, map[string]any{
		"Provider": "claude", "Model": testModel, "APIKey": keyGoc,
		"AuthID": "claude:apikey:goc", "ExecutorType": "ClaudeExecutor",
		"RequestedAt": "2026-10-15T01:00:00Z",
		"Detail":      map[string]any{"InputTokens": 10, "OutputTokens": 5, "TotalTokens": 15},
	})); err != nil {
		t.Fatalf("bản ghi mức dùng: %v", err)
	}

	var keyID string
	if err := h.db.SQL().QueryRow(`SELECT key_id FROM attempts WHERE auth_id = ?`,
		"claude:apikey:goc").Scan(&keyID); err != nil {
		t.Fatalf("lượt gọi của key gốc phải vẫn được ghi: %v", err)
	}
	if keyID != request.KeyNgoàiMKP {
		t.Fatalf("attempts.key_id = %q, muốn nhãn %q", keyID, request.KeyNgoàiMKP)
	}
	if n := demChuoiTrongDB(t, h, keyGoc); n != 0 {
		t.Fatalf("chuỗi key gốc còn nằm ở %d ô trong cơ sở dữ liệu, muốn 0", n)
	}
}

// TestLuotGoiKeyMKPVanGhiMaKey: lượt gọi của key MKP vẫn ghi đúng mã key, vì
// phép ghép lượt gọi về request so đúng cột ấy.
func TestLuotGoiKeyMKPVanGhiMaKey(t *testing.T) {
	h := newHarness(t)
	h.usage("claude:apikey:mkp", false, 10, 5, "2026-10-15T01:00:00Z")
	var keyID string
	if err := h.db.SQL().QueryRow(`SELECT key_id FROM attempts WHERE auth_id = ?`,
		"claude:apikey:mkp").Scan(&keyID); err != nil {
		t.Fatalf("đọc lượt gọi: %v", err)
	}
	if keyID != h.keyID {
		t.Fatalf("attempts.key_id = %q, muốn mã key MKP %q", keyID, h.keyID)
	}
}

// demChuoiTrongDB đếm số ô chữ trong mọi bảng có chứa chuỗi s.
func demChuoiTrongDB(t *testing.T, h *harness, s string) int {
	t.Helper()
	rows, err := h.db.SQL().Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatalf("liệt kê bảng: %v", err)
	}
	var bang []string
	for rows.Next() {
		var ten string
		if err := rows.Scan(&ten); err != nil {
			t.Fatalf("đọc tên bảng: %v", err)
		}
		bang = append(bang, ten)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("đóng danh sách bảng: %v", err)
	}
	tong := 0
	for _, ten := range bang {
		cot, err := h.db.SQL().Query(`SELECT name, type FROM pragma_table_info(?)`, ten)
		if err != nil {
			t.Fatalf("đọc cột của %s: %v", ten, err)
		}
		var chu []string
		for cot.Next() {
			var tenCot, kieu string
			if err := cot.Scan(&tenCot, &kieu); err != nil {
				t.Fatalf("đọc cột: %v", err)
			}
			if kieu == "" || strings.EqualFold(kieu, "TEXT") {
				chu = append(chu, tenCot)
			}
		}
		if err := cot.Close(); err != nil {
			t.Fatalf("đóng danh sách cột: %v", err)
		}
		for _, c := range chu {
			var n int
			if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM "`+ten+`" WHERE instr("`+c+`", ?) > 0`, s).Scan(&n); err != nil {
				t.Fatalf("tìm trong %s.%s: %v", ten, c, err)
			}
			tong += n
		}
	}
	return tong
}
