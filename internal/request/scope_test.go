package request

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Bộ kiểm này canh vé phạm vi gói: thứ duy nhất nối cổng nhận với cổng chọn
// credential, và thứ duy nhất phân biệt "cổng nhận đã quyết" với "client tự
// khai".

func TestVePhamViDiVeDuocNguyenVan(t *testing.T) {
	muốn := Scope{
		RequestID: "req-1",
		GroupID:   "grp-9",
		Refs:      []string{"codex", "claude:apikey:8da3a8c3"},
	}
	vé := BuildScope(muốn)
	if vé == "" {
		t.Fatal("không dựng được vé")
	}
	được, ok := ParseScope(map[string][]string{ScopeHeader: {vé}})
	if !ok {
		t.Fatal("vé vừa dựng mà không xác minh được")
	}
	if được.RequestID != muốn.RequestID || được.GroupID != muốn.GroupID {
		t.Fatalf("mã = %q/%q, muốn %q/%q",
			được.RequestID, được.GroupID, muốn.RequestID, muốn.GroupID)
	}
	if strings.Join(được.Refs, ",") != strings.Join(muốn.Refs, ",") {
		t.Fatalf("refs = %v, muốn %v", được.Refs, muốn.Refs)
	}
}

// TestTenTieuDeDocDuocBatKeChuHoaChuThuong canh đúng ca thật: máy chủ chuẩn
// hoá tên tiêu đề theo khuôn của Go, plugin nhận một map trần.
func TestTenTieuDeDocDuocBatKeChuHoaChuThuong(t *testing.T) {
	vé := BuildScope(Scope{RequestID: "r", GroupID: "g"})
	for _, tên := range []string{ScopeHeader, "x-mkp-scope", "X-MKP-SCOPE"} {
		if _, ok := ParseScope(map[string][]string{tên: {vé}}); !ok {
			t.Fatalf("không đọc được tiêu đề tên %q", tên)
		}
	}
}

// TestVePhamViBiSuaThiKhongDuocTin phá vé ở CẢ HAI phần và ở BA vị trí.
//
// Bản trước chỉ đổi ký tự CUỐI, và nó đỏ ngẫu nhiên khoảng một phần mười sáu
// lượt chạy. Lý do đo được: chữ ký 32 byte mã hoá thành 43 ký tự base64 không
// đệm là 258 bit, nên ký tự cuối mang hai BIT DƯ mà bộ giải mã mặc định bỏ
// qua; ký tự cuối tình cờ là 'A' thì đổi sang 'B' giải mã ra đúng 32 byte cũ
// và vé sửa rồi vẫn hợp lệ. Khoá sinh mới mỗi lần chạy nên ký tự cuối đổi theo.
//
// Nay có hai lớp giữ: ParseScope giải mã bằng Strict() nên bit dư khác 0 bị từ
// chối ngay, và phép kiểm này đổi cả ký tự ĐẦU — nơi mọi bit đều có nghĩa —
// trên NHIỀU vé, nên nó không còn phụ thuộc hình dạng của một chữ ký duy nhất.
// TestVeMangBitDuKhacKhongBiTuChoi là phép kiểm TẤT ĐỊNH của Strict().
//
// Phép kiểm phá vé ở trên đổi ký tự cuối trên 32 vé, nên nó bắt được lớp lỗi
// này theo XÁC SUẤT (khoảng 87% lượt chạy). Phép này bắt nó mọi lượt: nó dựng
// thẳng ca cần chặn thay vì chờ gặp.
//
// Bảng base64url xếp theo chỉ số 0..63, và ký tự CUỐI của một chuỗi 43 ký tự
// chỉ mang 4 bit có nghĩa, nên mọi ký tự cuối do BuildScope sinh đều có chỉ số
// chia hết cho 4. Cộng 1 vào chỉ số ấy đặt một bit DƯ lên 1: chuỗi khác đi một
// ký tự, mà bộ giải mã mặc định vẫn trả về ĐÚNG 32 byte cũ — tức vé sửa rồi
// qua được hmac.Equal. Strict() từ chối ngay ở bước giải mã.
func TestVeMangBitDuKhacKhongBiTuChoi(t *testing.T) {
	const bảng = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

	vé := BuildScope(Scope{RequestID: "req-bit-dư", GroupID: "grp-bit-dư"})
	dấu := strings.IndexByte(vé, '.')
	if dấu <= 0 {
		t.Fatalf("vé không đúng hình dạng: %q", vé)
	}
	ký := vé[dấu+1:]
	chỉSố := strings.IndexByte(bảng, ký[len(ký)-1])
	if chỉSố < 0 {
		t.Fatalf("ký tự cuối %q không nằm trong bảng base64url", ký[len(ký)-1])
	}
	if chỉSố%4 != 0 {
		t.Fatalf("ký tự cuối có chỉ số %d không chia hết cho 4: giả định về bit dư sai", chỉSố)
	}

	hỏng := vé[:dấu+1] + ký[:len(ký)-1] + string(bảng[chỉSố+1])
	if hỏng == vé {
		t.Fatalf("vé phá xong vẫn y nguyên, phép kiểm không phá được gì")
	}
	if _, ok := ParseScope(map[string][]string{ScopeHeader: {hỏng}}); ok {
		t.Fatalf("vé mang bit dư khác 0 mà vẫn được tin: bộ giải mã đang bỏ qua bit dư")
	}
}

