package core

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
)

// Bộ kiểm này canh hook model.visible, tức cái làm cho danh sách model NHÌN
// THẤY khớp với danh sách model GỌI ĐƯỢC.
//
// Điều đắt nhất phải canh không phải chuyện lọc đúng, mà ba chỗ im lặng:
// tên nguỵ trang, tiền tố "models/" của Gemini, và mọi đường lỗi phải nhường
// chứ không được làm rỗng danh mục.

// setAllowed đặt danh sách model cho phép của key thử.
func (h *harness) setAllowed(list []string) {
	h.t.Helper()
	if err := keys.Update(h.db, h.keyID, keys.CreateInput{
		UserID: h.userID, Name: "key thử", ExpiresAt: keys.NeverExpires,
		AllowedModels: list,
	}); err != nil {
		h.t.Fatalf("đặt danh sách cho phép: %v", err)
	}
}

// visible gọi hook đúng như máy chủ gọi và trả kết quả đã giải mã.
func (h *harness) visible(principal string, models []string) visibilityResponse {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"Principal": principal, "Provider": "manager-key-pro",
		"Handler": "openai", "Models": models,
	})
	resp, err := h.app.VisibleModels(payload)
	if err != nil {
		h.t.Fatalf("lọc danh sách model: %v", err)
	}
	return resp
}

// TestDanhSachRongThiNhuong: key không giới hạn thì plugin không có ý kiến.
func TestDanhSachRongThiNhuong(t *testing.T) {
	h := newHarness(t)
	resp := h.visible(h.keyID, []string{"claude-opus-5", "gpt-5.6-terra"})
	if resp.Handled {
		t.Fatalf("key không giới hạn mà plugin vẫn nhận lọc: %+v", resp)
	}
}

// TestLocDungTheoDanhSachChoPhep là đường bình thường.
func TestLocDungTheoDanhSachChoPhep(t *testing.T) {
	h := newHarness(t)
	h.setAllowed([]string{"claude-opus-5", "gemini-*"})

	resp := h.visible(h.keyID, []string{
		"claude-opus-5", "claude-fable-5-1", "gemini-2.5-pro", "gpt-5.6-terra",
	})
	if !resp.Handled {
		t.Fatal("key có giới hạn mà plugin không nhận lọc")
	}
	muon := []string{"claude-opus-5", "gemini-2.5-pro"}
	if len(resp.Models) != len(muon) {
		t.Fatalf("còn lại %v, muốn %v", resp.Models, muon)
	}
	for i, v := range muon {
		if resp.Models[i] != v {
			t.Fatalf("còn lại %v, muốn %v", resp.Models, muon)
		}
	}
}

// TestTenNguyTrangKhongLotQuaDanhSach canh đúng lỗ hổng mà request.Uncloak sinh
// ra để bịt: một key khai ["claude-*"] không được nhìn thấy MỌI model chỉ vì
// máy chủ nguỵ trang tên chúng thành "claude-fable-5-dd-...".
func TestTenNguyTrangKhongLotQuaDanhSach(t *testing.T) {
	h := newHarness(t)
	h.setAllowed([]string{"claude-*"})

	// "claude-fable-5-dd-5.5-tpg" là tên nguỵ trang của "gpt-5.5".
	resp := h.visible(h.keyID, []string{"claude-opus-5", "claude-fable-5-dd-5.5-tpg"})
	if !resp.Handled {
		t.Fatal("không nhận lọc")
	}
	if len(resp.Models) != 1 || resp.Models[0] != "claude-opus-5" {
		t.Fatalf("tên nguỵ trang lọt qua danh sách cho phép: %v", resp.Models)
	}
}

// TestModelThatCoTienToGiongNguyTrangVanQua là vế ngược lại, và là cái bẫy đã
// ghi ở cloak.go: "claude-fable-5-1" là model THẬT, hơn tiền tố nguỵ trang đúng
// một gạch nối cộng "dd-".
func TestModelThatCoTienToGiongNguyTrangVanQua(t *testing.T) {
	h := newHarness(t)
	h.setAllowed([]string{"claude-*"})

	resp := h.visible(h.keyID, []string{"claude-fable-5", "claude-fable-5-1"})
	if len(resp.Models) != 2 {
		t.Fatalf("hai model thật bị lọc mất: %v", resp.Models)
	}
}

