package core

import (
	"os"
	"testing"
)

// TestMain cho mọi phép kiểm của gói một thư mục nhà trống: danh mục đọc tài khoản ở thư mục
// nhà khi config.yaml không khai, và máy chạy test có thể là máy đang chạy CPA thật.
func TestMain(m *testing.M) {
	nhà, err := os.MkdirTemp("", "mkp-nha-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("HOME", nhà)
	_ = os.Setenv("USERPROFILE", nhà)
	mã := m.Run()
	_ = os.RemoveAll(nhà)
	os.Exit(mã)
}
