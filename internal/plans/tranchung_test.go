package plans

import (
	"errors"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TRẦN CHUNG CHO CẢ ĐỢT BÁN.
//
// Mục đích của tính năng gói là một tài khoản bên thứ ba mua dùng không hết đem
// bán cho nhiều người, nên thứ phải dùng chung là QUOTA CỦA CÁI TÀI KHOẢN ấy.
// Bộ kiểm này canh đúng một câu: phần đã rút của mọi người mua có cộng vào một
// con số hay không, và trần riêng có tiếp tục đếm riêng hay không.
//
// Cả hai chiều đều phải có phép kiểm. Chỉ canh chiều "cộng vào nhau" thì một
// bản vá làm MỌI trần thành chung sẽ xanh, mà đó là bán ít hơn đã hứa cho mọi
// người mua cũ.

// gieoDòngChốt ghi một dòng chốt đã phục vụ, gắn với một nhóm gói và một
// credential. Đây là hình dạng mà CredentialUsage đo: provider giữ TÊN nhà cung
// cấp, auth_id giữ MÃ ĐẦY ĐỦ, và hai cột của lần tính mang đúng con số money
// ghi ở hệ số 1: token của gói bằng tổng token, một lượt cho request.
func gieoDòngChốt(t *testing.T, db *store.DB, requestID, keyID, userID, groupID, provider, authID string, tokens int64) {
	t.Helper()
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, started_at)
		VALUES (?, ?, ?, ?)`,
		requestID, keyID, userID, now); err != nil {
		t.Fatalf("gieo request %s: %v", requestID, err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, model,
			provider, auth_id, group_id, total_tokens, billed_tokens, billed_requests,
			cost_micro, charged_wallet_micro, charged_quota_micro_equiv, settled_at)
		VALUES (?, 'served', 'served', ?, ?, 'mo-hinh-thu', ?, ?, ?, ?, ?, 1, 0, 0, 0, ?)`,
		requestID, keyID, userID, provider, authID, groupID, tokens, tokens, now); err != nil {
		t.Fatalf("gieo dòng chốt %s: %v", requestID, err)
	}
}

// haiNgườiMuaCùngGói dựng đúng cảnh mà tính năng nhắm tới: MỘT gói, HAI người
// mua, mỗi người một key và một nhóm gói riêng.
func haiNgườiMuaCùngGói(t *testing.T, db *store.DB) (pkg Package, nhóm1, nhóm2 Group, key1, key2, user1, user2 string) {
	t.Helper()
	pkgTạo, errPkg := CreatePackage(db, Package{Name: "gói chia tài khoản", Visible: true})
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}
	key1, key2 = "k-mua-1", "k-mua-2"
	user1 = seedKey(t, db, key1)
	user2 = seedKey(t, db, key2)
	nhóm1 = gắnGóiVàoKey(t, db, pkgTạo.ID, key1, user1)
	nhóm2 = gắnGóiVàoKey(t, db, pkgTạo.ID, key2, user2)
	return pkgTạo, nhóm1, nhóm2, key1, key2, user1, user2
}

func gắnGóiVàoKey(t *testing.T, db *store.DB, packageID, keyID, userID string) Group {
	t.Helper()
	group, errAttach := Attach(db, AttachInput{
		KeyID: keyID, UserID: userID, PackageID: packageID,
		QuotaMode: ModeLifetime,
		Lines:     []Line{{Dimension: DimensionToken, TotalAmount: amount(1_000_000)}},
	})
	if errAttach != nil {
		t.Fatalf("gắn gói vào key %s: %v", keyID, errAttach)
	}
	return group
}

func trầnCredential(packageID, ref, phạmVi string, trần int64) Credential {
	return Credential{
		PackageID: packageID, AccountRef: ref,
		CapDimension: DimensionToken, CapAmount: trần,
		CapScope: phạmVi,
	}
}

