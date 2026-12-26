package core

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/history"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/usage"
)

const mộtNgày = int64(24 * 3600_000)

// lùi đẩy mọi mốc thời gian của lịch sử đang có về trước ngày.
func (h *harness) lùi(ngày int64) {
	h.t.Helper()
	for _, câu := range []string{
		`UPDATE requests SET started_at = started_at - ?1, finalized_at = finalized_at - ?1`,
		`UPDATE settlements SET settled_at = settled_at - ?1`,
		`UPDATE attempts SET requested_at = requested_at - ?1, received_at = received_at - ?1`,
		`UPDATE quota_ledger SET created_at = created_at - ?1`,
	} {
		if _, err := h.db.SQL().Exec(câu, ngày*mộtNgày); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h *harness) dọn() history.Report {
	h.t.Helper()
	r, err := history.Sweep(context.Background(), h.db, store.Now(), func(context.Context) bool { return true })
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func (h *harness) đếm(câu string) (n int64) {
	h.t.Helper()
	if err := h.db.SQL().QueryRow(câu).Scan(&n); err != nil {
		h.t.Fatalf("%s: %v", câu, err)
	}
	return n
}

// từTrướcTớiNay gom mọi con số không gắn với một khoảng thời gian: ô đầu trang Tổng quan,
// lượt của từng credential, model phục vụ không công, tổng của key, và phần đã dùng dưới
// các trần trọn đời.
func (h *harness) từTrướcTớiNay() map[string]any {
	h.t.Helper()
	ra := map[string]any{}
	trang := &api.App{DB: h.db}
	for _, đường := range []string{"/stats", "/cpa/auths", "/pricing/unpriced"} {
		raw, err := trang.Dispatch("GET", đường, nil)
		if err != nil {
			h.t.Fatal(err)
		}
		var vỏ struct {
			Result struct{ Body []byte } `json:"result"`
		}
		var thân any
		if err := json.Unmarshal(raw, &vỏ); err != nil {
			h.t.Fatal(err)
		}
		if err := json.Unmarshal(vỏ.Result.Body, &thân); err != nil {
			h.t.Fatalf("%s: %v", đường, err)
		}
		ra[đường] = thân
	}
	báo, err := usage.Report(h.db, usage.Input{KeyID: h.keyID, Range: "90d"})
	if err != nil {
		h.t.Fatal(err)
	}
	ra["request của key"], ra["lượt cuối của key"] = báo["all_time"], báo["latest_at"]
	nhóm := h.đọcChuỗi(`SELECT group_id FROM key_packages ORDER BY created_at LIMIT 1`)
	for _, đơnVị := range []string{plans.DimensionToken, plans.DimensionRequest, plans.DimensionCredit} {
		key, err := scheduler.BindingUsage(h.db, h.keyID, scheduler.Binding{AccountRef: "claude:a", CapDimension: đơnVị})
		if err != nil {
			h.t.Fatal(err)
		}
		gói, err := plans.CredentialUsage(h.db, nhóm, plans.Credential{AccountRef: "claude:claude:a", CapDimension: đơnVị})
		if err != nil {
			h.t.Fatal(err)
		}
		ra["trần trọn đời theo "+đơnVị] = [2]int64{key, gói}
	}
	ra["số dư"], ra["đã dùng"] = h.balance(), h.usedAmount()
	return ra
}

func (h *harness) đọcChuỗi(câu string) (s string) {
	h.t.Helper()
	if err := h.db.SQL().QueryRow(câu).Scan(&s); err != nil {
		h.t.Fatalf("%s: %v", câu, err)
	}
	return s
}

// sổKhớp canh bất biến của sổ hạn mức trên gói trọn đời: phần đã dùng bằng tổng sổ.
func (h *harness) sổKhớp(lúc string) {
	h.t.Helper()
	if lệch := h.đếm(`SELECT COUNT(*) FROM key_packages kp WHERE used_amount <> (
		SELECT COALESCE(SUM(delta), 0) FROM quota_ledger q WHERE q.key_package_id = kp.id
		   AND q.action NOT IN ('admin_replenish', 'order_topup'))`); lệch != 0 {
		h.t.Errorf("%s: %d dòng gói lệch sổ hạn mức", lúc, lệch)
	}
}

// chạyMột cho một lượt chat đi trọn đường, từ cổng nhận tới bản ghi mức dùng.
func (h *harness) chạyMột(id string, ra int64) {
	h.t.Helper()
	h.admit(id, true, `{"messages":[]}`)
	h.picked(id, "claude:a")
	h.chunk(id, 0, frameStart(100, 20))
	h.chunk(id, 1, frameText("xin chào"))
	h.chunk(id, 2, frameDelta(ra))
	h.usage("claude:a", false, 100, ra, "")
	h.complete(id, "succeeded", 200, "")
}

// TestDonLichSuGiuNguyenSoTuTruocToiNay: xoá chi tiết quá hạn không được đổi một con số
// nào không gắn với khoảng thời gian, kể cả phần đã dùng mà các trần trọn đời đang canh.
func TestDonLichSuGiuNguyenSoTuTruocToiNay(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential("claude:a", "claude")
	h.gieoCredential("claude:b", "claude")
	h.attachCredit(1_000_000_000)

	for i := range 3 {
		h.chạyMột(fmt.Sprintf("cu-%d", i), int64(50+i))
	}
	// Một lượt nhà cung cấp từ chối, một luồng đứt sau khi có chữ, một lượt bị chặn ở cổng,
	// một lượt gọi không thuộc request nào.
	h.admit("cu-hong", true, `{"messages":[]}`)
	h.picked("cu-hong", "claude:b")
	h.usage("claude:b", true, 0, 0, "")
	h.complete("cu-hong", "failed", 500, "hỏng")
	h.admit("cu-dut", true, `{"messages":[],"system":[{"cache_control":{"type":"ephemeral"}}]}`)
	h.picked("cu-dut", "claude:a")
	h.chunk("cu-dut", 0, frameStart(70, 0))
	h.chunk("cu-dut", 1, frameText("nửa câu"))
	h.complete("cu-dut", "failed", 500, "đứt")
	h.usage("claude:khong-ai", true, 0, 0, "2026-09-01T00:00:00Z")
	for _, câu := range []string{
		`UPDATE settlements SET uncovered_micro = 7, uncovered_reason = 'thử' WHERE request_id = 'cu-1'`,
		`UPDATE settlements SET model = 'chua-co-gia', rate_json = '{"origin":"unpriced-free"}' WHERE request_id = 'cu-2'`,
		`INSERT INTO unpriced_models (model, first_seen, last_seen) VALUES ('chua-co-gia', 1, 1)`,
	} {
		if _, err := h.db.SQL().Exec(câu); err != nil {
			t.Fatal(err)
		}
	}
	h.lùi(100)
	h.chạyMột("moi", 9)
	h.sổKhớp("trước khi dọn")

	trước := h.từTrướcTớiNay()
	r := h.dọn()
	if r.Requests != 5 || r.Ledger == 0 {
		t.Fatalf("dọn được %+v, muốn 5 request và có dòng sổ", r)
	}
	if sau := h.từTrướcTớiNay(); !reflect.DeepEqual(sau, trước) {
		t.Errorf("con số đổi sau khi dọn\ntrước %v\nsau   %v", trước, sau)
	}
	h.sổKhớp("sau khi dọn")
	for bảng, còn := range map[string]int64{
		`requests`: 1, `settlements`: 1, `holds`: 1, `attempts WHERE request_id IS NOT NULL`: 1,
		`attempts WHERE request_id IS NULL`: 0, `quota_ledger WHERE action = 'archive'`: 1,
	} {
		if got := h.đếm(`SELECT COUNT(*) FROM ` + bảng); got != còn {
			t.Errorf("%s còn %d hàng, muốn %d", bảng, got, còn)
		}
	}
	if r := h.dọn(); r != (history.Report{}) {
		t.Errorf("lượt dọn thứ hai vẫn thấy việc: %+v", r)
	}

	// Lượt sau dồn tiếp vào đúng những hàng cộng dồn cũ.
	h.lùi(100)
	trước = h.từTrướcTớiNay()
	h.dọn()
	if sau := h.từTrướcTớiNay(); !reflect.DeepEqual(sau, trước) {
		t.Errorf("con số đổi sau lượt dọn thứ ba\ntrước %v\nsau   %v", trước, sau)
	}
	h.sổKhớp("sau lượt dọn thứ ba")
	if n := h.đếm(`SELECT COUNT(*) FROM quota_ledger WHERE action = 'archive'`); n != 1 {
		t.Errorf("sổ có %d dòng archive, muốn 1", n)
	}
}

// TestDonLichSuChuaDungToi: request còn chạy, còn phần giữ chỗ mở, hay chưa quá hạn thì ở
// lại nguyên vẹn; hạn giữ 0 thì không xoá gì.
func TestDonLichSuChuaDungToi(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000_000)
	h.chạyMột("xong", 5)
	h.admit("dang-chay", true, `{"messages":[]}`)
	h.lùi(89)
	if r := h.dọn(); r != (history.Report{}) {
		t.Fatalf("89 ngày đã bị dọn: %+v", r)
	}
	h.lùi(11)
	if err := SetSetting(h.db, history.Setting, "0"); err != nil {
		t.Fatal(err)
	}
	if r := h.dọn(); r != (history.Report{}) {
		t.Fatalf("giữ mãi mà vẫn dọn: %+v", r)
	}
	if err := SetSetting(h.db, history.Setting, ""); err != nil {
		t.Fatal(err)
	}
	if r := h.dọn(); r.Requests != 1 {
		t.Fatalf("dọn được %+v, muốn đúng một request đã xong", r)
	}
	if id := h.đọcChuỗi(`SELECT group_concat(request_id) FROM requests`); id != "dang-chay" {
		t.Errorf("còn lại %q, muốn request đang chạy", id)
	}
}
