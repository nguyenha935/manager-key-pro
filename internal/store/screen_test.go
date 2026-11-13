package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// Màn hình chỉ được giữ ScreenSlots kết nối; lời gọi kế tiếp chờ rồi báo bận,
// và nhả một chỗ là lời gọi sau vào được.
func TestChoManHinhCoTran(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var releases []func()
	for i := 0; i < ScreenSlots; i++ {
		release, errHold := db.HoldScreen(time.Second)
		if errHold != nil {
			t.Fatalf("chỗ thứ %d: %v", i+1, errHold)
		}
		releases = append(releases, release)
	}
	start := time.Now()
	if _, errHold := db.HoldScreen(30 * time.Millisecond); !errors.Is(errHold, ErrScreenBusy) {
		t.Fatalf("hết chỗ mà trả %v, muốn ErrScreenBusy", errHold)
	}
	if waited := time.Since(start); waited < 30*time.Millisecond {
		t.Fatalf("báo bận sau %s, chưa chờ đủ", waited)
	}
	releases[0]()
	release, errHold := db.HoldScreen(30 * time.Millisecond)
	if errHold != nil {
		t.Fatalf("đã nhả một chỗ mà vẫn bận: %v", errHold)
	}
	release()
	if ScreenSlots >= CỡHồ {
		t.Fatalf("màn hình được giữ %d trên %d kết nối: không còn kết nối nào cho khách", ScreenSlots, CỡHồ)
	}
}
