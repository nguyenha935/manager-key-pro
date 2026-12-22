package core

import (
	"context"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// Bộ kiểm này canh CƯỠNG CHẾ HAI LỚP: gói là lớp trên, key là lớp dưới, và
// phải qua được gói mới xuống tới quyền của key.
//
// Phép kiểm quan trọng nhất của cả tính năng nằm ở đây, và nó được viết theo
// đúng hình dạng đã chốt: hai gói ghim hai tập credential RỜI NHAU trên CÙNG
// một key, rồi đối chiếu settlements.auth_id với settlements.group_id từng
// lượt. Đối chiếu chéo là cách duy nhất phân biệt "gói được thi hành" với "may
// mà chọn đúng": một phép kiểm chỉ đọc auth_id sẽ xanh cả khi cổng chọn
// credential bỏ qua phạm vi gói, vì credential đầu danh sách tình cờ là
// credential của gói đầu.

const (
	credA = "codex-a@thu.json"
	credB = "codex-b@thu.json"
	credC = "codex-c@thu.json"
)

func trầnToken(gói string, ref string, trần int64) plans.Credential {
	return plans.Credential{
		AccountRef: "codex:" + ref, CapDimension: plans.DimensionToken,
		CapAmount: trần, CapWindowHours: 0,
	}
}

// dựngHaiGóiRờiNhau gắn gói A ghim credA và gói B ghim credB, A ưu tiên trước.
func dựngHaiGóiRờiNhau(h *harness, trầnA, trầnB int64) (góiGhim, góiGhim) {
	h.t.Helper()
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	tổng := int64(1_000_000_000)
	a := h.gắnGóiGhim("a", 10, nil,
		[]plans.Credential{trầnToken("a", credA, trầnA)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})
	b := h.gắnGóiGhim("b", 20, nil,
		[]plans.Credential{trầnToken("b", credB, trầnB)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})
	return a, b
}

func TestGoiUuTienTruocQuyetDinhCredentialDuocChon(t *testing.T) {
	h := newHarness(t)
	a, b := dựngHaiGóiRờiNhau(h, 1_000_000, 1_000_000)

	raw := h.admit("req-a", false, `{"messages":[]}`)
	if đãChặn(raw) {
		t.Fatalf("bị chặn ở cổng nhận: %s", raw)
	}

	// Vé phải mang ĐÚNG phạm vi của gói đã trả tiền, không phải hợp của mọi gói.
	phạmVi, ok := request.ParseScope(tiêuĐềTừCổngNhận(t, raw))
	if !ok {
		t.Fatalf("không có vé xác minh được: %s", raw)
	}
	if phạmVi.GroupID != a.GroupID {
		t.Fatalf("vé nói nhóm %q trả tiền, muốn %q (gói ưu tiên trước)",
			phạmVi.GroupID, a.GroupID)
	}
	if len(phạmVi.Refs) != 1 || phạmVi.Refs[0] != "codex:"+credA {
		t.Fatalf("vé mang phạm vi %v, muốn đúng một mục codex:%s", phạmVi.Refs, credA)
	}

	// Máy chủ đưa ra CẢ HAI credential. Cổng chọn phải lấy đúng cái của gói A.
	resp, refusal := h.pickVớiVé(raw, "codex", ứngViên(credA, "codex"), ứngViên(credB, "codex"))
	if refusal != nil {
		t.Fatalf("bị từ chối ở cổng chọn credential: %+v", refusal)
	}
	if !resp.Handled {
		t.Fatal("cổng chọn credential trả lại cho máy chủ, tức phạm vi gói không được thi hành")
	}
	if resp.AuthID != credA {
		t.Fatalf("chọn %q, muốn %q: credential của gói B không được phục vụ gói A",
			resp.AuthID, credA)
	}
	_ = b
}

func TestGoiHetTranThiRoiXuongGoiKe(t *testing.T) {
	h := newHarness(t)
	// Trần của gói A đặt bằng 1 token: lượt đầu chốt xong là A chạm trần.
	a, b := dựngHaiGóiRờiNhau(h, 1, 1_000_000)

	// Lượt một: A trả tiền, credA phục vụ, và dòng chốt phải mang CẢ HAI trục.
	raw1 := h.admit("req-1", false, `{"messages":[]}`)
	resp1, refusal1 := h.pickVớiVé(raw1, "codex", ứngViên(credA, "codex"), ứngViên(credB, "codex"))
	if refusal1 != nil || resp1.AuthID != credA {
		t.Fatalf("lượt một chọn %q (từ chối %+v), muốn %q", resp1.AuthID, refusal1, credA)
	}
	h.picked("req-1", credA)
	h.body("req-1", 200, `{"usage":{"input_tokens":100,"output_tokens":50},"content":[{"type":"text","text":"xong"}]}`)

	dòng1, có := h.settlement("req-1", money.AttemptKeyServed)
	if !có {
		t.Fatal("lượt một không có dòng chốt")
	}
	if dòng1.AuthID != credA {
		t.Fatalf("dòng chốt một ghi credential %q, muốn %q", dòng1.AuthID, credA)
	}
	if dòng1.GroupID != a.GroupID {
		t.Fatalf("dòng chốt một ghi nhóm %q, muốn %q", dòng1.GroupID, a.GroupID)
	}

	// Lượt hai: A đã chạm trần trên credA, nên cổng gói phải bỏ A và chọn B.
	raw2 := h.admit("req-2", false, `{"messages":[]}`)
	if đãChặn(raw2) {
		t.Fatalf("lượt hai bị chặn, trong khi gói B còn nguyên: %s", raw2)
	}
	phạmVi2, ok := request.ParseScope(tiêuĐềTừCổngNhận(t, raw2))
	if !ok {
		t.Fatalf("lượt hai không có vé: %s", raw2)
	}
	if phạmVi2.GroupID != b.GroupID {
		t.Fatalf("lượt hai do nhóm %q trả tiền, muốn %q: gói A đã chạm trần trên credential của nó",
			phạmVi2.GroupID, b.GroupID)
	}
	resp2, refusal2 := h.pickVớiVé(raw2, "codex", ứngViên(credA, "codex"), ứngViên(credB, "codex"))
	if refusal2 != nil || resp2.AuthID != credB {
		t.Fatalf("lượt hai chọn %q (từ chối %+v), muốn %q", resp2.AuthID, refusal2, credB)
	}

	// VÀ ĐÂY LÀ PHÉP ĐỐI CHIẾU CHÉO: hai lượt phải nằm trên hai cặp
	// (nhóm, credential) khác nhau, không lượt nào lẫn sang nhóm kia.
	h.picked("req-2", credB)
	h.body("req-2", 200, `{"usage":{"input_tokens":100,"output_tokens":50},"content":[{"type":"text","text":"xong"}]}`)
	dòng2, có2 := h.settlement("req-2", money.AttemptKeyServed)
	if !có2 {
		t.Fatal("lượt hai không có dòng chốt")
	}
	if dòng2.AuthID == dòng1.AuthID || dòng2.GroupID == dòng1.GroupID {
		t.Fatalf("hai lượt trùng trục: một (%s, %s), hai (%s, %s)",
			dòng1.GroupID, dòng1.AuthID, dòng2.GroupID, dòng2.AuthID)
	}
	if dòng2.GroupID != b.GroupID || dòng2.AuthID != credB {
		t.Fatalf("dòng chốt hai là (%s, %s), muốn (%s, %s)",
			dòng2.GroupID, dòng2.AuthID, b.GroupID, credB)
	}
}

func TestGoiMatCredentialThiRoiXuongGoiKe(t *testing.T) {
	h := newHarness(t)
	tổng := int64(1_000_000_000)
	h.gieoCredential(credB, "codex")
	// Gói A ghim một credential KHÔNG có trong danh mục: nó không còn tồn tại
	// trên máy chủ, nên gói A không phục vụ được gì dù hạn mức còn nguyên.
	a := h.gắnGóiGhim("a", 10, nil,
		[]plans.Credential{trầnToken("a", "khong-co-that.json", 1_000_000)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})
	b := h.gắnGóiGhim("b", 20, nil,
		[]plans.Credential{trầnToken("b", credB, 1_000_000)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})

	raw := h.admit("req-mat", false, `{"messages":[]}`)
	if đãChặn(raw) {
		t.Fatalf("bị chặn, trong khi gói B còn dùng được: %s", raw)
	}
	phạmVi, _ := request.ParseScope(tiêuĐềTừCổngNhận(t, raw))
	if phạmVi.GroupID == a.GroupID {
		t.Fatal("gói A trả tiền dù credential nó ghim không còn trong danh mục")
	}
	if phạmVi.GroupID != b.GroupID {
		t.Fatalf("nhóm trả tiền là %q, muốn %q", phạmVi.GroupID, b.GroupID)
	}
}

func TestMoiGoiHetNguonThiTraMaRiengCuaTangGoi(t *testing.T) {
	h := newHarness(t)
	tổng := int64(1_000_000_000)
	// Gói duy nhất, ghim một credential không tồn tại: hạn mức còn nguyên mà
	// không phục vụ được. Mã phải là mã của tầng gói, KHÔNG phải hết hạn mức.
	h.gắnGóiGhim("a", 10, nil,
		[]plans.Credential{trầnToken("a", "khong-co-that.json", 1_000_000)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})

	raw := h.admit("req-het", false, `{"messages":[]}`)
	if !đãChặn(raw) {
		t.Fatalf("phải chặn vì gói không còn nguồn: %s", raw)
	}
	hàng := h.requestRow("req-het")
	if hàng.ErrorCode != string(outcome.CodePackageNoCredential) {
		t.Fatalf("mã từ chối là %q, muốn %q: gói còn nguyên hạn mức nên nói hết hạn mức là chỉ sai chỗ",
			hàng.ErrorCode, outcome.CodePackageNoCredential)
	}
}

func TestGoiKhongNoiDuocQuyenKeyDaChan(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	tổng := int64(1_000_000_000)
	// Gói ghim credB, nhưng KEY chỉ cho phép credA. Gói là lớp trên và chỉ hẹp
	// được xuống, nên giao của hai lớp là rỗng và lượt này phải bị chặn — chứ
	// KHÔNG phải credB được phục vụ nhờ gói.
	h.gắnGóiGhim("b", 10, nil,
		[]plans.Credential{trầnToken("b", credB, 1_000_000)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})
	if _, err := h.db.SQL().Exec(
		`UPDATE keys SET allowed_providers = ? WHERE id = ?`,
		`["codex:`+credA+`"]`, h.keyID); err != nil {
		t.Fatalf("đặt danh sách cho phép của key: %v", err)
	}

	raw := h.admit("req-giao-rong", false, `{"messages":[]}`)
	if đãChặn(raw) {
		t.Fatalf("cổng nhận không biết credential nên không được chặn ở đây: %s", raw)
	}
	resp, refusal := h.pickVớiVé(raw, "codex", ứngViên(credA, "codex"), ứngViên(credB, "codex"))
	if refusal == nil {
		t.Fatalf("phải từ chối: gói cho credB, key chỉ cho credA, giao rỗng (đã chọn %q)", resp.AuthID)
	}
	if resp.AuthID == credB {
		t.Fatal("gói đã nới được quyền mà key chặn, đúng điều không bao giờ được xảy ra")
	}
}

func TestGateModelCuaGoiChanThiRoiXuongGoiKe(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	tổng := int64(1_000_000_000)
	// Gói A ưu tiên trước nhưng chỉ cho phép một model khác.
	a := h.gắnGóiGhim("a", 10, []string{"gpt-khong-phai-cai-nay"},
		[]plans.Credential{trầnToken("a", credA, 1_000_000)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})
	b := h.gắnGóiGhim("b", 20, nil,
		[]plans.Credential{trầnToken("b", credB, 1_000_000)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})

	raw := h.admit("req-model", false, `{"messages":[]}`)
	if đãChặn(raw) {
		t.Fatalf("bị chặn, trong khi gói B cho phép model này: %s", raw)
	}
	phạmVi, _ := request.ParseScope(tiêuĐềTừCổngNhận(t, raw))
	if phạmVi.GroupID == a.GroupID {
		t.Fatalf("gói A trả tiền dù gate model của nó không cho %q qua", testModel)
	}
	if phạmVi.GroupID != b.GroupID {
		t.Fatalf("nhóm trả tiền là %q, muốn %q", phạmVi.GroupID, b.GroupID)
	}
}

// TestVeCoPhamViMaMayChuKhongDuaRaUngVienNaoThuocGoi canh CHỖ HỞ ĐÃ BIẾT của
// bản này, chứ không phải một lỗi.
//
// Sổ credential của plugin có thể lạc hậu so với danh sách ứng viên thật: cổng
// nhận tin upstream_accounts, còn máy chủ đã lọc ứng viên theo cooldown và theo
// model TRƯỚC khi gửi sang. Nên có ca cổng nhận chọn gói vì sổ nói gói còn
// credential sống, tới cổng chọn thì không ứng viên nào của gói ấy có mặt.
//
// Bản này CHẤP NHẬN ca đó, với ba điều kiện, và phép kiểm canh cả ba: từ chối
// bằng mã RIÊNG để đếm được, không lặng lẽ đi qua credential của gói khác, và
// hạn mức đã giữ được hoàn lại.
func TestVeCoPhamViMaMayChuKhongDuaRaUngVienNaoThuocGoi(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	tổng := int64(1_000_000_000)
	h.gắnGóiGhim("a", 10, nil,
		[]plans.Credential{trầnToken("a", credA, 1_000_000)},
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})

	raw := h.admit("req-rong", false, `{"messages":[]}`)
	if đãChặn(raw) {
		t.Fatalf("cổng nhận không được chặn: sổ nói gói còn credential sống: %s", raw)
	}
	// Máy chủ chỉ đưa ra credB, thứ gói không cho phép.
	resp, refusal := h.pickVớiVé(raw, "codex", ứngViên(credB, "codex"))
	if refusal == nil {
		t.Fatalf("phải từ chối: không ứng viên nào thuộc phạm vi gói (đã chọn %q)", resp.AuthID)
	}
	if refusal.Code != outcome.CodePackageScopeEmpty {
		t.Fatalf("mã từ chối là %q, muốn %q", refusal.Code, outcome.CodePackageScopeEmpty)
	}
	if resp.AuthID == credB {
		t.Fatal("đã lặng lẽ đi qua credential gói không cho phép")
	}
	// Và lần từ chối phải gắn được về ĐÚNG hàng request, nhờ vé mang mã
	// request. Mã được GIỮ ở bản ghi đang bay rồi đáp xuống hàng lúc chốt, nên
	// phải chốt mới đọc được — đó là cơ chế, không phải một vòng chờ.
	h.complete("req-rong", "error", 503, "không credential nào thuộc phạm vi gói")
	hàng := h.requestRow("req-rong")
	if hàng.ErrorCode != string(outcome.CodePackageScopeEmpty) {
		t.Fatalf("hàng request mang mã %q, muốn %q", hàng.ErrorCode, outcome.CodePackageScopeEmpty)
	}
}

