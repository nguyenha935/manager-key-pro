package tokens

import (
	"encoding/binary"
	"strings"
	"testing"
)

// phanHoiAnh dựng phản hồi /v1/images/edits in đẹp nhiều dòng như upstream thật
// trả, với khung usage nằm SAU chuỗi ảnh.
func phanHoiAnh(b64 string) string {
	return "{\n  \"created\": 1790708571,\n  \"background\": \"opaque\",\n  \"data\": [\n    {\n" +
		"      \"b64_json\": \"" + b64 + "\",\n      \"generation_id\": \"g-1\"\n    }\n  ],\n" +
		"  \"output_format\": \"png\",\n  \"usage\": {\n    \"input_tokens\": 2025,\n" +
		"    \"input_tokens_details\": {\n      \"image_tokens\": 1536,\n      \"text_tokens\": 489\n    },\n" +
		"    \"output_tokens\": 1372,\n    \"output_tokens_details\": {\n      \"image_tokens\": 1372,\n" +
		"      \"text_tokens\": 0\n    },\n    \"total_tokens\": 3397\n  }\n}\n"
}

// pngTho dựng byte thô của một tệp PNG rộng w, cao h, dài n byte.
func pngTho(w, h uint32, n int) []byte {
	raw := make([]byte, n)
	copy(raw, "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	binary.BigEndian.PutUint32(raw[16:], w)
	binary.BigEndian.PutUint32(raw[20:], h)
	return raw
}

// thanMultipart dựng thân multipart/form-data như trình khách gửi /v1/images/edits.
func thanMultipart(prompt string, tep []byte) []byte {
	const b = "ea62eb29eaebfaba29edd87e3c7491e8"
	var s strings.Builder
	for _, f := range [][2]string{{"model", "gpt-image-2.5"}, {"prompt", prompt}} {
		s.WriteString("--" + b + "\r\nContent-Disposition: form-data; name=\"" + f[0] + "\"\r\n\r\n" + f[1] + "\r\n")
	}
	s.WriteString("--" + b + "\r\nContent-Disposition: form-data; name=\"image[]\"; filename=\"anh.png\"\r\n" +
		"Content-Type: image/png\r\n\r\n")
	s.Write(tep)
	s.WriteString("\r\n--" + b + "--\r\n")
	return []byte(s.String())
}

// TestPayloadsDocNguyenKhoiJSONNhieuDong là lỗi thật 2026-09-30: phản hồi sửa ảnh
// in đẹp 26 dòng, tách theo dòng ra hai mảnh "{" và khung usage mất.
func TestPayloadsDocNguyenKhoiJSONNhieuDong(t *testing.T) {
	ps := Payloads(phanHoiAnh(strings.Repeat("iVBORw0KGgo", 400)))
	var u Usage
	for _, p := range ps {
		u.Merge(p)
	}
	if len(ps) != 1 || u.Input != 2025 || u.Output != 1372 || !u.RealOutput() {
		t.Fatalf("%d khối, vào %d, ra %d, có đầu ra %v; muốn 1 khối, 2025 vào, 1372 ra, có đầu ra",
			len(ps), u.Input, u.Output, u.RealOutput())
	}
}

// TestPayloadsLuongNhieuKhoiVanTachDong canh chiều ngược: luồng đã dịch gồm nhiều
// khối JSON nối bằng xuống dòng không phải một khối hợp lệ, vẫn phải tách dòng.
func TestPayloadsLuongNhieuKhoiVanTachDong(t *testing.T) {
	if ps := Payloads("{\"a\":1}\n{\"usage\":{\"output_tokens\":5}}\n"); len(ps) != 2 {
		t.Fatalf("luồng hai khối tách ra %d khối, muốn 2", len(ps))
	}
}

// TestMultipartTruPhanTep: ảnh gửi dạng byte thô trong multipart được trừ khỏi phần
// chữ và cộng token ảnh; các trường chữ như prompt vẫn được đếm.
func TestMultipartTruPhanTep(t *testing.T) {
	tep := pngTho(1024, 1024, 700000)
	than := thanMultipart("vẽ lại con mèo này theo phong cách tranh sơn dầu", tep)
	co := MeasureBody(than)
	if co.AttachmentChars != int64(len(tep)) || co.Bytes != int64(len(than)-len(tep)) {
		t.Errorf("trừ %d, còn %d byte chữ; muốn trừ %d, còn %d", co.AttachmentChars, co.Bytes, len(tep), len(than)-len(tep))
	}
	if co.Images != 1 || co.ImageTokens != imageTokens(1024, 1024) {
		t.Errorf("%d ảnh, %d token ảnh; muốn 1 ảnh, %d token", co.Images, co.ImageTokens, imageTokens(1024, 1024))
	}
}

// TestThanBatDauBangGachKhongPhaiMultipart: chỉ bắt đầu bằng "--" chưa đủ.
func TestThanBatDauBangGachKhongPhaiMultipart(t *testing.T) {
	if f := multipartFiles([]byte("--xem\r\nđây không phải form\r\n--xem--")); f != nil {
		t.Fatalf("nhận nhầm %d tệp trong một thân không phải multipart", len(f))
	}
}

// TestSuaAnhThanhCongKhongBaoTraRong ghép đúng hai nửa của lượt thật 02:02:52: thân
// multipart ~700 KB và phản hồi in đẹp. Bản trước ra "no_output" và thay lời khai
// 2.025 token vào bằng 145.500.
func TestSuaAnhThanhCongKhongBaoTraRong(t *testing.T) {
	kichCo := MeasureBody(thanMultipart("sửa ảnh", pngTho(1536, 1024, 715000)))
	phanHoi := phanHoiAnh(strings.Repeat("iVBORw0KGgo", 400))
	var u Usage
	for _, p := range Payloads(phanHoi) {
		u.Merge(p)
	}
	got := Reconcile(ReconcileInput{Usage: u, RequestBytes: kichCo.Bytes, RequestChars: kichCo.Chars,
		ImageTokens: kichCo.ImageTokens, ServedChars: ContentChars(phanHoi), SourceFormat: "openai-image", Provider: "codex"})
	if !got.RealOutput || got.Source != SourceUpstream {
		t.Fatalf("có đầu ra %v, nguồn %q (ghi chú %q); muốn có đầu ra và giữ lời khai", got.RealOutput, got.Source, got.Note)
	}
	if vao := got.Shape.UncachedInput + got.Shape.CacheRead + got.Shape.CacheWrite; vao != 2025 {
		t.Fatalf("token vào = %d, muốn đúng 2.025 đã khai", vao)
	}
}
