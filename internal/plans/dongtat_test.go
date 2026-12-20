package plans

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDongDaTatVanHienVaKhongChan: bấm "Tắt dòng này" trên trang key.
//
// Bản trước dùng chung một hàm gom nhóm cho cổng chặn và cho màn hình, nên dòng
// đã tắt biến khỏi trang và nút "Bật lại dòng" không còn chỗ nào để bấm (đo
// trên bản sao dữ liệu 2026-12-20). Ba điều phải cùng đúng: màn hình còn thấy
// dòng, dòng ấy không làm gói đọc ra "bị chặn", và cổng chặn vẫn bỏ qua nó.
func TestDongDaTatVanHienVaKhongChan(t *testing.T) {
	db := newTestDB(t)
	keyID := "k-tat"
	userID := seedKey(t, db, keyID)
	group, errAttach := Attach(db, AttachInput{
		KeyID: keyID, UserID: userID, QuotaMode: ModeRolling,
		Lines: []Line{
			{Dimension: DimensionToken, TotalAmount: amount(1000), WindowHours: 1},
			{Dimension: DimensionToken, TotalAmount: amount(0), WindowHours: 24},
		},
	})
	if errAttach != nil {
		t.Fatalf("gắn gói: %v", errAttach)
	}
	// Dòng trần 0 chặn cả gói; tắt nó thì gói phải phục vụ lại.
	var chặn string
	for _, m := range group.Members {
		if m.WindowHours == 24 {
			chặn = m.ID
		}
	}
	if errSet := SetStatus(db, chặn, StatusDisabled); errSet != nil {
		t.Fatalf("tắt dòng: %v", errSet)
	}
	now := store.Now()
	facts := KeyFacts{ID: keyID, Status: "active", ExpiresAt: -1}

	view, errView := BuildView(db, facts, now)
	if errView != nil {
		t.Fatalf("dựng view: %v", errView)
	}
	if len(view.Plans) != 1 || len(view.Plans[0].Lines) != 2 {
		t.Fatalf("màn hình phải còn 1 gói 2 dòng, được %+v", view.Plans)
	}
	var thấy bool
	for _, l := range view.Plans[0].Lines {
		if l.ID == chặn {
			thấy = true
			if l.Status != StatusDisabled || l.StatusLabel != PlanDisabled || l.Blocking {
				t.Fatalf("dòng đã tắt hiện sai: %+v", l)
			}
		}
	}
	if !thấy {
		t.Fatal("dòng đã tắt biến khỏi màn hình")
	}
	if view.Plans[0].State != PlanServing || view.State != StateActive {
		t.Fatalf("gói còn dòng hiệu lực phải đang dùng, được gói %q key %q", view.Plans[0].State, view.State)
	}
	// Đường danh sách đi cùng một phép.
	views, errViews := ReadViews(db, []KeyFacts{facts}, now)
	if errViews != nil {
		t.Fatalf("đọc view danh sách: %v", errViews)
	}
	if got := views[keyID]; len(got.Plans) != 1 || len(got.Plans[0].Lines) != 2 || got.State != StateActive {
		t.Fatalf("view danh sách lệch view trang key: %+v", got)
	}
	// Cổng chặn không thấy dòng đã tắt.
	chain, errChain := Chain(db, keyID)
	if errChain != nil {
		t.Fatalf("đọc chuỗi: %v", errChain)
	}
	if len(chain) != 1 || len(chain[0].Members) != 1 || chain[0].BlockingLine(now) != nil {
		t.Fatalf("cổng chặn phải còn đúng 1 dòng hiệu lực và không chặn, được %+v", chain)
	}

	// Tắt nốt dòng còn lại: gói vẫn hiện để bật lại, nhưng không phục vụ.
	for _, m := range group.Members {
		if m.ID != chặn {
			if errSet := SetStatus(db, m.ID, StatusDisabled); errSet != nil {
				t.Fatalf("tắt dòng thứ hai: %v", errSet)
			}
		}
	}
	view, errView = BuildView(db, facts, now)
	if errView != nil {
		t.Fatalf("dựng view lần hai: %v", errView)
	}
	if len(view.Plans) != 1 || view.Plans[0].State != PlanDisabled || view.ServingPlan != "" {
		t.Fatalf("gói tắt hết dòng phải còn trên màn hình với nhãn %q, được %+v", PlanDisabled, view.Plans)
	}
	if view.State != StateNoPackage {
		t.Fatalf("key chỉ còn gói đã tắt phải đọc %q như cổng chặn thấy, được %q", StateNoPackage, view.State)
	}
	if chain, _ = Chain(db, keyID); len(chain) != 0 {
		t.Fatalf("cổng chặn còn thấy %d nhóm sau khi tắt hết dòng", len(chain))
	}
}
