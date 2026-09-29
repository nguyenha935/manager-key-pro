package tokens

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
)

// pngB64 dựng base64 của một tệp PNG rộng w, cao h, dài khoảng n ký tự: đủ phần
// đầu IHDR để imageSize đọc được kích thước, phần sau là byte đệm.
func pngB64(w, h uint32, n int) string {
	raw := make([]byte, n*3/4)
	copy(raw, "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	binary.BigEndian.PutUint32(raw[16:], w)
	binary.BigEndian.PutUint32(raw[20:], h)
	return base64.StdEncoding.EncodeToString(raw)
}

// TestURIDataDuocTruNhuAnh: tệp gửi dạng URI data phải được trừ khỏi phần chữ ở
// mọi đường dẫn trình khách dùng; ảnh thì cộng token ảnh, PDF thì không.
func TestURIDataDuocTruNhuAnh(t *testing.T) {
	anh := pngB64(1024, 768, 40000)
	pdf := base64.StdEncoding.EncodeToString(append([]byte("%PDF-1.7\n"), make([]byte, 30000)...))
	for ten, ca := range map[string]struct {
		than, duLieu string
		soAnh        int64
	}{
		"chat image_url":      {`{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + anh + `"}}]}]}`, anh, 1},
		"responses input_img": {`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` + anh + `"}]}]}`, anh, 1},
		"responses file_data": {`{"input":[{"role":"user","content":[{"type":"input_file","file_data":"data:application/pdf;base64,` + pdf + `"}]}]}`, pdf, 0},
	} {
		co := MeasureBody([]byte(ca.than))
		if co.AttachmentChars != int64(len(ca.duLieu)) {
			t.Errorf("%s: trừ %d ký tự, muốn %d", ten, co.AttachmentChars, len(ca.duLieu))
		}
		if co.Chars != bodyRunes([]byte(ca.than))-int64(len(ca.duLieu)) {
			t.Errorf("%s: chữ %d, muốn %d", ten, co.Chars, bodyRunes([]byte(ca.than))-int64(len(ca.duLieu)))
		}
		if muon := ca.soAnh * imageTokens(1024, 768); co.Images != ca.soAnh || co.ImageTokens != muon {
			t.Errorf("%s: %d ảnh, %d token ảnh, muốn %d ảnh và %d token", ten, co.Images, co.ImageTokens, ca.soAnh, muon)
		}
	}
}

// TestURIDataChiNhanKhiLaCaGiaTri: phần đầu URI data phải mở đúng chuỗi JSON.
// Một câu chữ nhắc tới "data:...;base64," ở giữa thì vẫn là chữ.
func TestURIDataChiNhanKhiLaCaGiaTri(t *testing.T) {
	anh := pngB64(64, 64, 2000)
	for ten, than := range map[string]string{
		"giữa câu chữ":        `{"text":"xem giúp data:image/png;base64,` + anh + `"}`,
		"sau dấu thoát chuỗi": `{"text":"\"data:image/png;base64,` + anh + `"}`,
		"thiếu tiền tố data:": `{"text":"image/png;base64,` + anh + `"}`,
	} {
		if co := MeasureBody([]byte(than)); co.AttachmentChars != 0 {
			t.Errorf("%s: trừ oan %d ký tự", ten, co.AttachmentChars)
		}
	}
}

// TestAnhURIDataKhongLamLoKiemCheo là lượt thật 2026-09-30 01:28:35 (aa5b4def):
// gpt-6-astra qua codex, 7 ảnh PNG dạng URI data tổng 9.050.662 ký tự, 194.031
// ký tự chữ, và response.completed khai 53.691 token vào (38.784 đệm đọc). Bản
// trước đếm ảnh như chữ, lớp kiểm chéo coi lời khai là gian và thu 1.838.932
// token vào. Lời khai phải được giữ nguyên.
func TestAnhURIDataKhongLamLoKiemCheo(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"model":"gpt-6-astra","stream":true,"input":[`)
	for i := 0; i < 7; i++ {
		b.WriteString(`{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,`)
		b.WriteString(pngB64(1920, 1080, 1292952))
		b.WriteString(`"}]},`)
	}
	b.WriteString(`{"role":"user","content":[{"type":"input_text","text":"`)
	b.WriteString(strings.Repeat("sửa lỗi hiển thị trong ảnh này ", 6260))
	b.WriteString(`"}]}]}`)
	kichCo := MeasureBody([]byte(b.String()))
	if kichCo.Images != 7 {
		t.Fatalf("đọc được %d ảnh, muốn 7", kichCo.Images)
	}

	var u Usage
	u.Merge(`{"usage":{"input_tokens":53691,"input_tokens_details":{"cached_tokens":38784},"output_tokens":311,"output_tokens_details":{"reasoning_tokens":211},"total_tokens":54002}}`)
	got := Reconcile(ReconcileInput{
		Usage:        u,
		RequestBytes: kichCo.Bytes,
		RequestChars: kichCo.Chars,
		ImageTokens:  kichCo.ImageTokens,
		ServedChars:  351,
		SourceFormat: "openai-response",
		Provider:     "codex",
	})
	if got.Source != SourceUpstream {
		t.Fatalf("nguồn = %q (ghi chú %q), muốn giữ lời khai của nhà cung cấp", got.Source, got.Note)
	}
	if vao := got.Shape.UncachedInput + got.Shape.CacheRead + got.Shape.CacheWrite; vao != 53691 {
		t.Fatalf("token vào = %d, muốn đúng 53.691 đã khai", vao)
	}
}

// TestGhiChuGiuLoiKhaiBiThay: lời khai bị lớp kiểm chéo thay phải còn nằm trong
// ghi chú của dòng chốt, để soát lại mà không phải lục log gốc.
func TestGhiChuGiuLoiKhaiBiThay(t *testing.T) {
	var vao Usage
	vao.Merge(`{"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
	got := Reconcile(ReconcileInput{Usage: vao, RequestBytes: 500312, RequestChars: 500312, ServedChars: 40, SourceFormat: "openai"})
	if got.Source != SourceEstimated || !strings.Contains(got.Note, "nhà cung cấp khai 20 token vào (đệm đọc 0, đệm ghi 0)") {
		t.Errorf("chiều vào: nguồn %q, ghi chú %q, muốn giữ lời khai 20 token vào", got.Source, got.Note)
	}

	var ra Usage
	ra.Merge(`{"usage":{"prompt_tokens":900,"completion_tokens":3}}`)
	got = Reconcile(ReconcileInput{Usage: ra, RequestBytes: 3600, RequestChars: 3600, ServedChars: 6000, SourceFormat: "openai"})
	if got.Source != SourceEstimated || !strings.Contains(got.Note, "nhà cung cấp khai 3 token ra") {
		t.Errorf("chiều ra: nguồn %q, ghi chú %q, muốn giữ lời khai 3 token ra", got.Source, got.Note)
	}
}
