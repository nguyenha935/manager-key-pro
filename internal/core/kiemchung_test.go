package core

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// kiểmChứng chạy scripts/verify-prod trên tệp dữ liệu của harness, trả các dòng
// LỖI và mã thoát có bằng 0 không.
func (h *harness) kiểmChứng() (lỗi []string, đạt bool) {
	h.t.Helper()
	var đường string
	if err := h.db.SQL().QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&đường); err != nil {
		h.t.Fatal(err)
	}
	cmd := exec.Command("bash", "../../scripts/verify-prod")
	cmd.Env = append(cmd.Environ(), "DB="+đường, "SINCE=0")
	ra, err := cmd.CombinedOutput()
	if err != nil && !strings.Contains(string(ra), "LỖI") {
		h.t.Fatalf("verify-prod không chạy được: %v\n%s", err, ra)
	}
	for _, dòng := range strings.Split(string(ra), "\n") {
		if strings.Contains(dòng, "LỖI") {
			lỗi = append(lỗi, strings.Join(strings.Fields(dòng), " "))
		}
	}
	return lỗi, err == nil
}

// verify-prod là phép kiểm sau mỗi lần deploy, nên nó phải xanh trên một gói bình
// thường và đỏ khi hạn mức thật sự bị trừ sai. Bản trước cộng mọi dòng của gói rồi
// so với MỘT lần tính, nên gói có hai dòng token đỏ mãi từ request đầu tiên; còn lượt
// không trừ được dòng nào thì nó bỏ qua.
func TestVerifyProdSoTungDongCuaGoi(t *testing.T) {
	for _, tên := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tên); err != nil {
			t.Skipf("máy không có %s", tên)
		}
	}
	// go test chỉ nhớ những tệp chính phép kiểm mở: không mở kịch bản ở đây thì sửa nó
	// xong vẫn nhận kết quả cũ trong bộ đệm.
	for _, tệp := range []string{"verify-prod", "sqlq"} {
		if _, err := os.ReadFile("../../scripts/" + tệp); err != nil {
			t.Fatal(err)
		}
	}
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	trần := int64(1_000_000_000)
	h.attachScoped(
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &trần},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &trần, ScopeModels: []string{"claude-opus-*"}},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &trần, ScopeRefs: []string{"codex:" + credA}},
		plans.Line{Dimension: plans.DimensionRequest, TotalAmount: &trần},
	)
	h.chạyTrên("r1", credA, ứngViên(credA, "codex"))
	h.chạyTrên("r2", credB, ứngViên(credB, "codex"))
	h.chạyTrên("r3", credA, ứngViên(credA, "codex"))
	if lỗi, đạt := h.kiểmChứng(); !đạt {
		t.Fatalf("gói nhiều dòng trừ đúng mà verify-prod báo đỏ: %q", lỗi)
	}

	chạy := func(q string) {
		t.Helper()
		if _, err := h.db.SQL().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const (
		chungToken = `(SELECT id FROM key_packages WHERE dimension = 'token' AND scope_models = '' AND scope_refs = '')`
		riêngOpus  = `(SELECT id FROM key_packages WHERE scope_models <> '')`
		chungLượt  = `(SELECT id FROM key_packages WHERE dimension = 'request')`
	)
	// Bốn chỗ sai, mỗi request một kiểu. Một lần chạy cho cả bốn vì kịch bản hỏi
	// hàng chục câu; con số ở mỗi dòng LỖI nói đủ mọi chỗ đã bị bắt.
	chạy(`DELETE FROM quota_ledger WHERE request_id = 'r1' AND key_package_id = ` + chungToken)
	chạy(`DELETE FROM quota_ledger WHERE request_id = 'r2' AND key_package_id = ` + chungLượt)
	chạy(`UPDATE quota_ledger SET delta = delta - 1 WHERE request_id = 'r2' AND key_package_id = ` + riêngOpus)
	chạy(`DELETE FROM quota_ledger WHERE request_id = 'r3' AND key_package_id <> ` + chungLượt)
	lỗi, đạt := h.kiểmChứng()
	for _, muốn := range []string{
		"dòng của gói nhận thiếu phần của lượt 3 (muốn 0)",
		"gói token trừ lệch token của lần tính 1 (muốn 0)",
	} {
		if đạt || !strings.Contains(strings.Join(lỗi, "\n"), muốn) {
			t.Errorf("hạn mức trừ sai mà verify-prod nói %q, muốn có %q", lỗi, muốn)
		}
	}

	// Dòng từng bị tắt rồi bật lại không gánh những lượt chạy trong lúc tắt: đó là
	// quyết định của người vận hành, không phải hạn mức bị mất.
	for _, dòng := range []string{chungToken, chungLượt} {
		chạy(`INSERT INTO audit_log (key_id, actor, action, created_at)
			SELECT ` + dòng + `, 'management', 'key.package.update', MAX(settled_at) FROM settlements`)
	}
	lỗi, _ = h.kiểmChứng()
	if strings.Contains(strings.Join(lỗi, "\n"), "nhận thiếu phần") {
		t.Errorf("lượt chạy trước lần sửa tay gần nhất bị coi là mất hạn mức: %q", lỗi)
	}
}
