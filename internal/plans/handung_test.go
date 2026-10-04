package plans

import (
	"errors"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// HẠN DÙNG CỦA GÓI. Chu kỳ là nhịp ĐẶT LẠI hạn mức; hạn dùng là lúc gói thôi
// phục vụ. Bản trước vứt hạn dùng đi với gói đặt lại theo chu kỳ, nên gói ghi
// 3 ngày bán ra là dùng mãi (đo được 1 grant như vậy trên bản thật ngày
// 2026-10-05), và nút dời hạn trên dòng chu kỳ trả "không tìm thấy".

func đếmSổ(t *testing.T, db *store.DB, lineID, action string) int {
	t.Helper()
	var n int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM quota_ledger WHERE key_package_id = ? AND action = ?`,
		lineID, action).Scan(&n); err != nil {
		t.Fatalf("đếm sổ %s: %v", action, err)
	}
	return n
}

// TestGoiChuKyCoHanDung: gói đặt lại mỗi giờ, hạn dùng 90 phút. Trước hạn gói
// phục vụ và hứa lần đặt lại kế; từ lần đặt lại rơi vào sau hạn thì không hứa
// nữa; quá hạn thì cổng chặn, nhãn nói "Hết hạn" chứ không "Hết hạn mức", và
// lượt làm mới không mở thêm cửa sổ nào từ hạn trở đi.
func TestGoiChuKyCoHanDung(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_han")
	group, errAttach := Attach(db, AttachInput{
		KeyID: "key_han", UserID: userID, QuotaMode: ModeRolling,
		GroupPriority: DefaultPriority, ValidUntil: store.Now() + 90*60*1000,
		Lines:     []Line{{Dimension: DimensionRequest, TotalAmount: amount(5), WindowHours: 1}},
		CreatedBy: "kiểm thử",
	})
	if errAttach != nil {
		t.Fatalf("gắn gói: %v", errAttach)
	}
	line := lineOf(t, group, DimensionRequest)
	if line.ValidUntil <= 0 {
		t.Fatalf("gói chu kỳ có hạn dùng mà dòng gắn ra không có hạn: valid_until = %d", line.ValidUntil)
	}
	start, deadline := line.CycleStart, line.ValidUntil

	if got := line.ReopensAt(start + 10*60*1000); got != start+hourMillis {
		t.Fatalf("trong cửa sổ đầu, lần đặt lại = %d, mong %d", got, start+hourMillis)
	}
	if got := line.ReopensAt(start + 70*60*1000); got != 0 {
		t.Fatalf("cửa sổ kế mở sau hạn dùng mà vẫn hứa đặt lại lúc %d", got)
	}

	trước := start + 30*60*1000
	if chain, err := EligibleChain(db, "key_han", trước); err != nil || len(chain) != 1 {
		t.Fatalf("trước hạn dùng gói phải phục vụ: %d nhóm, lỗi %v", len(chain), err)
	}

	sau := deadline + 2*hourMillis
	if errRenew := RenewDue(db, "key_han", sau); errRenew != nil {
		t.Fatalf("làm mới chu kỳ: %v", errRenew)
	}
	// Cửa sổ duy nhất đóng TRƯỚC hạn là cửa sổ đầu, nên đúng một dấu mốc.
	if n := đếmSổ(t, db, line.ID, ActionCycle); n != 1 {
		t.Fatalf("có %d dấu mốc chu kỳ, mong 1: không mở cửa sổ nào từ hạn dùng trở đi", n)
	}
	// Cổng chặn phải tự suy từ hạn dùng, KHÔNG chờ lượt dọn cột trạng thái:
	// lúc này dòng vẫn mang dấu 'active'.
	if st := mustLoad(t, db, line.ID).Status; st != StatusActive {
		t.Fatalf("trước lượt dọn, trạng thái là %q, mong %q", st, StatusActive)
	}
	if chain, err := EligibleChain(db, "key_han", sau); err != nil || len(chain) != 0 {
		t.Fatalf("quá hạn dùng mà cổng vẫn cho %d nhóm phục vụ (lỗi %v)", len(chain), err)
	}
	if lines, err := Eligible(db, "key_han", sau); err != nil || len(lines) != 0 {
		t.Fatalf("quá hạn dùng mà còn %d dòng dùng được (lỗi %v)", len(lines), err)
	}
	if errMark := MarkStates(db, "key_han", sau); errMark != nil {
		t.Fatalf("tính lại trạng thái: %v", errMark)
	}
	if st := mustLoad(t, db, line.ID).Status; st != StatusExpired {
		t.Fatalf("quá hạn dùng mà trạng thái là %q, mong %q", st, StatusExpired)
	}

	groups, errChain := Chain(db, "key_han")
	if errChain != nil {
		t.Fatalf("đọc chuỗi gói: %v", errChain)
	}
	views := PlansAt(groups, sau)
	if len(views) != 1 {
		t.Fatalf("có %d gói trên màn hình, mong 1", len(views))
	}
	v := views[0]
	if v.State != PlanExpired || v.ValidUntil != deadline || v.ReopensAt != 0 || v.BlockedBy != "" {
		t.Fatalf("gói quá hạn hiện State=%q ValidUntil=%d ReopensAt=%d BlockedBy=%q",
			v.State, v.ValidUntil, v.ReopensAt, v.BlockedBy)
	}
	for _, l := range v.Lines {
		if l.Blocking {
			t.Fatal("gói hết hạn mà vẫn có dòng mang dấu đang chặn, tức bảo người đọc nạp thêm")
		}
	}
	if st := KeyState(KeyFacts{ID: "key_han", Status: "active", ExpiresAt: -1}, views, sau); st != StateExpired {
		t.Fatalf("mọi gói đều hết hạn mà key ghi %q, mong %q", st, StateExpired)
	}
}

// TestDoiHanDungCaGoi: hạn dùng đặt cho CẢ gói, chạy với gói đặt lại theo chu
// kỳ, mở lại gói đã hết hạn, để dấu ở sổ từng dòng, và không chạm gói khác.
func TestDoiHanDungCaGoi(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_doi")
	chuKy := attachGroup(t, db, "key_doi", userID, ModeRolling, 100,
		Line{Dimension: DimensionRequest, TotalAmount: amount(5), WindowHours: 24},
		Line{Dimension: DimensionToken, TotalAmount: amount(9000), WindowHours: 24})
	motLan := attachGroup(t, db, "key_doi", userID, ModeLifetime, 200,
		Line{Dimension: DimensionCredit, TotalAmount: amount(1000)})
	now := store.Now()

	if err := SetPlanDeadline(db, "key_doi", chuKy.ID, now-hourMillis, "admin"); err != nil {
		t.Fatalf("đặt hạn dùng cho gói chu kỳ: %v", err)
	}
	if err := MarkStates(db, "key_doi", now); err != nil {
		t.Fatalf("tính lại trạng thái: %v", err)
	}
	for _, m := range chuKy.Members {
		if row := mustLoad(t, db, m.ID); row.ValidUntil != now-hourMillis || row.Status != StatusExpired {
			t.Fatalf("dòng %s sau khi rút hạn: valid_until %d status %q", m.Dimension, row.ValidUntil, row.Status)
		}
	}
	if row := mustLoad(t, db, motLan.Members[0].ID); row.ValidUntil > 0 || row.Status != StatusActive {
		t.Fatalf("đặt hạn một gói mà gói kia đổi: valid_until %d status %q", row.ValidUntil, row.Status)
	}

	if err := SetPlanDeadline(db, "key_doi", chuKy.ID, now+48*hourMillis, "admin"); err != nil {
		t.Fatalf("dời hạn dùng ra sau: %v", err)
	}
	for _, m := range chuKy.Members {
		row := mustLoad(t, db, m.ID)
		if row.Status != StatusActive || row.ValidUntil != now+48*hourMillis {
			t.Fatalf("dời hạn ra sau mà dòng %s là %q, hạn %d", m.Dimension, row.Status, row.ValidUntil)
		}
		if n := đếmSổ(t, db, m.ID, ActionAdminExtend); n != 2 {
			t.Fatalf("dòng %s có %d dấu dời hạn trong sổ, mong 2", m.Dimension, n)
		}
	}

	if err := SetPlanDeadline(db, "key_doi", chuKy.ID, 0, "admin"); err != nil {
		t.Fatalf("bỏ hạn dùng: %v", err)
	}
	if row := mustLoad(t, db, chuKy.Members[0].ID); row.ValidUntil != NoDeadline {
		t.Fatalf("bỏ hạn mà valid_until = %d, mong %d", row.ValidUntil, NoDeadline)
	}

	if err := SetPlanDeadline(db, "key_doi", "grp_khong_co", now, "admin"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("gói không có trên key trả %v, mong ErrNotFound", err)
	}
	if err := Remove(db, "key_doi", motLan.ID); err != nil {
		t.Fatalf("gỡ gói: %v", err)
	}
	if err := SetPlanDeadline(db, "key_doi", motLan.ID, now, "admin"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("gói đã gỡ trả %v, mong ErrNotFound", err)
	}
}

// TestNhanChuKyNoiNhipDatLai: chữ dưới tên dòng nói đó là nhịp đặt lại, không
// đọc ra được như hạn dùng của gói.
func TestNhanChuKyNoiNhipDatLai(t *testing.T) {
	for giờ, muốn := range map[int64]string{
		0: "Hạn mức cả gói", 1: "Hạn mức mỗi giờ", 5: "Hạn mức mỗi 5 giờ",
		24: "Hạn mức mỗi ngày", 72: "Hạn mức mỗi 3 ngày",
		720: "Hạn mức mỗi tháng", 1440: "Hạn mức mỗi 2 tháng",
	} {
		if got := PeriodLabel(giờ); got != muốn {
			t.Errorf("PeriodLabel(%d) = %q, mong %q", giờ, got, muốn)
		}
	}
}

// TestSameOfferChiSoNoiDung: phần trưng bày đổi thì vẫn cùng một lời chào hàng;
// đổi bất kỳ thứ gì người mua nhận được thì là gói khác.
func TestSameOfferChiSoNoiDung(t *testing.T) {
	gốc := Package{Name: "Pro", Description: "a", PriceCredit: 50, DurationDays: 30, RPM: 60,
		Visible: true, AllowedModels: []string{"b", "a"}, IPAllowlist: []string{"1.1.1.1"},
		LogMode: "normal", BindingMode: "cpa", BindingStrategy: "priority"}
	dòng := []Window{
		{Dimension: DimensionCredit, TotalAmount: amount(1000), WindowHours: 24},
		{Dimension: DimensionRequest, WindowHours: 5},
	}
	cred := []Credential{{AccountRef: "codex:x", CapDimension: DimensionToken, CapAmount: 9, CapWindowHours: 24}}

	trưngBày := gốc
	trưngBày.Name, trưngBày.Description, trưngBày.Visible = "Pro mới", "b", false
	trưngBày.MaxPerUser, trưngBày.StockTotal, trưngBày.SellUntil = amount(1), amount(0), 99
	trưngBày.AllowedModels = []string{"a", "b"}
	đảoDòng := []Window{dòng[1], dòng[0]}
	credMặcĐịnh := []Credential{{AccountRef: " codex:x", CapDimension: DimensionToken, CapAmount: 9,
		CapWindowHours: 24, CapScope: ScopePerBuyer}}
	if !SameOffer(gốc, dòng, cred, trưngBày, đảoDòng, credMặcĐịnh) {
		t.Fatal("chỉ đổi phần trưng bày, thứ tự dòng và cách viết phạm vi mặc định mà bị coi là gói khác")
	}

	khác := map[string]func(*Package, *[]Window, *[]Credential){
		"giá":          func(p *Package, _ *[]Window, _ *[]Credential) { p.PriceCredit++ },
		"thời hạn":     func(p *Package, _ *[]Window, _ *[]Credential) { p.DurationDays++ },
		"rate limit":   func(p *Package, _ *[]Window, _ *[]Credential) { p.RPM++ },
		"model":        func(p *Package, _ *[]Window, _ *[]Credential) { p.AllowedModels = []string{"a"} },
		"IP":           func(p *Package, _ *[]Window, _ *[]Credential) { p.IPAllowlist = nil },
		"chế độ log":   func(p *Package, _ *[]Window, _ *[]Credential) { p.LogMode = "full" },
		"cách gán":     func(p *Package, _ *[]Window, _ *[]Credential) { p.BindingMode = "plugin" },
		"chiến lược":   func(p *Package, _ *[]Window, _ *[]Credential) { p.BindingStrategy = "round-robin" },
		"trừ ví":       func(p *Package, _ *[]Window, _ *[]Credential) { p.OverflowToWallet = true },
		"trần dòng":    func(_ *Package, w *[]Window, _ *[]Credential) { (*w)[0].TotalAmount = amount(1001) },
		"chu kỳ dòng":  func(_ *Package, w *[]Window, _ *[]Credential) { (*w)[1].WindowHours = 6 },
		"bỏ dòng":      func(_ *Package, w *[]Window, _ *[]Credential) { *w = (*w)[:1] },
		"trần cred":    func(_ *Package, _ *[]Window, c *[]Credential) { (*c)[0].CapAmount = 10 },
		"phạm vi cred": func(_ *Package, _ *[]Window, c *[]Credential) { (*c)[0].CapScope = ScopeShared },
		"bỏ cred":      func(_ *Package, _ *[]Window, c *[]Credential) { *c = nil },
	}
	for tên, đổi := range khác {
		p := gốc
		w := append([]Window(nil), dòng...)
		c := append([]Credential(nil), cred...)
		đổi(&p, &w, &c)
		if SameOffer(gốc, dòng, cred, p, w, c) {
			t.Errorf("đổi %s mà vẫn coi là cùng một gói", tên)
		}
	}
}

// TestUpdateListingChiChoGoiDangBan: sửa tại chỗ giữ mã gói, và không đụng được
// gói đã ngừng bán (bật hiển thị cho nó là đưa gói chết trở lại quầy).
func TestUpdateListingChiChoGoiDangBan(t *testing.T) {
	db := newTestDB(t)
	p, err := CreatePackage(db, Package{Name: "Mint", PriceCredit: 0, DurationDays: 3, Visible: true})
	if err != nil {
		t.Fatalf("tạo gói: %v", err)
	}
	sửa := p
	sửa.Name, sửa.Visible, sửa.StockTotal = "Mint 50$", false, amount(10)
	if err := UpdateListing(db, p.ID, sửa); err != nil {
		t.Fatalf("sửa tại chỗ: %v", err)
	}
	đọc, err := GetPackage(db, p.ID)
	if err != nil {
		t.Fatalf("đọc lại gói: %v", err)
	}
	if đọc.Name != "Mint 50$" || đọc.Visible || đọc.StockTotal == nil || *đọc.StockTotal != 10 || đọc.DurationDays != 3 {
		t.Fatalf("sau khi sửa tại chỗ: %+v", đọc)
	}
	if err := RetirePackage(db, p.ID, 0); err != nil {
		t.Fatalf("cho ngừng bán: %v", err)
	}
	sửa.Visible = true
	if err := UpdateListing(db, p.ID, sửa); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("sửa tại chỗ gói đã ngừng bán trả %v, mong ErrNotFound", err)
	}
}
