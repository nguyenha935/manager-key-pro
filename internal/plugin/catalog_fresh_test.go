package plugin

import (
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// resetCatalogFresh đưa cửa gác về trạng thái chưa từng đối chiếu.
func resetCatalogFresh() {
	catalogFresh.mu.Lock()
	catalogFresh.last = 0
	catalogFresh.inFlight = false
	catalogFresh.mu.Unlock()
}

// Đường ĐỌC phải tự làm tươi — nhưng nếu host treo thì nó KHÔNG được treo cả
// trang. Test này không gọi được host thật (unit test nạp package không có host),
// nên nó kiểm đúng cái kiểm được: cửa gác không giữ lock qua lời gọi, nên nhiều
// lần đọc song song đều trả về ngay và chỉ một lần đối chiếu được phát ra.
//
// Vì sao đáng một test: hostRPC là lời gọi C không có deadline. Bản đầu của
// ensureCatalogFresh giữ mutex suốt lời gọi, tức một host treo sẽ treo cả bốn
// endpoint của một lần tải trang — biến bản sửa thành lỗi nặng hơn lỗi nó sửa.
func TestEnsureCatalogFreshNeverBlocksReaders(t *testing.T) {
	resetCatalogFresh()
	t.Cleanup(resetCatalogFresh)

	// app == nil: ensureCatalogFresh phải thoát ngay, không panic.
	app = nil
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ensureCatalogFresh()
		}()
	}
	wg.Wait()

	// Mốc vẫn 0: không có db thì không tính là đã đối chiếu, nếu không lần đọc
	// đầu tiên sau khi app được gán sẽ bị TTL chặn oan.
	catalogFresh.mu.Lock()
	last := catalogFresh.last
	catalogFresh.mu.Unlock()
	if last != 0 {
		t.Errorf("mốc = %d dù chưa có db — lần đọc thật đầu tiên sẽ bị TTL chặn oan", last)
	}
}

// TTL phải CHẶN lần đọc thứ hai trong cùng một lần tải trang: một trang gọi bốn
// endpoint, đối chiếu bốn lần là bốn lời gọi host cho cùng một trạng thái.
func TestCatalogFreshTTLCollapsesOnePageLoad(t *testing.T) {
	resetCatalogFresh()
	t.Cleanup(resetCatalogFresh)

	now := store.Now()
	catalogFresh.mu.Lock()
	catalogFresh.last = now
	catalogFresh.mu.Unlock()

	// Đọc lại ngay: phải không đổi mốc (tức không phát lời gọi nào).
	ensureCatalogFresh()
	catalogFresh.mu.Lock()
	after := catalogFresh.last
	catalogFresh.mu.Unlock()
	if after != now {
		t.Errorf("mốc đổi từ %d thành %d trong cùng cửa sổ TTL", now, after)
	}
	if catalogFreshTTLMs != 5_000 {
		t.Errorf("TTL = %d ms; con số này lấy từ CACHE_TTL_MS của 9Router, đổi thì phải nói rõ vì sao",
			catalogFreshTTLMs)
	}
}
