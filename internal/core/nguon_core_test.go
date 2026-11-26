package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// PHẠM VI NGUỒN trên đường thật.

func (h *harness) chạyTrên(id, cred string, candidates ...map[string]any) {
	h.t.Helper()
	raw := h.admit(id, false, `{"messages":[]}`)
	if đãChặn(raw) {
		h.t.Fatalf("lượt %s bị chặn: %s", id, raw)
	}
	resp, refusal := h.pickVớiVé(raw, "codex", candidates...)
	// Không cắt gì thì plugin trả AuthID rỗng để máy chủ tự chọn; với đúng một
	// ứng viên, máy chủ chỉ có thể chọn chính nó.
	chọn := resp.AuthID
	if chọn == "" && refusal == nil && len(candidates) == 1 {
		chọn, _ = candidates[0]["ID"].(string)
	}
	if refusal != nil || chọn != cred {
		h.t.Fatalf("lượt %s chọn %q (từ chối %+v), muốn %q", id, resp.AuthID, refusal, cred)
	}
	h.picked(id, cred)
	h.body(id, 200, thânXong)
}

func (h *harness) usedOfRefs(refs string) int64 {
	h.t.Helper()
	var used int64
	if err := h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE key_id = ? AND scope_refs = ?`,
		h.keyID, refs).Scan(&used); err != nil {
		h.t.Fatalf("đọc dòng nguồn %q: %v", refs, err)
	}
	return used
}

// Dòng theo nguồn chỉ tính khi lượt chạy trên nguồn của nó; dòng chung tính mọi
// lượt. Dòng nguồn KHÔNG cấm chạy nguồn khác.
func TestDongTheoNguonChiTinhKhiChayTrenNguonDo(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	chung, riêng := int64(1_000_000), int64(1_000_000)
	h.attachScoped(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &chung},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &riêng, ScopeRefs: []string{"codex:" + credA}},
	)
	h.chạyTrên("r1", credA, ứngViên(credA, "codex"))
	h.chạyTrên("r2", credB, ứngViên(credB, "codex"))
	if got := h.usedOfRefs(""); got != 2*giáMộtLượt {
		t.Fatalf("dòng chung nhận %d, muốn %d", got, 2*giáMộtLượt)
	}
	if got := h.usedOfRefs(`["codex:` + credA + `"]`); got != giáMộtLượt {
		t.Fatalf("dòng nguồn credA nhận %d, muốn đúng một lượt %d", got, giáMộtLượt)
	}
}

// Dòng nguồn đầy loại đúng nguồn của nó: lượt kế đi nguồn khác.
func TestDongNguonDayThiLoaiNguonDo(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	chung, riêng := int64(1_000_000), int64(1)
	h.attachScoped(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &chung},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &riêng, ScopeRefs: []string{"codex:" + credA}},
	)
	if _, err := h.db.SQL().Exec(`UPDATE key_packages SET used_amount = 1 WHERE key_id = ? AND scope_refs <> ''`, h.keyID); err != nil {
		t.Fatal(err)
	}
	h.chạyTrên("r1", credB, ứngViên(credA, "codex"), ứngViên(credB, "codex"))
}

// Nguồn được dùng của grant là phép CẤM: lượt chỉ chạy trên nguồn ấy.
func TestNguonDuocDungCamNguonKhac(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	tổng := int64(1_000_000)
	if _, err := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, QuotaMode: plans.ModeLifetime,
		Lines:   []plans.Line{{Dimension: plans.DimensionCredit, TotalAmount: &tổng}},
		PkgRefs: []string{"codex:" + credB}, CreatedBy: "thu",
	}); err != nil {
		t.Fatal(err)
	}
	raw := h.admit("r1", false, `{"messages":[]}`)
	phạmVi, ok := request.ParseScope(tiêuĐềTừCổngNhận(t, raw))
	if !ok || len(phạmVi.Refs) != 1 || phạmVi.Refs[0] != "codex:"+credB {
		t.Fatalf("vé mang phạm vi %v, muốn đúng codex:%s", phạmVi.Refs, credB)
	}
	resp, refusal := h.pickVớiVé(raw, "codex", ứngViên(credA, "codex"), ứngViên(credB, "codex"))
	if refusal != nil || resp.AuthID != credB {
		t.Fatalf("chọn %q (từ chối %+v), muốn %q", resp.AuthID, refusal, credB)
	}
}

// TRẦN TRÊN NGUỒN tính chung mọi key: credential đã chạm trần bị loại ở bước
// chọn; mọi credential chạm trần thì từ chối bằng mã riêng.
func TestTranTrenNguonLoaiCredentialDaCham(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	h.attachCredit(1_000_000_000)
	h.chạyTrên("r1", credA, ứngViên(credA, "codex"))
	if err := plans.SetSourceCap(h.db, plans.SourceCap{Ref: "codex:" + credA,
		Dimension: plans.DimensionCredit, Amount: giáMộtLượt, WindowHours: 24}); err != nil {
		t.Fatal(err)
	}
	h.chạyTrên("r2", credB, ứngViên(credA, "codex"), ứngViên(credB, "codex"))

	if err := plans.SetSourceCap(h.db, plans.SourceCap{Ref: "codex",
		Dimension: plans.DimensionRequest, Amount: 2, WindowHours: 24}); err != nil {
		t.Fatal(err)
	}
	raw := h.admit("r3", false, `{"messages":[]}`)
	_, refusal := h.pickVớiVé(raw, "codex", ứngViên(credA, "codex"), ứngViên(credB, "codex"))
	if refusal == nil || refusal.Code != outcome.CodeSourceCapReached {
		t.Fatalf("mọi credential chạm trần mà không từ chối bằng %q: %+v", outcome.CodeSourceCapReached, refusal)
	}
	if d, ok := h.settlement("r2", money.AttemptKeyServed); !ok || d.AuthID != credB {
		t.Fatalf("lượt hai chốt trên %q, muốn %q", d.AuthID, credB)
	}
}

// Trần trên nguồn tính credit theo giá gốc, trước hệ số của key.
func TestTranTrenNguonTinhGiaGoc(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.attachCredit(1_000_000_000)
	h.setMult(pricing.ScopeKey, h.keyID, 3)
	h.chạyTrên("r1", credA, ứngViên(credA, "codex"))
	used, err := plans.SourceCapUsed(h.db, plans.SourceCap{Ref: "codex:" + credA,
		Dimension: plans.DimensionCredit, Amount: 1, WindowHours: 24}, store.Now())
	if err != nil {
		t.Fatal(err)
	}
	if used != giáMộtLượt {
		t.Fatalf("trần đo được %d, muốn giá gốc %d (không nhân hệ số key)", used, giáMộtLượt)
	}
}

// Nhóm chỉ có dòng theo nguồn: lượt chỉ được chạy trên nguồn của dòng còn chỗ,
// để lượt nào cũng có một dòng đếm.
func TestNhomChiCoDongNguonChiChayTrenNguonDo(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	riêng := int64(1_000_000)
	h.attachScoped(plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &riêng,
		ScopeRefs: []string{"codex:" + credA}})
	raw := h.admit("r1", false, `{"messages":[]}`)
	phạmVi, ok := request.ParseScope(tiêuĐềTừCổngNhận(t, raw))
	if !ok || len(phạmVi.Refs) != 1 || phạmVi.Refs[0] != "codex:"+credA {
		t.Fatalf("vé mang phạm vi %v, muốn đúng codex:%s", phạmVi.Refs, credA)
	}
}

// Gán credential cho gói (package_credentials) VẪN chạy, và chạy CÙNG nguồn
// được dùng của grant: lượt chỉ đi trên giao của hai tập.
func TestGanCredentialChoGoiVanChayCungNguonDuocDung(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	h.gieoCredential(credC, "codex")
	gắnGóiGánVàNguồn(h, "ab", []string{credA, credB}, []string{"codex:" + credB, "codex:" + credC})
	h.chạyTrên("r1", credB, ứngViên(credC, "codex"), ứngViên(credA, "codex"), ứngViên(credB, "codex"))

	// credC được grant cho dùng nhưng KHÔNG gán cho gói: máy chủ chỉ đưa ra mỗi
	// credC thì lượt không được chạy trên nó.
	raw := h.admit("r2", false, `{"messages":[]}`)
	if đãChặn(raw) {
		t.Fatalf("r2 bị chặn ở cổng nhận: %s", raw)
	}
	if resp, refusal := h.pickVớiVé(raw, "codex", ứngViên(credC, "codex")); refusal == nil {
		t.Fatalf("r2 chạy trên %q, credential không gán cho gói", resp.AuthID)
	}
}

// Giao rỗng: gói gán credA nhưng grant chỉ cho credB thì gói không phục vụ được,
// và mã là mã của tầng gói, không phải hết hạn mức.
func TestGanCredentialChoGoiGiaoRongVoiNguonDuocDungThiTraMaTangGoi(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	gắnGóiGánVàNguồn(h, "a", []string{credA}, []string{"codex:" + credB})
	raw := h.admit("req-giao", false, `{"messages":[]}`)
	if !đãChặn(raw) {
		t.Fatalf("phải chặn vì giao hai tập rỗng: %s", raw)
	}
	if mã := h.requestRow("req-giao").ErrorCode; mã != string(outcome.CodePackageNoCredential) {
		t.Fatalf("mã từ chối %q, muốn %q", mã, outcome.CodePackageNoCredential)
	}
}

func gắnGóiGánVàNguồn(h *harness, tên string, gán []string, nguồn []string) {
	h.t.Helper()
	pkg, err := plans.CreatePackage(h.db, plans.Package{ID: "pkg_" + tên, Name: tên, Visible: true})
	if err != nil {
		h.t.Fatalf("tạo gói: %v", err)
	}
	creds := make([]plans.Credential, 0, len(gán))
	for _, id := range gán {
		creds = append(creds, plans.Credential{PackageID: pkg.ID, AccountRef: "codex:" + id,
			CapDimension: plans.DimensionToken, CapAmount: 1_000_000})
	}
	if err := plans.ReplaceCredentials(h.db, pkg.ID, creds); err != nil {
		h.t.Fatalf("gán credential cho gói: %v", err)
	}
	tổng := int64(1_000_000_000)
	if _, err := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, PackageID: pkg.ID, QuotaMode: plans.ModeLifetime,
		GroupPriority: 10, CreatedBy: "thu", PkgRefs: nguồn,
		Lines: []plans.Line{{Dimension: plans.DimensionCredit, TotalAmount: &tổng}},
	}); err != nil {
		h.t.Fatalf("gắn gói: %v", err)
	}
}
