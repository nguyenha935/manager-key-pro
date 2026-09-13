package crypto

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func TestDocKhoaTuBaDang(t *testing.T) {
	want := make([]byte, SecretBytes)
	for i := range want {
		want[i] = byte(i)
	}
	cases := map[string]string{
		"hex":    hex.EncodeToString(want),
		"base64": base64.StdEncoding.EncodeToString(want),
	}
	for name, raw := range cases {
		got, err := ParseSecret(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got) != string(want) {
			t.Fatalf("%s: giải ra sai byte", name)
		}
	}
	if got, err := ParseSecret(strings.Repeat("a", SecretBytes)); err != nil || len(got) != SecretBytes {
		t.Fatalf("khoá thô 32 ký tự: %v", err)
	}
}

// TestKhoaSaiDoDaiBaoLoiChuKhongTraByteSai canh đúng lỗi đã lọt ra bản chạy
// thật: khoá 64 ký tự hex bị dùng nguyên văn thành 64 byte.
func TestKhoaSaiDoDaiBaoLoiChuKhongTraByteSai(t *testing.T) {
	for _, raw := range []string{"", "ngan", strings.Repeat("x", 64)} {
		if _, err := ParseSecret(raw); err == nil {
			t.Fatalf("khoá %q dài %d lại được nhận", raw, len(raw))
		}
	}
}

// TestThongDiepLoiKhongMangGiaTriKhoa canh việc không rò khoá vào nhật ký.
func TestThongDiepLoiKhongMangGiaTriKhoa(t *testing.T) {
	secret := strings.Repeat("z", 40)
	_, err := ParseSecret(secret)
	if err == nil {
		t.Fatal("khoá sai độ dài lại được nhận")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("thông điệp lỗi mang nguyên giá trị khoá")
	}
}

func TestVongMaHoaGiaiMaVoiKhoaDaGiai(t *testing.T) {
	secret, err := ParseSecret(hex.EncodeToString(make([]byte, SecretBytes)))
	if err != nil {
		t.Fatalf("giải khoá: %v", err)
	}
	cipher, nonce, err := EncryptKey("sk-thu", secret)
	if err != nil {
		t.Fatalf("mã hoá: %v", err)
	}
	back, err := DecryptKey(cipher, nonce, secret)
	if err != nil {
		t.Fatalf("giải mã: %v", err)
	}
	if back != "sk-thu" {
		t.Fatalf("giải ra %q", back)
	}
}
