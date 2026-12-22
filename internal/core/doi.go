package core

import (
	"context"
	"log"
	"runtime/debug"
	"sync"
	"time"
)

// đời là MỘT lần mở của plugin, từ Boot tới Close. Mọi việc nền thuộc về một
// đời: Close huỷ ctx, chờ chúng dừng, rồi mới đóng cơ sở dữ liệu.
//
// Bản trước bật việc nền bằng `go` trần. Tắt plugin trong lúc lượt làm tươi đầu
// còn chạy thì nó đọc một con trỏ cơ sở dữ liệu đã thành nil, và một lần hoảng
// loạn ở goroutine của plugin giết cả tiến trình CPA cùng mọi request đang chạy.
//
// Đời tách khỏi App vì một App mở lại được: máy chủ nạp bản mới không xong thì
// gọi lại bản cũ, và bản cũ phải có lại đủ các vòng định kỳ của nó.
type đời struct {
	ctx context.Context
	huỷ context.CancelFunc

	mu   sync.Mutex
	việc sync.WaitGroup
	// gộp giữ tên các việc đang chạy của chạyGộp; true là còn nợ một lượt nữa.
	gộp  map[string]bool
	vòng sync.Once
}

func đờiMới() *đời {
	d := &đời{gộp: map[string]bool{}}
	d.ctx, d.huỷ = context.WithCancel(context.Background())
	return d
}

// chạy bật một việc nền. Đời đã đóng, hay chưa có đời nào, thì không bật nữa.
//
// Hoảng loạn trong việc nền được ghi lại chứ không đi tiếp, cùng lý do với
// cliproxyPluginCall: plugin nằm trong tiến trình của CPA.
func (d *đời) chạy(tên string, f func(ctx context.Context)) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ctx.Err() != nil {
		return
	}
	d.việc.Add(1)
	go func() {
		defer d.việc.Done()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[mkp] việc nền %s hỏng: %v\n%s", tên, r, debug.Stack())
			}
		}()
		f(d.ctx)
	}()
}

// chạyGộp bật một việc nền mà mỗi tên chỉ có MỘT bản chạy. Đang chạy thì lời xin mới
// ghi nợ, và việc chạy thêm đúng một lượt khi xong lượt này: bao nhiêu lời xin tới giữa
// chừng cũng chỉ thành một lượt, và lượt ấy bắt đầu sau lời xin cuối nên thấy mọi thay đổi.
func (d *đời) chạyGộp(tên string, f func(ctx context.Context)) {
	if d == nil {
		return
	}
	d.mu.Lock()
	if _, đang := d.gộp[tên]; đang {
		d.gộp[tên] = true
		d.mu.Unlock()
		return
	}
	d.gộp[tên] = false
	d.mu.Unlock()
	d.chạy(tên, func(ctx context.Context) {
		xong := false
		// Việc hoảng loạn thì vẫn nhả tên, để lời xin sau còn chạy được.
		defer func() {
			if !xong {
				d.mu.Lock()
				delete(d.gộp, tên)
				d.mu.Unlock()
			}
		}()
		for !xong {
			f(ctx)
			d.mu.Lock()
			if xong = !d.gộp[tên] || ctx.Err() != nil; xong {
				delete(d.gộp, tên)
			} else {
				d.gộp[tên] = false
			}
			d.mu.Unlock()
		}
	})
}

// đóng huỷ mọi việc nền rồi chờ chúng dừng, tối đa hạn. Trả false khi còn việc
// chưa dừng: việc ấy đang chờ mạng hay một câu SQL dài, và sẽ gặp lỗi "đã đóng"
// ở câu SQL kế tiếp chứ không gặp con trỏ rỗng.
func (d *đời) đóng(hạn time.Duration) bool {
	if d == nil {
		return true
	}
	d.mu.Lock()
	d.huỷ()
	d.mu.Unlock()
	xong := make(chan struct{})
	go func() { d.việc.Wait(); close(xong) }()
	select {
	case <-xong:
		return true
	case <-time.After(hạn):
		return false
	}
}

// ngủ chờ một khoảng, trả false khi đời đóng trước.
func ngủ(ctx context.Context, d time.Duration) bool {
	hẹn := time.NewTimer(d)
	defer hẹn.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-hẹn.C:
		return true
	}
}

// địnhKỳ gọi việc theo nhịp cho tới khi đời đóng.
func địnhKỳ(ctx context.Context, nhịp time.Duration, việc func()) {
	for ngủ(ctx, nhịp) {
		việc()
	}
}