// TestTienToModelsCuaGemini: thiếu phép bỏ tiền tố thì mọi key có giới hạn nhìn
// thấy danh mục Gemini RỖNG, và không có gì báo.
func TestTienToModelsCuaGemini(t *testing.T) {
	h := newHarness(t)
	h.setAllowed([]string{"gemini-*"})

	resp := h.visible(h.keyID, []string{"models/gemini-2.5-pro", "models/gpt-5.6-terra"})
	if len(resp.Models) != 1 {
		t.Fatalf("còn lại %v, muốn đúng một model Gemini", resp.Models)
	}
	// Và phải trả lại TÊN GỐC, vì máy chủ đối chiếu với chính mã nó gửi đi.
	if resp.Models[0] != "models/gemini-2.5-pro" {
		t.Fatalf("trả về %q, muốn nguyên văn tên máy chủ gửi", resp.Models[0])
	}
}

// TestKhongTraRaKeyThiNhuong canh chiều an toàn: một nhà cung cấp danh tính
// khác đặt Principal khác thì plugin phải im, không được làm rỗng danh mục.
func TestKhongTraRaKeyThiNhuong(t *testing.T) {
	h := newHarness(t)
	h.setAllowed([]string{"claude-*"})

	for _, principal := range []string{"", "khong-phai-key-cua-plugin"} {
		resp := h.visible(principal, []string{"claude-opus-5", "gpt-5.6-terra"})
		if resp.Handled {
			t.Fatalf("principal %q mà plugin vẫn nhận lọc: %+v", principal, resp)
		}
	}
}

// TestDanhSachKhongKhopGiNguoiGoiThayRong: đây là ý muốn, không phải lỗi. Một
// key không gọi được model nào thì cũng không được nhìn thấy model nào.
func TestDanhSachKhongKhopGiNguoiGoiThayRong(t *testing.T) {
	h := newHarness(t)
	h.setAllowed([]string{"khong-ton-tai-*"})

	resp := h.visible(h.keyID, []string{"claude-opus-5", "gpt-5.6-terra"})
	if !resp.Handled {
		t.Fatal("không nhận lọc, tức key thấy nguyên danh mục nó không gọi được")
	}
	if len(resp.Models) != 0 {
		t.Fatalf("còn lại %v, muốn rỗng", resp.Models)
	}
}

// TestThanHongThiNhuong canh đường lỗi cuối: payload rác không được làm cổng
// liệt kê model của máy chủ rỗng đi.
func TestThanHongThiNhuong(t *testing.T) {
	h := newHarness(t)
	h.setAllowed([]string{"claude-*"})

	resp, err := h.app.VisibleModels([]byte(`{khong phai json`))
	if err != nil {
		t.Fatalf("thân hỏng mà trả lỗi: %v", err)
	}
	if resp.Handled {
		t.Fatalf("thân hỏng mà vẫn nhận lọc: %+v", resp)
	}
}

// TestVoTraLoiGiuDungHinhDang canh hợp đồng trên dây: máy chủ đọc hai trường
// Handled và Models viết hoa, không thẻ json nào bên đó.
func TestVoTraLoiGiuDungHinhDang(t *testing.T) {
	h := newHarness(t)
	h.setAllowed([]string{"claude-opus-5"})

	handlers := &Handlers{App: h.app}
	raw, err := handlers.VisibleModels(mustJSON(t, map[string]any{
		"Principal": h.keyID, "Handler": "openai",
		"Models": []string{"claude-opus-5", "gpt-5.6-terra"},
	}))
	if err != nil {
		t.Fatalf("bộ xử lý: %v", err)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Handled bool     `json:"Handled"`
			Models  []string `json:"Models"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("giải mã vỏ trả lời: %v", err)
	}
	if !env.OK || !env.Result.Handled {
		t.Fatalf("vỏ trả lời sai: %s", raw)
	}
	if len(env.Result.Models) != 1 || env.Result.Models[0] != "claude-opus-5" {
		t.Fatalf("danh sách trong vỏ sai: %s", raw)
	}
}
