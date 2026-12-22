package tokens

import "testing"

// TestMoiTenDemGhiOMoiKhoiChiTiet: cổng tương thích OpenAI đặt phần đệm ghi dưới ba
// tên, ở khối chi tiết của Chat hay của Responses. Đọc sót một cặp là thu phần ấy
// theo giá vào thường.
func TestMoiTenDemGhiOMoiKhoiChiTiet(t *testing.T) {
	for _, khối := range []struct{ vào, ra, chiTiết, định string }{
		{"prompt_tokens", "completion_tokens", "prompt_tokens_details", "openai"},
		{"input_tokens", "output_tokens", "input_tokens_details", "openai-response"},
	} {
		for _, tên := range []string{"cache_write_tokens", "cached_creation_tokens", "cache_creation_tokens"} {
			var u Usage
			u.Merge(`{"usage":{"` + khối.vào + `":100000,"` + khối.ra + `":20,"total_tokens":100020,"` +
				khối.chiTiết + `":{"cached_tokens":4000,"` + tên + `":90000}}}`)
			s := Reconcile(ReconcileInput{Usage: u, SourceFormat: khối.định}).Shape
			if s.UncachedInput != 6000 || s.CacheRead != 4000 || s.CacheWrite != 90000 {
				t.Errorf("%s.%s: vào %d, đọc %d, ghi %d; muốn 6000, 4000, 90000",
					khối.chiTiết, tên, s.UncachedInput, s.CacheRead, s.CacheWrite)
			}
			if !u.SawSubset {
				t.Errorf("%s.%s: không ghi nhận là đệm nằm trong token vào", khối.chiTiết, tên)
			}
		}
	}
}

// TestHaiTenDemGhiCungKhoiKhongCong: máy chủ ghi cùng một con số dưới hai tên, và
// một tên bằng 0 không che tên kia.
func TestHaiTenDemGhiCungKhoiKhongCong(t *testing.T) {
	for _, chiTiết := range []string{
		`{"cached_creation_tokens":90000,"cache_write_tokens":90000}`,
		`{"cached_creation_tokens":90000,"cache_write_tokens":0}`,
	} {
		var u Usage
		u.Merge(`{"usage":{"prompt_tokens":100000,"completion_tokens":20,"prompt_tokens_details":` + chiTiết + `}}`)
		if u.CacheWrite != 90000 {
			t.Errorf("%s: ghi đệm %d, muốn 90000", chiTiết, u.CacheWrite)
		}
	}
}
