package core

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
)

// TestCongVaoGhiSoDoDinhKem: thân mang một ảnh PNG 800x600 thì cổng vào ghi
// số đo đính kèm, kèm token ảnh ước lượng 640, để phép đo tỷ lệ bỏ được thân
// này và đường ước lượng cộng lại được phần ảnh.
func TestCongVaoGhiSoDoDinhKem(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 800, 600))); err != nil {
		t.Fatal(err)
	}
	body := `{"messages":[{"role":"user","content":[{"type":"text","text":"xem ảnh"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` +
		base64.StdEncoding.EncodeToString(buf.Bytes()) + `"}}]}]}`
	h.admit("r30", true, body)

	var chars, images, imageTokens int64
	if err := h.db.SQL().QueryRow(`
		SELECT attachment_chars, images, image_tokens FROM request_attachments
		 WHERE request_id = 'r30'`).Scan(&chars, &images, &imageTokens); err != nil {
		t.Fatalf("đọc số đo đính kèm: %v", err)
	}
	if chars == 0 || images != 1 || imageTokens != 640 {
		t.Fatalf("số đo đính kèm %d ký tự, %d ảnh, %d token; muốn >0, 1, 640", chars, images, imageTokens)
	}

	// Thân không đính kèm thì không có hàng nào.
	h.admit("r31", true, `{"messages":[{"role":"user","content":"xin chào"}]}`)
	var n int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM request_attachments WHERE request_id = 'r31'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("thân chữ thuần có %d hàng đính kèm (%v)", n, err)
	}
}

// TestAnhVietThoatGiuLoiKhaiCuaNhaCungCap: PHP và nhiều thư viện khác viết "/" thành
// "\/". Cùng một ảnh, viết kiểu nào cũng phải thu đúng lời khai 1.600 token vào; bản
// trước đếm ảnh viết thoát như chữ rồi coi lời khai là gian và thu gấp trăm lần.
func TestAnhVietThoatGiuLoiKhaiCuaNhaCungCap(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	raw := make([]byte, 900_000)
	for i := range raw {
		raw[i] = byte(i*7 + i/251)
	}
	copy(raw, "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x04\x00\x00\x00\x03\x00")
	nguyên := base64.StdEncoding.EncodeToString(raw)
	for id, ảnh := range map[string]string{
		"nguyen": nguyên, "thoat": strings.ReplaceAll(nguyên, "/", `\/`),
	} {
		h.admit(id, true, `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"`+ảnh+`"}}]}]}`)
		h.picked(id, "claude:oauth:B")
		h.chunk(id, 0, frameStart(1600, 0))
		h.chunk(id, 1, frameText("một con mèo"))
		h.chunk(id, 2, frameDelta(50))
		h.chunk(id, 3, frameStop)
		if d := h.dòngVào(id); d.vào != 1600 || d.tiền != 2100 || d.nguồn != "upstream" {
			t.Errorf("%s: %+v; muốn 1600 token vào và 2100 micro theo lời khai", id, d)
		}
	}
}
