package tokens

import "testing"

// Khung thật, rút từ /root/.cli-proxy-api/logs/v1-messages-2026-09-20T181727.
// Chữ đã cắt ngắn, HÌNH DẠNG giữ nguyên: khối suy luận không luồng mang chữ ở
// trường thinking và một chữ ký base64 ở trường signature.
const khungKhongLuong = `{"id":"msg_1fee","type":"message","role":"assistant",` +
	`"model":"claude-opus-5","content":[` +
	`{"type":"thinking","thinking":"Bước cuối là dời tệp mới vào chỗ",` +
	`"signature":"ErUBCkYIBxgCKkCZm9vYmFyYmF6cXV1eA0123456789ABCDEFGH=="},` +
	`{"type":"text","text":"Xong rồi."}],` +
	`"usage":{"input_tokens":76479,"output_tokens":573}}`

func TestKhongLuongDemCaSuyLuan(t *testing.T) {
	// "Bước cuối là dời tệp mới vào chỗ" = 32 ký tự, "Xong rồi." = 9 ký tự.
	const muon = 32 + 9
	if got := ContentChars(khungKhongLuong); got != muon {
		t.Fatalf("đếm ra %d ký tự, mong %d (thiếu nghĩa là trường thinking của khối nội dung không được đọc)", got, muon)
	}
}

func TestKhongLuongKhongDemChuKy(t *testing.T) {
	// Chữ ký dài 46 ký tự trong khung trên. Nếu nó bị đếm thì tổng vượt hẳn.
	if got := ContentChars(khungKhongLuong); got > 41 {
		t.Fatalf("đếm ra %d ký tự, tức đã đếm cả chữ ký base64; chỉ được đếm 41 ký tự chữ thật", got)
	}
}
