package core

import (
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// kiểmChứng chạy scripts/verify-prod trên tệp dữ liệu của harness, trả các dòng
// LỖI và mã thoát có bằng 0 không.
func (h *harness) kiểmChứng() (lỗi []string, đạt bool) {
	h.t.Helper()
	// Kịch bản vận hành của máy chủ Linux, mở một tiến trình cho mỗi câu hỏi. Trên Windows
	// ba lượt chạy mất hơn một phút, và đồng hồ canh treo của harness giết cả gói.
	if runtime.GOOS == "windows" {
		h.t.Skip("verify-prod không chạy trên Windows")
	}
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
	// verify-prod chỉ xét lượt chốt SAU mili giây gắn gói.
	time.Sleep(2 * time.Millisecond)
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
	// quyết định của người vận hành, không phải hạn mức bị mất. Sổ có hai khuôn: dòng cũ
	// ghi mã DÒNG vào cột key_id; dòng tuyến quản trị ghi hôm nay có key_id của key và mã
	// dòng trong chi tiết. Khuôn sau lấy từ chính tuyến ấy, để đổi chữ của sổ mà quên
	// kịch bản thì đỏ ở đây chứ không đỏ sau deploy.
	chạy(`INSERT INTO audit_log (key_id, actor, action, created_at)
		SELECT ` + chungToken + `, 'management', 'key.package.update', MAX(settled_at) FROM settlements`)
	var dòngLượt, keySổ string
	if err := h.db.SQL().QueryRow(`SELECT id FROM key_packages WHERE id = ` + chungLượt).Scan(&dòngLượt); err != nil {
		t.Fatal(err)
	}
	if _, err := (&api.App{DB: h.db}).Dispatch("POST", "/keys/packages/update",
		[]byte(`{"id":"`+dòngLượt+`","action":"status","status":"active"}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.db.SQL().QueryRow(`SELECT key_id FROM audit_log ORDER BY id DESC LIMIT 1`).Scan(&keySổ); err != nil || keySổ != h.keyID {
		t.Fatalf("sổ trỏ tới %q (%v), muốn key %q", keySổ, err, h.keyID)
	}
	lỗi, _ = h.kiểmChứng()
	if strings.Contains(strings.Join(lỗi, "\n"), "nhận thiếu phần") {
		t.Errorf("lượt chạy trước lần sửa tay gần nhất bị coi là mất hạn mức: %q", lỗi)
	}
}

// TestVerifyProdDongChiTheoNguon: gói chỉ có dòng token theo từng nguồn. Lượt trả chữ trên
// A rồi đứt, sang B mới xong: mỗi dòng nhận đúng phần chạy trên nguồn của nó, nên không
// dòng nào bằng tổng. Đó là đúng, và phép kiểm đỏ ở đây thì đỏ mãi mãi.
func TestVerifyProdDongChiTheoNguon(t *testing.T) {
	for _, tên := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tên); err != nil {
			t.Skipf("máy không có %s", tên)
		}
	}
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	trần := int64(1_000_000_000)
	h.attachScoped(
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &trần, ScopeRefs: []string{"codex:" + credA}},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &trần, ScopeRefs: []string{"codex:" + credB}},
	)
	h.chạyTrên("r1", credB, ứngViên(credB, "codex"))
	// Dòng chốt thứ hai của lượt ấy: phần đã trả trên A trước khi đứt.
	for _, q := range []string{
		`CREATE TEMP TABLE them AS SELECT * FROM settlements WHERE request_id = 'r1'`,
		`UPDATE them SET attempt_key = 'A', kind = 'interrupted', auth_id = '` + credA + `', total_tokens = 1200, billed_tokens = 1200, billed_requests = 0`,
		`INSERT INTO settlements SELECT * FROM them`,
		`INSERT INTO quota_ledger (key_package_id, key_id, request_id, action, delta, used_after, actor, created_at)
		 SELECT id, key_id, 'r1', 'usage', 1200, 1200, 'thu', 1 FROM key_packages WHERE scope_refs LIKE '%` + credA + `%'`,
		`UPDATE key_packages SET used_amount = used_amount + 1200 WHERE scope_refs LIKE '%` + credA + `%'`,
	} {
		if _, err := h.db.SQL().Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	lỗi, _ := h.kiểmChứng()
	if strings.Contains(strings.Join(lỗi, "\n"), "gói token trừ lệch") {
		t.Errorf("dòng theo nguồn trừ đúng phần của nó mà báo đỏ: %q", lỗi)
	}
}

// TestVerifyProdHaSoSuatKhongPhaiBanQua: hạ số suất hay số lượt mỗi người trên gói đang
// bán là cách ngừng bán bình thường, và những đơn bán trước đó không sai. Đỏ ở đây thì đỏ
// mãi, che mọi lỗi thật. Đơn lọt qua SAU lần sửa ấy thì vẫn phải đỏ.
func TestVerifyProdHaSoSuatKhongPhaiBanQua(t *testing.T) {
	for _, tên := range []string{"bash", "python3"} {
		if _, err := exec.LookPath(tên); err != nil {
			t.Skipf("máy không có %s", tên)
		}
	}
	h := newHarness(t)
	suất := int64(5)
	gói, err := plans.CreatePackage(h.db, plans.Package{Name: "gói thử", Visible: true, StockTotal: &suất, MaxPerUser: &suất})
	if err != nil {
		t.Fatal(err)
	}
	bán := func(mã string, lúc int64) {
		t.Helper()
		if _, err := h.db.SQL().Exec(`
			INSERT INTO orders (id, user_id, package_id, package_name, kind, price_credit, status, created_at)
			VALUES (?, ?, ?, ?, 'new_key', 0, 'paid', ?)`, mã, h.userID, gói.ID, gói.Name, lúc); err != nil {
			t.Fatal(err)
		}
	}
	bán("d1", store.Now())
	bán("d2", store.Now())

	// Sửa qua đúng tuyến quản trị: chính nó ghi dòng kiểm toán mà verify-prod đọc.
	sửa := func(p plans.Package, suất int64) {
		t.Helper()
		raw, err := management{app: &api.App{DB: h.db}}.Handle(mustJSON(t, map[string]any{
			"Method": "POST", "Path": "/packages/update",
			"Body": mustJSON(t, map[string]any{"id": p.ID, "name": p.Name, "visible": true, "stock_total": suất, "max_per_user": 1}),
		}))
		if err != nil {
			t.Fatal(err)
		}
		var trả struct {
			Result struct {
				StatusCode int
				Body       []byte
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &trả); err != nil || trả.Result.StatusCode != 200 || !strings.Contains(string(trả.Result.Body), `"replaced":false`) {
			t.Fatalf("hạ số suất trả %d %s (lỗi %v), muốn sửa tại chỗ", trả.Result.StatusCode, trả.Result.Body, err)
		}
	}
	sửa(gói, 0)
	if lỗi, đạt := h.kiểmChứng(); !đạt {
		t.Errorf("hạ số suất của gói đang bán mà verify-prod báo đỏ: %q", lỗi)
	}

	// Bán quá SAU lần sửa gói ấy, rồi sửa một gói KHÁC: lần sửa sau không che được.
	bán("d3", store.Now()+1)
	khác, err := plans.CreatePackage(h.db, plans.Package{Name: "gói khác", Visible: true, StockTotal: &suất, MaxPerUser: &suất})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	sửa(khác, 3)
	lỗi, _ := h.kiểmChứng()
	for _, muốn := range []string{
		"gói bán quá số suất đã khai 1 (muốn 0)",
		"người mua quá số lượt cho phép của gói 1 (muốn 0)",
	} {
		if !strings.Contains(strings.Join(lỗi, "\n"), muốn) {
			t.Errorf("bán quá sau lần sửa gói mà verify-prod nói %q, muốn có %q", lỗi, muốn)
		}
	}
}
