package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// CẤU HÌNH HOA HỒNG CỦA BẢN TRƯỚC (người vận hành yêu cầu 2026-10-06).
//
// Bản thật mang chế độ percent, tầng [10,3,1] dưới tên khoá của bản v0.2.0, còn
// mã đọc tên dấu chấm, nên hoa hồng bị coi là tắt.

// cấuHìnhCũ là đúng bốn giá trị đo được trên bản thật.
var cấuHìnhCũ = map[string]string{
	"referral_mode": "percent", "referral_tiers": "[10,3,1]",
	"referral_fixed_credit": "1000000", "referral_qualify_recharge": "10000000",
}

func đếmKhoáCũ(t *testing.T, app *App) int {
	t.Helper()
	var n int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM settings WHERE key IN
		('referral_mode','referral_tiers','referral_fixed_credit','referral_qualify_recharge')`).Scan(&n); err != nil {
		t.Fatalf("đếm khoá cũ: %v", err)
	}
	return n
}

func diTrú(t *testing.T, app *App) string {
	t.Helper()
	note, err := MigrateReferralLegacy(app.DB)
	if err != nil {
		t.Fatalf("di trú: %v", err)
	}
	return note
}

// TestDiTruHoaHongCu: bốn khoá cũ sang đúng bốn khoá mã đọc, khoá cũ bị dọn, và
// lần khởi động sau không làm gì nữa.
func TestDiTruHoaHongCu(t *testing.T) {
	app := newTestApp(t)
	gieoCàiĐặt(t, app, cấuHìnhCũ)
	if note := diTrú(t, app); !strings.Contains(note, "di trú cấu hình hoa hồng") {
		t.Fatalf("lần đầu nói %q", note)
	}
	cfg, err := referralConfig(app)
	if err != nil {
		t.Fatalf("đọc cấu hình: %v", err)
	}
	if cfg.Mode != account.ReferralPercent || len(cfg.Tiers) != 3 || cfg.Tiers[0] != 10 ||
		cfg.Tiers[1] != 3 || cfg.Tiers[2] != 1 || cfg.FixedCredit != 1000000 || cfg.QualifyRecharge != 10000000 {
		t.Fatalf("cấu hình sau di trú = %+v", cfg)
	}
	if n := đếmKhoáCũ(t, app); n != 0 {
		t.Fatalf("còn %d khoá cũ sau di trú", n)
	}
	if note := diTrú(t, app); note != "" {
		t.Fatalf("lần khởi động sau vẫn làm việc: %q", note)
	}
}

// TestDiTruHoaHongCuKhongDeCauHinhDaDat: người vận hành đã lưu trên màn hình thì
// cấu hình ấy thắng, khoá cũ chỉ bị dọn.
func TestDiTruHoaHongCuKhongDeCauHinhDaDat(t *testing.T) {
	app := newTestApp(t)
	gieoCàiĐặt(t, app, cấuHìnhCũ)
	if status, body := call(t, app, "POST", "/referral/config",
		[]byte(`{"referral_mode":"fixed","referral_tiers":[],"referral_fixed_credit":500000}`)); status != http.StatusOK {
		t.Fatalf("lưu cấu hình trên màn hình trả %d %s", status, body)
	}
	diTrú(t, app)
	cfg, _ := referralConfig(app)
	if cfg.Mode != account.ReferralFixed || cfg.FixedCredit != 500000 || len(cfg.Tiers) != 0 {
		t.Fatalf("di trú đè cấu hình đã đặt: %+v", cfg)
	}
	if n := đếmKhoáCũ(t, app); n != 0 {
		t.Fatalf("còn %d khoá cũ", n)
	}
}

// TestDiTruHoaHongCuSaiThiGiuNguyen: giá trị cũ không qua phép kiểm của màn hình
// thì không được chuyển, và khoá cũ ở lại để còn đọc được.
func TestDiTruHoaHongCuSaiThiGiuNguyen(t *testing.T) {
	for tên, sai := range map[string]map[string]string{
		"tầng quá 100 phần trăm": {"referral_mode": "percent", "referral_tiers": "[150,3]"},
		"tầng không đọc":         {"referral_mode": "percent", "referral_tiers": "mười"},
		"chế độ lạ":              {"referral_mode": "bonus", "referral_tiers": "[10]"},
		"tiền âm":                {"referral_mode": "fixed", "referral_fixed_credit": "-5"},
	} {
		t.Run(tên, func(t *testing.T) {
			app := newTestApp(t)
			gieoCàiĐặt(t, app, sai)
			if note := diTrú(t, app); !strings.Contains(note, "giữ nguyên khoá cũ") {
				t.Fatalf("di trú nói %q", note)
			}
			if cfg, _ := referralConfig(app); cfg.Mode != "" || len(cfg.Tiers) != 0 {
				t.Fatalf("giá trị sai vẫn được chuyển: %+v", cfg)
			}
			if n := đếmKhoáCũ(t, app); n != len(sai) {
				t.Fatalf("còn %d khoá cũ, muốn %d", n, len(sai))
			}
		})
	}
}

// TestDiTruHoaHongCuTraTienThat: sau di trú, khoản nạp thật của tuyến dưới trả
// hoa hồng theo đúng bảng tầng: C nạp $10, B (trực tiếp) nhận 10%, A nhận 3%.
func TestDiTruHoaHongCuTraTienThat(t *testing.T) {
	app := newTestApp(t)
	gieoCàiĐặt(t, app, cấuHìnhCũ)
	diTrú(t, app)
	tạo := func(tên, cha string) string {
		u, err := account.Create(app.DB, account.CreateUserInput{Username: tên, ReferredBy: cha})
		if err != nil {
			t.Fatalf("tạo %s: %v", tên, err)
		}
		return u.ID
	}
	a := tạo("tang_tren", "")
	b := tạo("gioi_thieu", a)
	c := tạo("tuyen_duoi", b)
	if status, body := call(t, app, "POST", "/users/recharge",
		[]byte(`{"user_id":"`+c+`","amount":10000000}`)); status != http.StatusOK {
		t.Fatalf("nạp tiền trả %d %s", status, body)
	}
	for người, muốn := range map[string]int64{b: 1000000, a: 300000} {
		var nhận int64
		if err := app.DB.SQL().QueryRow(`SELECT COALESCE(SUM(reward), 0) FROM referral_earnings
			WHERE user_id = ? AND from_user_id = ?`, người, c).Scan(&nhận); err != nil {
			t.Fatalf("đọc hoa hồng: %v", err)
		}
		if nhận != muốn {
			t.Errorf("%s nhận %d micro, muốn %d", người, nhận, muốn)
		}
	}
}
