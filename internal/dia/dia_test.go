package dia

import (
	"path/filepath"
	"testing"
)

func TestDuCho(t *testing.T) {
	tệp := filepath.Join(t.TempDir(), "mkp.db")
	trống, err := cònTrống(filepath.Dir(tệp))
	if err != nil || trống == 0 {
		t.Fatalf("không đọc được chỗ trống: %d, %v", trống, err)
	}
	if err = ĐủChỗ(tệp, 1<<60); err == nil {
		t.Error("một tệp 1 EiB mà báo đủ chỗ")
	}
	if err = ĐủChỗ(filepath.Join(t.TempDir(), "khong", "co", "mkp.db"), 1); err == nil {
		t.Error("thư mục không có mà không báo lỗi")
	}
	for cần, muốn := range map[int64]uint64{0: 64 << 20, 300 << 10: 64 << 20, 500 << 20: 500 << 20, 2 << 30: 1 << 30} {
		if got := phầnChừa(cần); got != muốn {
			t.Errorf("tệp %d byte chừa %d, muốn %d", cần, got, muốn)
		}
	}
}