// TestTranChungCongPhanCuaMoiNguoiMua là phép kiểm TRUNG TÂM của đợt này.
//
// Người mua thứ nhất rút 900 nghìn token. Người mua thứ hai chưa gọi lần nào.
// Với trần CHUNG, phần người thứ hai đọc được phải là 900 nghìn, vì hai người
// dùng chung quota của cùng một tài khoản.
func TestTranChungCongPhanCuaMoiNguoiMua(t *testing.T) {
	db := newTestDB(t)
	pkg, nhóm1, nhóm2, key1, _, user1, _ := haiNgườiMuaCùngGói(t, db)

	gieoDòngChốt(t, db, "rq-1", key1, user1, nhóm1.ID, "claude", "claude:apikey:abc123", 900_000)

	c := trầnCredential(pkg.ID, "claude:claude:apikey:abc123", ScopeShared, 1_000_000)

	dùng, err := CredentialUsage(db, nhóm2.ID, c)
	if err != nil {
		t.Fatalf("đo trần chung: %v", err)
	}
	if dùng != 900_000 {
		t.Fatalf("trần chung đo được %d, muốn 900000: phần của người mua khác không cộng vào", dùng)
	}

	// Và nó phải chạm trần: 900k đã rút, trần 1 triệu, một lượt nữa vẫn còn chỗ.
	cònChỗ, errRoom := CredentialHasRoom(db, nhóm2.ID, c)
	if errRoom != nil {
		t.Fatalf("hỏi còn chỗ: %v", errRoom)
	}
	if !cònChỗ {
		t.Fatalf("còn 100000 token dưới trần chung mà đã báo hết chỗ")
	}

	// Rút thêm cho đủ trần, lần này bằng lượt của CHÍNH người thứ hai, để chắc
	// phép đo cộng cả hai chiều chứ không chỉ cộng của người khác.
	gieoDòngChốt(t, db, "rq-2", "k-mua-2", "user_k-mua-2", nhóm2.ID, "claude", "claude:apikey:abc123", 100_000)
	cònChỗ, errRoom = CredentialHasRoom(db, nhóm2.ID, c)
	if errRoom != nil {
		t.Fatalf("hỏi còn chỗ lần hai: %v", errRoom)
	}
	if cònChỗ {
		t.Fatalf("tổng hai người đã bằng trần chung mà vẫn báo còn chỗ")
	}
}

// TestTranRiengKhongCongPhanCuaNguoiKhac là chiều ngược lại, và nó là thứ giữ
// cho bản vá này không đổi nghĩa của mọi trần đã khai trước bậc 14.
func TestTranRiengKhongCongPhanCuaNguoiKhac(t *testing.T) {
	db := newTestDB(t)
	pkg, nhóm1, nhóm2, key1, _, user1, _ := haiNgườiMuaCùngGói(t, db)

	gieoDòngChốt(t, db, "rq-1", key1, user1, nhóm1.ID, "claude", "claude:apikey:abc123", 900_000)

	c := trầnCredential(pkg.ID, "claude:claude:apikey:abc123", ScopePerBuyer, 1_000_000)
	dùng, err := CredentialUsage(db, nhóm2.ID, c)
	if err != nil {
		t.Fatalf("đo trần riêng: %v", err)
	}
	if dùng != 0 {
		t.Fatalf("trần riêng đo được %d, muốn 0: phần của người mua khác bị cộng vào", dùng)
	}
}

// TestPhamViRongLaRiengTungNguoiMua đóng đinh nghĩa của dữ liệu bậc 13: mọi
// dòng credential đã khai đều mang phạm vi rỗng, và một bậc lược đồ không được
// đổi nghĩa của chúng.
func TestPhamViRongLaRiengTungNguoiMua(t *testing.T) {
	db := newTestDB(t)
	pkg, nhóm1, nhóm2, key1, _, user1, _ := haiNgườiMuaCùngGói(t, db)
	gieoDòngChốt(t, db, "rq-1", key1, user1, nhóm1.ID, "claude", "claude:apikey:abc123", 900_000)

	c := trầnCredential(pkg.ID, "claude:claude:apikey:abc123", "", 1_000_000)
	dùng, err := CredentialUsage(db, nhóm2.ID, c)
	if err != nil {
		t.Fatalf("đo trần phạm vi rỗng: %v", err)
	}
	if dùng != 0 {
		t.Fatalf("phạm vi rỗng đo được %d, muốn 0: rỗng phải có nghĩa là riêng từng người mua", dùng)
	}
}

// TestTranChungThieuMaGoiLaLoi canh đúng cái bẫy mà mã nguồn nói ra trong
// comment: rơi về đếm riêng khi thiếu mã gói là cho mỗi người mua cả trần của
// đợt bán, tức bán quá đúng bằng số người mua, và không một dòng log nào nói ra.
func TestTranChungThieuMaGoiLaLoi(t *testing.T) {
	db := newTestDB(t)
	_, nhóm1, _, key1, _, user1, _ := haiNgườiMuaCùngGói(t, db)
	gieoDòngChốt(t, db, "rq-1", key1, user1, nhóm1.ID, "claude", "claude:apikey:abc123", 900_000)

	c := trầnCredential("", "claude:claude:apikey:abc123", ScopeShared, 1_000_000)
	if _, err := CredentialUsage(db, nhóm1.ID, c); err == nil {
		t.Fatalf("trần chung thiếu mã gói phải là lỗi, nó đã lặng lẽ đo theo một trục khác")
	}
}

