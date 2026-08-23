package pricing

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Vòng trước Cậu báo "Model CPA đang phục vụ không hiển thị được giá của bất kỳ
// model thật nào". Nguyên nhân là bộ lọc UI, không phải thiếu dữ liệu — nhưng
// không có test nào khẳng định điều đó, nên khoá lại bằng chính DB thật:
// pricing_base đã sync PHẢI cho ra giá cho model host đang phục vụ.
//
// Test bỏ qua khi không có bản copy DB (máy CI trắng) thay vì fail.
func TestResolveGivesPricesForServedModelsFromLiveDB(t *testing.T) {
	const liveCopy = "/tmp/mkp-migrate-test/mkp.db"
	if _, errStat := os.Stat(liveCopy); errStat != nil {
		t.Skip("khong co ban copy DB thuc te")
	}
	work := filepath.Join(t.TempDir(), "mkp.db")
	raw, errRead := os.ReadFile(liveCopy)
	if errRead != nil {
		t.Fatalf("doc DB: %v", errRead)
	}
	if errWrite := os.WriteFile(work, raw, 0o600); errWrite != nil {
		t.Fatalf("ghi DB: %v", errWrite)
	}
	db, errOpen := store.Open(work)
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	// Model host thật đang phục vụ, đủ ba nhánh nguồn: sync, admin, mặc định.
	for _, model := range []string{"claude-fable-5", "claude-opus-5", "claude-sonnet-5"} {
		resolved, errResolve := Resolve(db, model)
		if errResolve != nil {
			t.Errorf("%s: khong ra gia (%v) — trang bang gia se hien 0", model, errResolve)
			continue
		}
		if resolved.InputPerMtok <= 0 || resolved.OutputPerMtok <= 0 {
			t.Errorf("%s: gia bang 0 (origin %s)", model, resolved.Origin)
		}
		if resolved.Origin == "" || resolved.Origin == "unpriced" {
			t.Errorf("%s: origin %q", model, resolved.Origin)
		}
	}
}
