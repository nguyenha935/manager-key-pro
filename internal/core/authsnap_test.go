package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// authSnapshot đọc trọn bản chụp credential của một hàng log.
type authSnapshot struct {
	ID       string
	Label    string
	BaseURL  string
	Provider string
}

func (h *harness) authSnapshot(requestID string) authSnapshot {
	h.t.Helper()
	var s authSnapshot
	if err := h.db.SQL().QueryRow(`
		SELECT selected_auth_id, auth_label, auth_base_url, auth_provider
		  FROM requests WHERE request_id = ?`, requestID).
		Scan(&s.ID, &s.Label, &s.BaseURL, &s.Provider); err != nil {
		h.t.Fatalf("đọc bản chụp credential %s: %v", requestID, err)
	}
	return s
}

// putAuth khai một credential trong danh mục, để bản chụp có nhãn và địa chỉ
// thật mà chép.
func (h *harness) putAuth(id, label, provider, baseURL string) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO upstream_accounts (id, provider, label, base_url, status,
			sources, first_seen, last_seen, host_seen_at)
		VALUES (?,?,?,?, 'active', 1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET label = excluded.label, base_url = excluded.base_url`,
		id, provider, label, baseURL, store.Now(), store.Now(), store.Now()); err != nil {
		h.t.Fatalf("khai credential %s: %v", id, err)
	}
}

func (h *harness) openFlow(t *testing.T, requestID string) {
	t.Helper()
	credit, tokenTotal := int64(10_000_000), int64(1_000_000)
	h.attach(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &credit},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &tokenTotal},
	)
	payload := mustJSON(t, map[string]any{
		"RequestID": requestID, "SourceFormat": "claude",
		"Model": testModel, "RequestedModel": testModel,
		"Stream": true, "Body": []byte(`{}`),
		"Metadata": map[string]any{
			"mkp.key_id": h.keyID, "mkp.user_id": h.userID, "request_path": "/v1/messages",
		},
	})
	if _, err := h.engine.Admit(payload); err != nil {
		t.Fatalf("cổng vào: %v", err)
	}
}

// TestBanChupCredentialNoiVeLuotCuoi là phép kiểm trung tâm của phần này.
//
// Máy chủ thử credential thứ nhất, hỏng, rồi chuyển sang credential thứ hai và
// credential đó phục vụ. Hàng log phải nói về credential THỨ HAI.
func TestBanChupCredentialNoiVeLuotCuoi(t *testing.T) {
	h := newHarness(t)
	h.putAuth("codex:apikey:aaaa", "khoá cũ", "codex", "https://a.example")
	h.putAuth("gemini:oauth:bbbb", "khoá mới", "gemini", "https://b.example")
	h.openFlow(t, "r30")

	h.picked("r30", "codex:apikey:aaaa")
	h.picked("r30", "gemini:oauth:bbbb")

	got := h.authSnapshot("r30")
	if got.ID != "gemini:oauth:bbbb" || got.Label != "khoá mới" ||
		got.BaseURL != "https://b.example" || got.Provider != "gemini" {
		t.Fatalf("bản chụp = %+v, muốn trọn bộ của credential thứ hai", got)
	}
}

// TestBanChupCredentialDongThuanSauKhiChot canh điều lỗi thật đã phá: bốn cột
// phải nói về CÙNG MỘT credential.
//
// Chín hàng trên máy thật có cột nhà cung cấp cãi lại credential do chính hàng
// đó nêu tên, vì một đường ghi mã còn đường kia ghi nhãn.
func TestBanChupCredentialDongThuanSauKhiChot(t *testing.T) {
	h := newHarness(t)
	h.putAuth("codex:apikey:aaaa", "khoá cũ", "codex", "https://a.example")
	h.putAuth("gemini:oauth:bbbb", "khoá mới", "gemini", "https://b.example")
	h.openFlow(t, "r31")

	h.picked("r31", "codex:apikey:aaaa")
	h.picked("r31", "gemini:oauth:bbbb")
	h.chunk("r31", 0, frameStart(1000, 0))
	h.chunk("r31", 1, frameText("chào bạn"))
	h.chunk("r31", 2, frameDelta(200))
	h.chunk("r31", 3, frameStop)

	if row := h.requestRow("r31"); !row.HasFinal {
		t.Fatal("request chưa chốt")
	}
	got := h.authSnapshot("r31")
	if got.ID != "gemini:oauth:bbbb" || got.Provider != "gemini" ||
		got.Label != "khoá mới" || got.BaseURL != "https://b.example" {
		t.Fatalf("sau khi chốt, bốn cột không đồng thuận: %+v", got)
	}
}

// TestBanChupCredentialKhongBiLuotBanMuonDeLen: một lần bắn tới SAU khi hàng đã
// chốt không được đổi gì.
//
// Vế finalized_at IS NULL là toàn bộ phép canh ấy, và nó là cái giá phải trả
// cho việc bỏ vế selected_auth_id = ” cũ.
func TestBanChupCredentialKhongBiLuotBanMuonDeLen(t *testing.T) {
	h := newHarness(t)
	h.putAuth("gemini:oauth:bbbb", "khoá đã phục vụ", "gemini", "https://b.example")
	h.putAuth("codex:apikey:zzzz", "khoá tới muộn", "codex", "https://z.example")
	h.openFlow(t, "r32")

	h.picked("r32", "gemini:oauth:bbbb")
	h.chunk("r32", 0, frameStart(1000, 0))
	h.chunk("r32", 1, frameText("chào bạn"))
	h.chunk("r32", 2, frameDelta(200))
	h.chunk("r32", 3, frameStop)

	before := h.authSnapshot("r32")
	h.picked("r32", "codex:apikey:zzzz")
	after := h.authSnapshot("r32")

	if after != before {
		t.Fatalf("một lần bắn tới muộn đổi bản chụp %+v thành %+v", before, after)
	}
	if after.ID != "gemini:oauth:bbbb" {
		t.Fatalf("bản chụp = %+v, muốn credential đã thật sự phục vụ", after)
	}
}

// TestChotVoiMaRongKhongXoaTrangBanChup canh hình dạng CASE WHEN ? <> ” trong
// câu đóng dấu.
//
// Một lượt từ chối hay một lượt quét khởi động chốt hàng với mã credential
// rỗng. Ghi thẳng giá trị rỗng vào bốn cột sẽ xoá trắng bản chụp mà đường
// Picked vừa ghi, và hàng log mất luôn thông tin credential.
func TestChotVoiMaRongKhongXoaTrangBanChup(t *testing.T) {
	h := newHarness(t)
	h.putAuth("gemini:oauth:bbbb", "khoá đã phục vụ", "gemini", "https://b.example")
	h.openFlow(t, "r33")
	h.picked("r33", "gemini:oauth:bbbb")

	before := h.authSnapshot("r33")
	if before.ID == "" {
		t.Fatal("tiền đề sai: đường Picked chưa ghi được gì")
	}

	// Lượt quét khởi động đóng mọi request còn treo, và nó không biết
	// credential nào.
	if _, err := h.engine.CloseOrphans(); err != nil {
		t.Fatalf("đóng request còn treo: %v", err)
	}

	if after := h.authSnapshot("r33"); after != before {
		t.Fatalf("lượt chốt mã rỗng xoá bản chụp %+v thành %+v", before, after)
	}
}
