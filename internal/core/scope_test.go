package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// Bộ kiểm này canh cầu nối giữa cổng nhận và cổng chọn credential.
//
// PHẠM VI CỦA NÓ, nói rõ để không ai đọc quá: nó chứng minh phần PLUGIN. Việc
// máy chủ thật có chuyển tiêu đề của cổng nhận sang thân hook chọn credential
// hay không thì đã đọc trên mã máy chủ, và phải đo lại trên bản chạy thật sau
// khi triển khai. Harness ở đây mô phỏng đúng phép trộn của máy chủ.

// tiêuĐềTừCổngNhận đọc bộ tiêu đề mà cổng nhận trả về, đúng cách máy chủ đọc.
func tiêuĐềTừCổngNhận(t *testing.T, raw []byte) map[string][]string {
	t.Helper()
	var out struct {
		Headers map[string][]string `json:"Headers"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("đọc câu trả lời cổng nhận: %v", err)
	}
	return out.Headers
}

// pickNhưMáyChủ gọi hook chọn credential với bộ tiêu đề ĐÃ TRỘN, đúng như máy
// chủ làm: nó khởi từ tiêu đề của request rồi trộn câu trả lời của cổng nhận
// vào bằng phép xoá-rồi-thêm theo từng khoá.
func (h *harness) pickNhưMáyChủ(admitRaw []byte) {
	h.t.Helper()
	headers := map[string][]string{"X-Api-Key": {h.plaintext}}
	for k, v := range tiêuĐềTừCổngNhận(h.t, admitRaw) {
		headers[k] = v
	}
	payload := mustJSON(h.t, map[string]any{
		"Provider": "codex", "Model": testModel,
		"Candidates": []map[string]any{{"ID": "cred-mot", "Provider": "codex"}},
		"Options":    map[string]any{"Headers": headers},
	})
	if _, _, err := h.app.Pick(payload); err != nil {
		h.t.Fatalf("chọn credential: %v", err)
	}
}

// TestCongNhanGuiVeMangDungGoiDaTraTien canh vé nói đúng sự thật: mã nhóm
// trong vé phải là nhóm mà phép giữ chỗ đã thật sự trừ.
func TestCongNhanGuiVeMangDungGoiDaTraTien(t *testing.T) {
	for _, stream := range []bool{true, false} {
		tên := "không luồng"
		if stream {
			tên = "luồng"
		}
		t.Run(tên, func(t *testing.T) {
			h := newHarness(t)
			h.attachCredit(1_000_000)

			const reqID = "req-ve"
			raw := h.admit(reqID, stream, `{"messages":[]}`)
			if đãChặn(raw) {
				t.Fatalf("bị chặn ở cổng: %s", raw)
			}
			phạmVi, ok := request.ParseScope(tiêuĐềTừCổngNhận(t, raw))
			if !ok {
				t.Fatalf("cổng nhận không gửi vé xác minh được: %s", raw)
			}
			if phạmVi.RequestID != reqID {
				t.Fatalf("vé mang mã request %q, muốn %q", phạmVi.RequestID, reqID)
			}

			var nhóm string
			if err := h.db.SQL().QueryRow(
				`SELECT group_id FROM holds WHERE request_id = ?`, reqID).Scan(&nhóm); err != nil {
				t.Fatalf("đọc hàng giữ chỗ: %v", err)
			}
			if nhóm == "" {
				t.Fatal("hàng giữ chỗ không ghi nhóm, phép kiểm mất chỗ tựa")
			}
			if phạmVi.GroupID != nhóm {
				t.Fatalf("vé nói nhóm %q, hàng giữ chỗ nói %q", phạmVi.GroupID, nhóm)
			}
		})
	}
}

// TestMaTuChoiGanDungRequestNhoVePhamVi là vế đắt nhất của đợt này.
//
// Hai request cùng key cùng model đang chạy. Phép ghép cũ theo key và model
// lấy hàng MỚI NHẤT, nên nó gắn mã cho request thứ hai — đúng chỗ mơ hồ mà
// chính chú thích của nó thừa nhận. Có vé phạm vi thì mã request là chắc
// chắn, và mã từ chối phải đậu đúng request đã bị từ chối.
func TestMaTuChoiGanDungRequestNhoVePhamVi(t *testing.T) {
	h := newHarness(t)
	// Đủ chỗ cho HAI lượt giữ chỗ: phép kiểm cần cả hai request cùng đang
	// chạy, và một hạn mức chỉ đủ một lượt sẽ chặn lượt thứ hai ở cổng vào
	// rồi làm phép kiểm đỏ vì lý do không liên quan.
	h.attachCredit(1_000_000_000)
	h.chanNhaCungCap()

	const đúng = "req-dung"
	const nhầm = "req-nham"
	raw := h.admit(đúng, true, `{"messages":[]}`)
	if đãChặn(raw) {
		t.Fatalf("request thứ nhất bị chặn ở cổng: %s", raw)
	}
	// Request thứ hai vào SAU, nên phép ghép theo key và model sẽ chọn nó.
	if sau := h.admit(nhầm, true, `{"messages":[]}`); đãChặn(sau) {
		t.Fatalf("request thứ hai bị chặn ở cổng: %s", sau)
	}

	h.pickNhưMáyChủ(raw)

	// Máy chủ huỷ request bị từ chối, rồi báo hỏng cho cả hai.
	h.complete(đúng, "failed", 403, "plugin refused")
	h.complete(nhầm, "failed", 500, "boom")

	if got := h.requestRow(đúng).ErrorCode; got != string(outcome.CodeProviderNotAllowed) {
		t.Fatalf("request bị từ chối mang mã %q, muốn %q",
			got, outcome.CodeProviderNotAllowed)
	}
	if got := h.requestRow(nhầm).ErrorCode; got == string(outcome.CodeProviderNotAllowed) {
		t.Fatalf("mã từ chối đậu sai sang request %q", nhầm)
	}
}

// TestTenTieuDeKhongBaoGioTraGiaTri canh một đường rò: dòng chẩn đoán ở cổng
// chọn credential in tên tiêu đề, và một trong những GIÁ TRỊ nó có thể chạm
// tới là chuỗi key của người dùng. Tên thì in được, giá trị thì không bao giờ.
func TestTenTieuDeKhongBaoGioTraGiaTri(t *testing.T) {
	tên := tênTiêuĐề(map[string][]string{
		"X-Goog-Api-Key": {"bi-mat-2"},
		"Authorization":  {"Bearer mkp_bi-mat-1"},
		"X-Mkp-Scope":    {"than.chuky"},
	})
	muốn := []string{"Authorization", "X-Goog-Api-Key", "X-Mkp-Scope"}
	if len(tên) != len(muốn) {
		t.Fatalf("trả %d tên, muốn %d: %v", len(tên), len(muốn), tên)
	}
	for i, m := range muốn {
		if tên[i] != m {
			t.Errorf("tên[%d] = %q, muốn %q (phải sắp theo thứ tự)", i, tên[i], m)
		}
	}
	for _, một := range tên {
		for _, bíMật := range []string{"bi-mat-1", "bi-mat-2", "than.chuky"} {
			if strings.Contains(một, bíMật) {
				t.Errorf("tên %q mang giá trị tiêu đề", một)
			}
		}
	}
}
