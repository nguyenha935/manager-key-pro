package account

import (
	"sync"
	"testing"
	"time"
)

// TestBamMatKhauCoTranSoLuotCungLuc: mỗi phép băm chiếm 64 MiB, nên số phép chạy
// cùng lúc phải có trần bất kể có bao nhiêu lượt đăng nhập tới.
func TestBamMatKhauCoTranSoLuotCungLuc(t *testing.T) {
	for i := 0; i < cap(lượtBăm); i++ {
		lượtBăm <- struct{}{}
	}
	var xong sync.WaitGroup
	hết := make(chan struct{})
	xong.Add(1)
	go func() { defer xong.Done(); _, _ = HashPassword("mat-khau"); close(hết) }()
	select {
	case <-hết:
		t.Error("đủ số lượt đang băm mà lượt nữa vẫn chạy")
	case <-time.After(150 * time.Millisecond):
	}
	for i := 0; i < cap(lượtBăm); i++ {
		<-lượtBăm
	}
	xong.Wait()
}
