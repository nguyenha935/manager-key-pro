package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// PHẠM VI MODEL trên đường thật: gói "tổng + riêng cho một model".
//
// testModel là claude-opus-5. Dòng phạm vi claude-opus-* tính cho nó; dòng
// phạm vi gpt-* không tính.

func (h *harness) attachScoped(lines ...plans.Line) {
	h.t.Helper()
	if _, err := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, QuotaMode: plans.ModeLifetime,
		Lines: lines, CreatedBy: "thu",
	}); err != nil {
		h.t.Fatalf("gắn gói có phạm vi: %v", err)
	}
}

func (h *harness) usedOfScope(scope string) int64 {
	h.t.Helper()
	var used int64
	if err := h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE key_id = ? AND scope_models = ?`,
		h.keyID, scope).Scan(&used); err != nil {
		h.t.Fatalf("đọc dòng phạm vi %q: %v", scope, err)
	}
	return used
}

func TestLuotTinhVaoDongTongVaDongCuaModel(t *testing.T) {
	h := newHarness(t)
	tổng, opus, gpt := int64(1_000_000), int64(1_000_000), int64(1_000_000)
	h.attachScoped(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &opus, ScopeModels: []string{"claude-opus-*"}},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &gpt, ScopeModels: []string{"gpt-*"}},
	)
	h.chạyMộtLượt("r1")
	if got := h.usedOfScope(""); got != giáMộtLượt {
		t.Fatalf("dòng tổng nhận %d, muốn %d", got, giáMộtLượt)
	}
	if got := h.usedOfScope(`["claude-opus-*"]`); got != giáMộtLượt {
		t.Fatalf("dòng opus nhận %d, muốn %d", got, giáMộtLượt)
	}
	if got := h.usedOfScope(`["gpt-*"]`); got != 0 {
		t.Fatalf("dòng gpt nhận %d cho một lượt opus", got)
	}
}

// Dòng của model khác đầy không chặn lượt này; dòng của chính model này đầy thì
// gói này không nhận, và lượt rơi xuống gói kế.
func TestDongCuaModelDayThiRoiXuongGoiKe(t *testing.T) {
	h := newHarness(t)
	tổng, gpt := int64(1_000_000), int64(1)
	h.attachScoped(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &gpt, ScopeModels: []string{"gpt-*"}},
	)
	if _, err := h.db.SQL().Exec(`UPDATE key_packages SET used_amount = 1 WHERE key_id = ? AND scope_models <> ''`, h.keyID); err != nil {
		t.Fatalf("đẩy dòng gpt chạm trần: %v", err)
	}
	if raw := h.admit("r1", false, `{"messages":[]}`); đãChặn(raw) {
		t.Fatalf("dòng gpt đầy chặn luôn lượt opus: %s", raw)
	}

	h2 := newHarness(t)
	tổng2, opus2, kế := int64(1_000_000), int64(1), int64(1_000_000)
	h2.attachScoped(
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng2},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &opus2, ScopeModels: []string{"claude-opus-*"}},
	)
	if _, err := h2.db.SQL().Exec(`UPDATE key_packages SET used_amount = 1 WHERE key_id = ? AND scope_models <> ''`, h2.keyID); err != nil {
		t.Fatalf("đẩy dòng opus chạm trần: %v", err)
	}
	if raw := h2.admit("r2", false, `{"messages":[]}`); !đãChặn(raw) {
		t.Fatalf("dòng opus đầy mà lượt opus vẫn qua khi không có gói kế: %s", raw)
	}
	h2.attachCredit(kế)
	h2.chạyMộtLượt("r3")
	var dùngKế int64
	if err := h2.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE key_id = ? AND total_amount = ? AND scope_models = '' AND group_id <> (SELECT group_id FROM key_packages WHERE scope_models <> '' LIMIT 1)`,
		h2.keyID, kế).Scan(&dùngKế); err != nil {
		t.Fatalf("đọc gói kế: %v", err)
	}
	if dùngKế != giáMộtLượt {
		t.Fatalf("gói kế nhận %d, muốn %d", dùngKế, giáMộtLượt)
	}
}

// Gói chỉ có dòng cho model khác không phục vụ lượt này.
func TestGoiChiCoDongModelKhacKhongPhucVu(t *testing.T) {
	h := newHarness(t)
	gpt := int64(1_000_000)
	h.attachScoped(plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &gpt, ScopeModels: []string{"gpt-*"}})
	if raw := h.admit("r1", false, `{"messages":[]}`); !đãChặn(raw) {
		t.Fatalf("gói chỉ có dòng gpt mà phục vụ lượt opus: %s", raw)
	}
}

// RPM CỦA GÓI: hết lượt trong phút thì gói không nhận; còn gói kế thì rơi
// xuống, không còn thì 429 rate_limited.
func TestRPMCuaGoiDuocThiHanh(t *testing.T) {
	h := newHarness(t)
	một := int64(1_000_000)
	if _, err := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, QuotaMode: plans.ModeLifetime,
		Lines:  []plans.Line{{Dimension: plans.DimensionCredit, TotalAmount: &một}},
		PkgRPM: 1, CreatedBy: "thu",
	}); err != nil {
		t.Fatalf("gắn gói rpm 1: %v", err)
	}
	if raw := h.admit("r1", false, `{"messages":[]}`); đãChặn(raw) {
		t.Fatalf("lượt đầu bị chặn: %s", raw)
	}
	if raw := h.admit("r2", false, `{"messages":[]}`); !đãChặn(raw) {
		t.Fatalf("gói rpm 1 nhận lượt thứ hai trong cùng phút: %s", raw)
	}
	if row := h.requestRow("r2"); row.ErrorCode != string(outcome.CodeRateLimited) {
		t.Fatalf("mã lỗi %q, muốn %q", row.ErrorCode, outcome.CodeRateLimited)
	}
	h.attachCredit(một)
	if raw := h.admit("r3", false, `{"messages":[]}`); đãChặn(raw) {
		t.Fatalf("gói rpm đầy mà không rơi xuống gói kế: %s", raw)
	}
}