func TestVePhamViBiSuaThiKhongDuocTin(t *testing.T) {
	đổi := func(s string, i int) string {
		b := []byte(s)
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		return string(b)
	}

	// Nhiều vé trong MỘT lần chạy: mỗi mã request cho một chữ ký khác, nên bộ
	// kiểm phủ nhiều ký tự cuối thay vì trông vào một cái.
	for lần := 0; lần < 32; lần++ {
		vé := BuildScope(Scope{
			RequestID: fmt.Sprintf("req-%d", lần),
			GroupID:   fmt.Sprintf("grp-%d", lần),
		})
		dấu := strings.IndexByte(vé, '.')
		if dấu <= 0 {
			t.Fatalf("vé không đúng hình dạng: %q", vé)
		}
		thân, ký := vé[:dấu], vé[dấu+1:]

		hỏng := map[string]string{
			"sửa ký tự đầu của chữ ký":  thân + "." + đổi(ký, 0),
			"sửa ký tự đầu của thân":    đổi(thân, 0) + "." + ký,
			"sửa ký tự giữa của chữ ký": thân + "." + đổi(ký, len(ký)/2),
			"sửa ký tự cuối của chữ ký": thân + "." + đổi(ký, len(ký)-1),
		}
		for tên, v := range hỏng {
			if _, ok := ParseScope(map[string][]string{ScopeHeader: {v}}); ok {
				t.Fatalf("vé %d: %s mà vẫn được tin", lần, tên)
			}
		}

		// Và vé NGUYÊN VẸN phải vẫn được tin: một phép chặn nghiêm hơn mà
		// chặn luôn vé thật thì nó tắt cả tính năng.
		got, ok := ParseScope(map[string][]string{ScopeHeader: {vé}})
		if !ok || got.RequestID != fmt.Sprintf("req-%d", lần) {
			t.Fatalf("vé %d nguyên vẹn mà không được tin (ok=%v, %+v)", lần, ok, got)
		}
	}
}

// TestVeKhachTuKhaiThiKhongDuocTin là vế an ninh chính. Client gửi được một
// tiêu đề cùng tên, và với request KHÔNG mang key của plugin thì cổng nhận
// không đụng tới nó.
func TestVeKhachTuKhaiThiKhongDuocTin(t *testing.T) {
	for tên, giả := range map[string]string{
		"trần không chữ ký": "cmVxLTMfZ3JwLTMf",
		"chữ ký bịa":        "cmVxLTMfZ3JwLTMf.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"rỗng":              "",
		"chỉ có dấu chấm":   ".",
		"không phải base64": "!!!.!!!",
	} {
		if _, ok := ParseScope(map[string][]string{ScopeHeader: {giả}}); ok {
			t.Fatalf("vé %s mà vẫn được tin", tên)
		}
	}
}

// TestCauTraLoiChiThemDungMotTieuDe đóng đinh hợp đồng với máy chủ.
//
// Hàm chốt của máy chủ THAY TRỌN BỘ tiêu đề bằng thứ nó nhận được từ chuỗi
// bộ chặn, và tầng trước đó khởi bộ ấy từ trọn bộ tiêu đề đến rồi trộn câu trả
// lời của plugin vào. Nên trả về ĐÚNG một tiêu đề là thêm một tiêu đề; trả về
// một bộ tiêu đề đầy đủ mà thiếu thì sẽ XOÁ cả tiêu đề xác thực của request.
func TestCauTraLoiChiThemDungMotTieuDe(t *testing.T) {
	raw, err := scopeResponse(Scope{RequestID: "req-4", GroupID: "grp-4"})
	if err != nil {
		t.Fatalf("dựng câu trả lời: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("đọc câu trả lời: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("câu trả lời có %d khoá, chỉ được có Headers: %s", len(out), raw)
	}
	headers, ok := out["Headers"].(map[string]any)
	if !ok {
		t.Fatalf("không có khối Headers: %s", raw)
	}
	if len(headers) != 1 {
		t.Fatalf("gửi %d tiêu đề, chỉ được gửi vé phạm vi: %s", len(headers), raw)
	}
	if _, ok := headers[ScopeHeader]; !ok {
		t.Fatalf("thiếu tiêu đề %s: %s", ScopeHeader, raw)
	}
}
