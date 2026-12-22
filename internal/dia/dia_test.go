package dia

import (
	"path/filepath"
	"testing"
)

func TestDuCho(t *testing.T) {
	tệp := filepath.Join(t.TempDir(), "mkp.db")
	_, trống, err := ĐủChỗ(tệp, 0)
	if err != nil || trống == 0 {
		t.Fatalf("không đọc được chỗ trống: %d, %v", trống, err)
	}
	if đủ, _, _ := ĐủChỗ(tệp, 1<<60); đủ {
		t.Error("một tệp 1 EiB mà báo đủ chỗ")
	}
	if _, _, err = ĐủChỗ(filepath.Join(t.TempDir(), "khong", "co", "mkp.db"), 1); err == nil {
		t.Error("thư mục không có mà không báo lỗi")
	}
}
