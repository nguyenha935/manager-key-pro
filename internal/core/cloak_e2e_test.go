package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// TestTenNguyTrangBiGiaiTruocMoiPhepCanh đi trọn đường một request mang tên
// nguỵ trang và canh hai điều trên hàng log: tên đem đi canh là tên THẬT, và
// tên nguỵ trang được giữ riêng ở cột của nó.
//
// Đây là đường client thật đi: liệt kê model qua tuyến Anthropic thì nhận tên
// nguỵ trang, rồi gọi qua tuyến OpenAI, nơi máy chủ KHÔNG tự giải lại.
func TestTenNguyTrangBiGiaiTruocMoiPhepCanh(t *testing.T) {
	h := newHarness(t)
	credit, tokenTotal := int64(10_000_000), int64(1_000_000)
	h.attach(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &credit},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &tokenTotal},
	)

	const real = "gpt-5.5"
	const hidden = "claude-fable-5-dd-5.5-tpg"
	payload := mustJSON(t, map[string]any{
		"RequestID": "r20", "SourceFormat": "openai",
		"Model": hidden, "RequestedModel": hidden,
		"Stream": true, "Body": []byte(`{}`),
		"Metadata": map[string]any{
			"mkp.key_id": h.keyID, "mkp.user_id": h.userID, "request_path": "/v1/chat/completions",
		},
	})
	if _, err := h.engine.Admit(payload); err != nil {
		t.Fatalf("cổng vào: %v", err)
	}

	var requested, resolved, cloaked string
	if err := h.db.SQL().QueryRow(`
		SELECT model_requested, model_resolved, model_cloaked
		  FROM requests WHERE request_id = ?`, "r20").
		Scan(&requested, &resolved, &cloaked); err != nil {
		t.Fatalf("đọc hàng log: %v", err)
	}
	if requested != real || resolved != real {
		t.Fatalf("hàng log mang tên %q/%q, muốn %q cả hai", requested, resolved, real)
	}
	if cloaked != hidden {
		t.Fatalf("cột tên nguỵ trang = %q, muốn %q", cloaked, hidden)
	}
}

// TestTenThatKhongSinhCotNguyTrang: gọi bằng tên thật thì cột kia phải rỗng,
// nếu không màn hình sẽ hiện một "tên nguỵ trang" cho mọi dòng log.
func TestTenThatKhongSinhCotNguyTrang(t *testing.T) {
	h := newHarness(t)
	credit, tokenTotal := int64(10_000_000), int64(1_000_000)
	h.attach(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &credit},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &tokenTotal},
	)

	payload := mustJSON(t, map[string]any{
		"RequestID": "r21", "SourceFormat": "claude",
		"Model": testModel, "RequestedModel": testModel,
		"Stream": true, "Body": []byte(`{}`),
		"Metadata": map[string]any{
			"mkp.key_id": h.keyID, "mkp.user_id": h.userID, "request_path": "/v1/messages",
		},
	})
	if _, err := h.engine.Admit(payload); err != nil {
		t.Fatalf("cổng vào: %v", err)
	}

	var cloaked string
	if err := h.db.SQL().QueryRow(
		`SELECT model_cloaked FROM requests WHERE request_id = ?`, "r21").Scan(&cloaked); err != nil {
		t.Fatalf("đọc hàng log: %v", err)
	}
	if cloaked != "" {
		t.Fatalf("gọi bằng tên thật mà cột tên nguỵ trang = %q", cloaked)
	}
}
