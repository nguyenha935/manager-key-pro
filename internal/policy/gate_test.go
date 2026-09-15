package policy

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// Bộ kiểm này canh KHUNG cổng chặn, không canh từng phép canh (những phép ấy đã
// có bộ kiểm riêng).
//
// Ba điều phải đúng: thứ tự, mã HTTP nằm tại chỗ định nghĩa, và lần chặn ĐẦU
// TIÊN là lần được trả về.

func activeKey() Key {
	return Key{ID: "k1", Status: "active", ExpiresAt: KeyNeverExpires}
}

func baseInput() GateInput {
	return GateInput{Key: activeKey(), UserStatus: "active", Model: "m", ResolvedModel: "m"}
}

// TestChuoiCongChoQuaKeyBinhThuong là mốc nền: không có gì phải chặn.
func TestChuoiCongChoQuaKeyBinhThuong(t *testing.T) {
	if v := Decide(baseInput()); !v.Allowed {
		t.Fatalf("key bình thường bị chặn: %+v", v)
	}
}

// TestMoiPhepCanhMangSanMaHTTP là lý do khung này tồn tại.
//
// Trước đợt này gói policy trả bộ bốn KHÔNG mang mã HTTP, và mã ấy được gán tay
// ở nơi gọi. Muốn biết một mã lỗi ra HTTP nào thì phải đi đọc nơi gọi.
func TestMoiPhepCanhMangSanMaHTTP(t *testing.T) {
	cases := []struct {
		ten    string
		sua    func(*GateInput)
		ma     outcome.Code
		status int
	}{
		{"key bị tắt", func(in *GateInput) { in.Key.Status = "disabled" },
			outcome.CodeKeyDisabled, 403},
		{"key hết hạn", func(in *GateInput) { in.Key.ExpiresAt = 1 },
			outcome.CodeKeyExpired, 403},
		{"chủ key bị khoá", func(in *GateInput) { in.UserStatus = "banned" },
			outcome.CodeUserBlocked, 403},
		{"chủ key không còn", func(in *GateInput) { in.UserMissing = true },
			outcome.CodeUserBlocked, 403},
		{"model ngoài danh sách", func(in *GateInput) { in.Key.AllowedModels = []string{"khac"} },
			outcome.CodeModelNotAllowed, 403},
		{"máy chủ không phục vụ", func(in *GateInput) {
			in.Served = func(string) (bool, bool) { return false, true }
		}, outcome.CodeModelNotServed, 404},
		{"địa chỉ ngoài danh sách", func(in *GateInput) {
			in.Key.IPAllowlist = []string{"10.0.0.0/8"}
			in.ClientIP = "203.0.113.1"
		}, outcome.CodeIPNotAllowed, 403},
	}
	for _, tc := range cases {
		t.Run(tc.ten, func(t *testing.T) {
			in := baseInput()
			tc.sua(&in)
			v := Decide(in)
			if v.Allowed {
				t.Fatal("phải bị chặn mà lại cho qua")
			}
			if v.Code != tc.ma {
				t.Fatalf("mã = %q, muốn %q", v.Code, tc.ma)
			}
			if v.HTTPStatus != tc.status {
				t.Fatalf("HTTP = %d, muốn %d", v.HTTPStatus, tc.status)
			}
		})
	}
}

// TestHetHanThangBiTat canh thứ tự đã sửa.
//
// Cổng vào đóng dấu status = 'expired' ngay khi thấy key quá hạn. Xét trạng
// thái trước thì chính cái dấu ấy biến câu trả lời thành "bị khoá", tức chủ key
// đi xin mở lại trong khi thứ họ cần là gia hạn.
func TestHetHanThangBiTat(t *testing.T) {
	in := baseInput()
	in.Key.Status = "expired"
	in.Key.ExpiresAt = KeyNeverExpires
	if v := Decide(in); v.Code != outcome.CodeKeyExpired {
		t.Fatalf("mã = %q, muốn %q", v.Code, outcome.CodeKeyExpired)
	}

	// Và một key vừa bị tắt vừa quá hạn cũng báo hết hạn, không phụ thuộc
	// đường nào chạy trước.
	in.Key.Status = "disabled"
	in.Key.ExpiresAt = 1
	if v := Decide(in); v.Code != outcome.CodeKeyExpired {
		t.Fatalf("vừa tắt vừa hết hạn cho mã %q, muốn %q", v.Code, outcome.CodeKeyExpired)
	}
}