// TestPhamViTranLaBiChan: danh sách đóng, canh lúc khai.
func TestPhamViTranLaBiChan(t *testing.T) {
	err := ValidateCredentials([]Credential{
		trầnCredential("p1", "claude", "ca-doi", 10),
	})
	if err == nil {
		t.Fatalf("phạm vi trần lạ phải bị chặn lúc khai")
	}
}

// TestBeChungCanThiGoiNgungBan: quầy bán và cổng gói phải nói CÙNG một câu.
// Bể chung cạn thì cổng sẽ từ chối mọi lượt gọi của key mua mới, nên mời mua
// tiếp là bán một thứ không dùng được.
func TestBeChungCanThiGoiNgungBan(t *testing.T) {
	db := newTestDB(t)
	pkg, nhóm1, _, key1, _, user1, _ := haiNgườiMuaCùngGói(t, db)

	if errCreds := ReplaceCredentials(db, pkg.ID, []Credential{
		trầnCredential(pkg.ID, "claude:claude:apikey:abc123", ScopeShared, 1_000_000),
	}); errCreds != nil {
		t.Fatalf("khai tập credential: %v", errCreds)
	}

	// Chưa rút gì thì gói còn bán được.
	if err := CanSell(db, pkg, "user_k-mua-2", store.Now()); err != nil {
		t.Fatalf("bể chung còn nguyên mà gói đã bị chặn bán: %v", err)
	}

	// Rút cạn trần chung.
	gieoDòngChốt(t, db, "rq-1", key1, user1, nhóm1.ID, "claude", "claude:apikey:abc123", 1_000_000)

	cạn, errDry := CredentialPoolDry(db, pkg.ID)
	if errDry != nil {
		t.Fatalf("hỏi bể chung: %v", errDry)
	}
	if !cạn {
		t.Fatalf("đã rút đủ trần chung mà bể vẫn báo còn")
	}
	err := CanSell(db, pkg, "user_k-mua-2", store.Now())
	if !errors.Is(err, ErrNotForSale) {
		t.Fatalf("bể chung cạn phải chặn bán, nhận %v", err)
	}
}

// TestMotDongTranRiengThiGoiVanBanDuoc: gói còn một dòng trần riêng thì người
// mua mới bắt đầu từ 0 trên dòng ấy, nên gói chưa cạn theo đợt bán.
func TestMotDongTranRiengThiGoiVanBanDuoc(t *testing.T) {
	db := newTestDB(t)
	pkg, nhóm1, _, key1, _, user1, _ := haiNgườiMuaCùngGói(t, db)

	if errCreds := ReplaceCredentials(db, pkg.ID, []Credential{
		trầnCredential(pkg.ID, "claude:claude:apikey:abc123", ScopeShared, 1_000_000),
		trầnCredential(pkg.ID, "codex", ScopePerBuyer, 500),
	}); errCreds != nil {
		t.Fatalf("khai tập credential: %v", errCreds)
	}
	gieoDòngChốt(t, db, "rq-1", key1, user1, nhóm1.ID, "claude", "claude:apikey:abc123", 1_000_000)

	cạn, errDry := CredentialPoolDry(db, pkg.ID)
	if errDry != nil {
		t.Fatalf("hỏi bể chung: %v", errDry)
	}
	if cạn {
		t.Fatalf("gói còn một dòng trần riêng mà đã báo cạn")
	}
}

// TestGoiKhongGhimCredentialThiKhongCoBeDeCan: đừng chặn bán một gói không hứa
// credential nào.
func TestGoiKhongGhimCredentialThiKhongCoBeDeCan(t *testing.T) {
	db := newTestDB(t)
	pkg, _, _, _, _, _, _ := haiNgườiMuaCùngGói(t, db)
	cạn, errDry := CredentialPoolDry(db, pkg.ID)
	if errDry != nil {
		t.Fatalf("hỏi bể chung: %v", errDry)
	}
	if cạn {
		t.Fatalf("gói không ghim credential nào mà báo cạn")
	}
}
