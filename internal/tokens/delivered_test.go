package tokens

import "testing"

// Một lượt embeddings trả vector: không có chữ nào để đếm và không có token ra
// nào được khai. Thiếu cờ Delivered thì nó bị coi là chưa phục vụ.
func TestKetQuaKhongPhaiChuVanLaDaPhucVu(t *testing.T) {
	im := Reconcile(ReconcileInput{RequestChars: 400, RequestBytes: 420, Delivered: true})
	if !im.RealOutput || im.Source != SourceEstimated || im.Shape.Total <= 0 || im.Shape.Output != 0 {
		t.Errorf("nhà cung cấp im lặng: %+v", im)
	}
	khai := Reconcile(ReconcileInput{
		Usage:        Usage{Input: 50, Total: 50, HaveInput: true, SawSubset: true},
		RequestChars: 120, RequestBytes: 130, Delivered: true,
	})
	if !khai.RealOutput || khai.Source != SourceUpstream || khai.Shape.Total != 50 {
		t.Errorf("nhà cung cấp có khai: %+v", khai)
	}
	// Không có cờ thì giữ nguyên hành vi cũ: không chữ, không lời khai, không
	// thu.
	if r := Reconcile(ReconcileInput{RequestChars: 400}); r.RealOutput || r.Source != SourceNone {
		t.Errorf("không cờ Delivered: %+v", r)
	}
}

func TestHasMedia(t *testing.T) {
	for khung, muốn := range map[string]bool{
		`{"created":1,"data":[{"url":"https://x/a.png"}]}`:                true,
		`{"data":[{"b64_json":"iVBOR"}]}`:                                 true,
		`{"type":"image_generation.completed","b64_json":"iVBOR"}`:        true,
		`{"type":"image_generation.partial_image","b64_json":"iVBOR"}`:    false,
		`{"id":"video_1","status":"queued"}`:                              false,
		`{"data":[{"url":""}]}`:                                           false,
		`{"object":"list","data":[{"embedding":[1,2]}]}`:                  false,
		`{"choices":[{"message":{"content":"{\"url\":\"https://x\"}"}}]}`: false,
	} {
		if got := HasMedia(khung); got != muốn {
			t.Errorf("HasMedia(%s) = %v", khung, got)
		}
	}
}

// TestTachHauToNgoac canh riêng phép tách, vì nó cắt ở dấu ngoặc mở CUỐI cùng
// và đòi tên kết thúc bằng ngoặc đóng.
func TestTachHauToNgoac(t *testing.T) {
	for _, tc := range []struct {
		in           string
		base, suffix string
		ok           bool
	}{
		{"gpt-5.5(high)", "gpt-5.5", "high", true},
		{"a(b)(c)", "a(b)", "c", true},
		{"gpt-5.5", "gpt-5.5", "", false},
		{"gpt-5.5(high", "gpt-5.5(high", "", false},
		{"gpt-5.5)high(", "gpt-5.5)high(", "", false},
	} {
		base, suffix, ok := SplitLevel(tc.in)
		if base != tc.base || suffix != tc.suffix || ok != tc.ok {
			t.Errorf("SplitLevel(%q) = %q,%q,%v; muốn %q,%q,%v",
				tc.in, base, suffix, ok, tc.base, tc.suffix, tc.ok)
		}
	}
}

// TestBanDoCuaModelGocDungChoTenCoMuc: "gpt-5.5(high)" chưa có mẫu riêng thì dùng bản đo
// của "gpt-5.5"; có mẫu riêng thì dùng mẫu ấy.
func TestBanDoCuaModelGocDungChoTenCoMuc(t *testing.T) {
	m := map[string]int{"gpt-5.5|openai": 1, "gpt-5.5(low)|openai": 2}
	for tên, muốn := range map[string]int{"gpt-5.5": 1, "gpt-5.5(high)": 1, "gpt-5.5(low)": 2, "gpt-6(high)": 0} {
		if got, có := byModel(m, tên, "|openai"); got != muốn || có != (muốn != 0) {
			t.Errorf("%s ra %d, %v", tên, got, có)
		}
	}
}
