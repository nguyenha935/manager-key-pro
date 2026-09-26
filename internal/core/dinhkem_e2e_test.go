package core

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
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