// TestChanNgayLanDauTien: chuỗi dừng ở lần chặn đầu, không chạy tiếp.
func TestChanNgayLanDauTien(t *testing.T) {
	in := baseInput()
	in.Key.Status = "disabled"
	in.Key.AllowedModels = []string{"khac"}
	in.Key.IPAllowlist = []string{"10.0.0.0/8"}
	if v := Decide(in); v.Code != outcome.CodeKeyDisabled {
		t.Fatalf("mã = %q, muốn %q vì trạng thái key đứng đầu chuỗi", v.Code, outcome.CodeKeyDisabled)
	}
}

// TestLuotDemTokenKhongTinhVaoSoLuot canh cờ bỏ qua.
func TestLuotDemTokenKhongTinhVaoSoLuot(t *testing.T) {
	in := baseInput()
	in.Key.ID = "k-dem"
	in.Key.RPM = 1
	in.IsCount = true
	for i := 0; i < 20; i++ {
		if v := Decide(in); !v.Allowed {
			t.Fatalf("lượt đếm thứ %d bị tính vào số lượt mỗi phút: %+v", i, v)
		}
	}
}

// TestLoiDocChuKeyThiChoQua canh chiều fail-open đã có chủ đích.
func TestLoiDocChuKeyThiChoQua(t *testing.T) {
	in := baseInput()
	in.UserStatus = ""
	in.UserReadError = true
	if v := Decide(in); !v.Allowed {
		t.Fatalf("một lần đọc hỏng làm mất lưu lượng: %+v", v)
	}
}

// TestThemMotPhepCanhMoiChiTonMotDong là đích của cả đợt gom khung này.
func TestThemMotPhepCanhMoiChiTonMotDong(t *testing.T) {
	goc := Gates
	t.Cleanup(func() { Gates = goc })

	const maMoi = outcome.Code("gio_khong_duoc_phep")
	Gates = append(append([]Gate{}, goc...), Gate{
		Name: "giờ trong ngày",
		Check: func(in GateInput) Verdict {
			if in.Model == "chi-ban-dem" {
				return Block(maMoi, "model này chỉ phục vụ ban đêm", 403)
			}
			return Pass()
		},
	})

	in := baseInput()
	if v := Decide(in); !v.Allowed {
		t.Fatalf("thêm cổng mới làm hỏng đường bình thường: %+v", v)
	}
	in.Model = "chi-ban-dem"
	v := Decide(in)
	if v.Allowed || v.Code != maMoi || v.HTTPStatus != 403 {
		t.Fatalf("cổng mới không có tác dụng: %+v", v)
	}
}

// TestDanhSachModelLocDungMotLuatVoiPhepCanh: hai câu trả lời không được lệch.
func TestDanhSachModelLocDungMotLuatVoiPhepCanh(t *testing.T) {
	key := Key{AllowedModels: []string{"claude-*", "gpt-5.6-terra"}}
	tatCa := []string{"claude-opus-5", "claude-fable-5-1", "gpt-5.6-terra", "gemini-pro", "qwen3.8-max"}

	loc := AllowedModels(key, tatCa)
	for _, model := range tatCa {
		duocPhep := CheckModel(key, model, model).Allowed
		trongDanhSach := false
		for _, m := range loc {
			if m == model {
				trongDanhSach = true
			}
		}
		if duocPhep != trongDanhSach {
			t.Fatalf("model %q: phép canh nói %v còn phép lọc nói %v", model, duocPhep, trongDanhSach)
		}
	}
	if len(loc) != 3 {
		t.Fatalf("lọc còn %d model, muốn 3: %v", len(loc), loc)
	}
}

// TestDanhSachRongThiThayTatCa: mặc định của một key vừa tạo.
func TestDanhSachRongThiThayTatCa(t *testing.T) {
	tatCa := []string{"a", "b", "c"}
	if got := AllowedModels(Key{}, tatCa); len(got) != 3 {
		t.Fatalf("key không khai giới hạn mà chỉ thấy %d model", len(got))
	}
}
