package request

import (
	"encoding/json"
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

func TestVePhamViBiSuaThiKhongDuocTin(t *testing.T) {
	vé := BuildScope(Scope{RequestID: "req-2", GroupID: "grp-2"})
	dấu := strings.IndexByte(vé, '.')
	if dấu <= 0 {
		t.Fatalf("vé không đúng hình dạng: %q", vé)
	}

	đổiKýTựCuối := func(s string) string {
		b := []byte(s)
		if b[len(b)-1] == 'A' {
			b[len(b)-1] = 'B'
		} else {
			b[len(b)-1] = 'A'
		}
		return string(b)
	}

	for tên, hỏng := range map[string]string{
		"sửa chữ ký": vé[:dấu+1] + đổiKýTựCuối(vé[dấu+1:]),
		"sửa thân":   đổiKýTựCuối(vé[:dấu]) + vé[dấu:],
	} {
		if _, ok := ParseScope(map[string][]string{ScopeHeader: {hỏng}}); ok {
			t.Fatalf("%s mà vẫn được tin", tên)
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