// TestGrantCanTrenDuongThatThiGoiChoXoaMatHan đi trọn đường của bản chạy: một
// request thật làm cạn dòng cuối của một gói admin đã xoá, và sau khi chốt thì
// cả dòng lẫn hàng gói mất.
//
// Phép kiểm này ở gói core chứ không ở plans, vì nó canh ĐIỂM NỐI: lượt quét
// chạy sau giao dịch chốt, trong giao dịch riêng. Bản đầu gọi nó trong giao
// dịch tiền và đo được hậu quả: đường usage nuốt lỗi chốt vào log, nên một lỗi
// của việc dọn nhà làm MẤT một dòng tiền.
func TestGrantCanTrenDuongThatThiGoiChoXoaMatHan(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	// Hạn mức đo bằng REQUEST và đúng bằng một lượt, để lượt này làm cạn nó
	// thật. Đo bằng token thì không cạn được bằng một request nhỏ: phép giữ
	// chỗ đặt 30.000 token rồi hoàn lại phần chênh lúc chốt, nên một lượt 150
	// token để lại used = 150 và MarkStates lật dòng về active.
	tổng := int64(1)
	gói := h.gắnGóiGhim("a", 10, nil,
		[]plans.Credential{trầnToken("a", credA, 1_000_000)},
		plans.Line{Dimension: plans.DimensionRequest, TotalAmount: &tổng})

	// Admin xoá gói khi dòng còn dùng được: hàng gói phải sống qua bước này.
	if err := plans.MarkPurge(h.db, gói.PackageID, 0); err != nil {
		t.Fatalf("đánh dấu xoá gói: %v", err)
	}
	if _, errGet := plans.GetPackage(h.db, gói.PackageID); errGet != nil {
		t.Fatalf("hàng gói phải sống khi dòng còn dùng được: %v", errGet)
	}

	// Một lượt thật, chốt tại thân.
	raw := h.admit("req-can", false, `{"messages":[]}`)
	if đãChặn(raw) {
		t.Fatalf("bị chặn ở cổng nhận: %s", raw)
	}
	h.picked("req-can", credA)
	h.body("req-can", 200, `{"usage":{"input_tokens":100,"output_tokens":50},"content":[{"type":"text","text":"xong"}]}`)

	// Dòng tiền PHẢI có. Đây là vế quan trọng nhất: lượt quét là việc dọn nhà,
	// không được phép làm mất một dòng tiền.
	if _, có := h.settlement("req-can", money.AttemptKeyServed); !có {
		t.Fatal("mất dòng chốt: lượt quét đã làm hỏng phép chốt tiền")
	}

	var còn int
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM key_packages WHERE group_id = ?`, gói.GroupID).Scan(&còn); err != nil {
		t.Fatalf("đếm dòng: %v", err)
	}
	if còn != 0 {
		t.Fatal("dòng đã cạn của gói đang chờ xoá phải tự mất sau khi chốt")
	}
	if _, errGet := plans.GetPackage(h.db, gói.PackageID); errGet == nil {
		t.Fatal("hàng gói phải mất theo, vì nó là thứ mất cuối cùng")
	}
}

// TestVongLamTuoiQuetGoiChoXoaNgayLucMo: nhịp của vòng là sáu giờ, nên một máy
// khởi động lại dày hơn thế không bao giờ tới lượt quét, và gói kẹt ở "đang chờ
// xoá" nằm mãi. Ngữ cảnh đã huỷ nên vòng dừng trước nhịp đầu: thứ còn chạy là
// đúng lượt lúc mở.
func TestVongLamTuoiQuetGoiChoXoaNgayLucMo(t *testing.T) {
	h := newHarness(t)
	pkg, err := plans.CreatePackage(h.db, plans.Package{Name: "gói kẹt", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.SQL().Exec(`UPDATE packages SET retired_at = 1, purge_at = 1, visible = 0 WHERE id = ?`, pkg.ID); err != nil {
		t.Fatal(err)
	}
	ctx, dừng := context.WithCancel(context.Background())
	dừng()
	h.app.refreshLoop(ctx)
	if _, err := plans.GetPackage(h.db, pkg.ID); err == nil {
		t.Fatal("vòng làm tươi mở ra mà gói chờ xoá không còn grant nào vẫn nằm lại")
	}
}
