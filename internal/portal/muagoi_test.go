package portal

import (
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const giáThử int64 = 1_000_000

// ngườiCóTiền đăng ký một người và nạp ví đủ mua vài gói giá giáThử.
func ngườiCóTiền(t *testing.T, h *harness) (*http.Client, string) {
	t.Helper()
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	userID := h.userID(c)
	if _, err := account.Recharge(h.db, userID, 5*giáThử, account.ReasonRecharge,
		"nap-thu", "test", account.ReferralConfig{}); err != nil {
		t.Fatalf("nạp ví: %v", err)
	}
	return c, userID
}

func (h *harness) đếm(câu string, tham ...any) int {
	h.t.Helper()
	var n int
	if err := h.db.SQL().QueryRow(câu, tham...).Scan(&n); err != nil {
		h.t.Fatalf("%s: %v", câu, err)
	}
	return n
}

// chưaMuaGì canh rằng một lượt mua hỏng không để lại dấu nào: ví nguyên, sổ cái
// chỉ có khoản nạp, không đơn, không dòng hạn mức, số key như trước.
func chưaMuaGì(t *testing.T, h *harness, userID string, sốKey int) {
	t.Helper()
	user, err := account.ByID(h.db, userID)
	if err != nil {
		t.Fatal(err)
	}
	if user.Balance != 5*giáThử {
		t.Errorf("ví còn %d, muốn nguyên %d", user.Balance, 5*giáThử)
	}
	for câu, muốn := range map[string]int{
		`SELECT COUNT(*) FROM credit_ledger`: 1,
		`SELECT COUNT(*) FROM orders`:        0,
		`SELECT COUNT(*) FROM key_packages`:  0,
		`SELECT COUNT(*) FROM keys`:          sốKey,
	} {
		if n := h.đếm(câu); n != muốn {
			t.Errorf("%s = %d, muốn %d", câu, n, muốn)
		}
	}
}

// TestMuaHongThiKhongMatGi: trừ ví, ghi đơn, sinh key và gắn gói hoặc cùng xong,
// hoặc không việc nào xong. Bản trước trừ ví ở một giao dịch và giao hàng ở giao
// dịch khác, nên cơ sở dữ liệu kẹt đúng lúc giao rồi kẹt tiếp lúc hoàn là khách
// mất tiền mà không có gì; hai bẫy dưới đây dựng lại đúng lúc ấy.
func TestMuaHongThiKhongMatGi(t *testing.T) {
	for _, kiểu := range []string{orderNewKey, orderTopup} {
		t.Run(kiểu, func(t *testing.T) {
			h := newHarness(t)
			c, userID := ngườiCóTiền(t, h)
			pkg := h.makePackage("goi co ban", giáThử)
			thân := map[string]any{"package_id": pkg.ID, "kind": kiểu}
			sốKey := 0
			if kiểu == orderTopup {
				thân["key_id"] = h.makeKey(userID, "key san co").ID
				sốKey = 1
			}
			for _, bẫy := range []string{
				`CREATE TRIGGER hong_gan BEFORE INSERT ON key_packages BEGIN SELECT RAISE(ABORT, 'hỏng thử'); END`,
				`CREATE TRIGGER hong_hoan BEFORE UPDATE OF status ON orders BEGIN SELECT RAISE(ABORT, 'hỏng thử'); END`,
			} {
				if _, err := h.db.SQL().Exec(bẫy); err != nil {
					t.Fatal(err)
				}
			}
			if status, body := h.call(c, "POST", "/me/orders", thân, nil); status != http.StatusInternalServerError {
				t.Fatalf("mua lúc bước gắn hỏng trả %d: %v", status, body)
			}
			chưaMuaGì(t, h, userID, sốKey)
		})
	}
}

// TestKhongBanVaoKeyKhongDungDuoc: gói gắn vào một key hết hạn hay bị khoá thì
// mọi lượt gọi vẫn bị từ chối, nên không được thu tiền; và trang phải biết trước
// để nói ra thay vì mời mua.
func TestKhongBanVaoKeyKhongDungDuoc(t *testing.T) {
	for _, ca := range []struct {
		tên     string
		đặt     func(h *harness, id string) error
		cóTrong string
	}{
		{"quá hạn mà chưa ai đóng dấu", func(h *harness, id string) error {
			_, err := h.db.SQL().Exec(`UPDATE keys SET expires_at = ? WHERE id = ?`, store.Now()-1000, id)
			return err
		}, "hết hạn"},
		{"đã đóng dấu hết hạn", func(h *harness, id string) error { return keys.SetStatus(h.db, id, keys.StatusExpired) }, "hết hạn"},
		{"bị tắt", func(h *harness, id string) error { return keys.SetStatus(h.db, id, keys.StatusDisabled) }, "bị khoá"},
		{"bị cấm", func(h *harness, id string) error { return keys.SetStatus(h.db, id, keys.StatusBanned) }, "bị khoá"},
	} {
		t.Run(ca.tên, func(t *testing.T) {
			h := newHarness(t)
			c, userID := ngườiCóTiền(t, h)
			pkg := h.makePackage("goi co ban", giáThử)
			key := h.makeKey(userID, "key hong")
			if _, body := h.call(c, "GET", "/me/keys/detail?id="+key.ID, nil, nil); body["buy_block"] != "" {
				t.Errorf("key đang dùng được mà trang nhận lý do không mua được: %v", body["buy_block"])
			}
			if err := ca.đặt(h, key.ID); err != nil {
				t.Fatal(err)
			}
			status, body := h.call(c, "POST", "/me/orders",
				map[string]any{"package_id": pkg.ID, "kind": orderTopup, "key_id": key.ID}, nil)
			lý, _ := body["error"].(string)
			if status != http.StatusConflict || !strings.Contains(lý, ca.cóTrong) {
				t.Errorf("mua vào key này trả %d %q, muốn 409 nói %q", status, lý, ca.cóTrong)
			}
			chưaMuaGì(t, h, userID, 1)
			if _, body := h.call(c, "GET", "/me/keys/detail?id="+key.ID, nil, nil); body["buy_block"] != lý {
				t.Errorf("trang key nhận %v, muốn đúng câu của đường mua %q", body["buy_block"], lý)
			}
		})
	}
}

// TestMuaGoiKhongRoMaCredential: câu trả lời của lượt mua từng mang nguyên nhóm
// hạn mức, và phạm vi nguồn trong đó là tên tệp đăng nhập có email của tài khoản
// bên thứ ba. Soi thân thô vì chuỗi rò nằm được ở bất kỳ trường nào.
func TestMuaGoiKhongRoMaCredential(t *testing.T) {
	const mãOAuth = "codex-12345678-a@gmail.com-free.json"
	h := newHarness(t)
	c, userID := ngườiCóTiền(t, h)
	pkg, err := plans.CreatePackage(h.db, plans.Package{ID: "pkg_ghim", Name: "goi ghim", Visible: true,
		AllowedRefs: []string{"codex:" + mãOAuth}})
	if err != nil {
		t.Fatal(err)
	}
	tổng, riêng := int64(1000), int64(100)
	if err := plans.ReplaceWindows(h.db, pkg.ID, []plans.Window{
		{Dimension: plans.DimensionToken, TotalAmount: &tổng},
		{Dimension: plans.DimensionToken, TotalAmount: &riêng, ScopeRefs: []string{"codex:" + mãOAuth}},
	}); err != nil {
		t.Fatal(err)
	}
	key := h.makeKey(userID, "key san co")
	for _, thân := range []map[string]any{
		{"package_id": pkg.ID, "kind": orderNewKey},
		{"package_id": pkg.ID, "kind": orderTopup, "key_id": key.ID},
	} {
		status, thô := h.callRaw(c, "POST", "/me/orders", thân, nil)
		if status != http.StatusOK {
			t.Fatalf("mua %v trả %d: %s", thân["kind"], status, thô)
		}
		for _, rò := range []string{mãOAuth, "a@gmail.com", "12345678"} {
			if strings.Contains(thô, rò) {
				t.Errorf("mua %v trả chuỗi %q, tức rò mã credential: %s", thân["kind"], rò, thô)
			}
		}
	}
}
