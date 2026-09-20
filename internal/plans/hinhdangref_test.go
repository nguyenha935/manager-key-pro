package plans

import "testing"

// Bộ kiểm này đóng đinh HÌNH DẠNG THẬT của một mục danh sách cho phép, đo trên
// dữ liệu đang chạy chứ không theo mô tả trong tài liệu.
//
// Vì sao phải có: bản trước tầng gói tra mã credential bằng một phép hiểu
// KHÁC, và phép kiểm của nó xanh vì nó tự chọn một chuỗi ba đoạn mà màn hình
// không bao giờ sinh ra. Đo trên máy ngày 2026-09-20: 26 hàng danh mục có mã
// TỰ CHỨA hai dấu hai chấm ("claude:apikey:fd74e9378020") và 167 hàng có mã
// không chứa dấu nào (tên tệp đăng nhập OAuth). Mục danh sách cho phép là tên
// nhà cung cấp cộng dấu hai chấm cộng MÃ ĐẦY ĐỦ, nên hai hình dạng đó cho ra
// mục bốn đoạn và mục hai đoạn.
func TestSplitRefTheoHinhDangThat(t *testing.T) {
	ca := []struct {
		tên, mục, nhàCC, mã string
	}{
		{"api-key: mã tự chứa dấu hai chấm",
			"claude:claude:apikey:fd74e9378020", "claude", "claude:apikey:fd74e9378020"},
		{"OAuth: mã là tên tệp",
			"codex:codex-1566d7b8-a@gmail.com-free.json", "codex", "codex-1566d7b8-a@gmail.com-free.json"},
		{"cả nhà cung cấp", "claude", "claude", ""},
		{"khoảng trắng hai đầu", "  claude : x  ", "claude", "x"},
	}
	for _, c := range ca {
		t.Run(c.tên, func(t *testing.T) {
			nhàCC, mã := SplitRef(c.mục)
			if nhàCC != c.nhàCC || mã != c.mã {
				t.Errorf("SplitRef(%q) = (%q, %q), muốn (%q, %q)",
					c.mục, nhàCC, mã, c.nhàCC, c.mã)
			}
		})
	}
}

// TestMucThieuNhaCungCapBiTuChoi canh đúng ca trượt qua phép tách: dấu hai
// chấm ở vị trí 0. SplitRef đòi vị trí lớn hơn 0 nên ":abc" trả về một nhà
// cung cấp tên ":abc", và gói sẽ ghim vào hư không mà không báo gì.
func TestMucThieuNhaCungCapBiTuChoi(t *testing.T) {
	for _, mục := range []string{":abc", ":", " :claude:apikey:x"} {
		err := ValidateCredentials([]Credential{{
			AccountRef: mục, CapDimension: "token", CapAmount: 10,
		}})
		if err == nil {
			t.Errorf("mục %q thiếu tên nhà cung cấp mà vẫn qua", mục)
		}
	}
}

// TestMucHopLeVanQuaPhepCanhHinhDang: phép canh mới không được chặn oan hai
// hình dạng thật.
func TestMucHopLeVanQuaPhepCanhHinhDang(t *testing.T) {
	for _, mục := range []string{
		"claude",
		"claude:claude:apikey:fd74e9378020",
		"codex:codex-1566d7b8-a@gmail.com-free.json",
	} {
		if err := ValidateCredentials([]Credential{{
			AccountRef: mục, CapDimension: "token", CapAmount: 10,
		}}); err != nil {
			t.Errorf("mục thật %q bị chặn oan: %v", mục, err)
		}
	}
}
