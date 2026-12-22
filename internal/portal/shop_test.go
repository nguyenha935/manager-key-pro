package portal

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// TestMuaGoiTruTienDungMotLanVaGanGoiVaoKey đi trọn một lần mua: ví bị trừ
// đúng giá, đơn hàng được ghi, key mới ra đời và gói nằm trên nó.
func TestMuaGoiTruTienDungMotLanVaGanGoiVaoKey(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	userID := h.userID(c)

	const price int64 = 3_000_000
	pkg := h.makePackage("goi co ban", price)
	if _, err := account.Recharge(h.db, userID, 10_000_000, account.ReasonRecharge,
		"nap-thu", "test", account.ReferralConfig{}); err != nil {
		t.Fatalf("nạp ví: %v", err)
	}

	status, body := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if status != http.StatusOK {
		t.Fatalf("mua gói trả %d: %v", status, body)
	}
	if plaintext, _ := body["plaintext"].(string); plaintext == "" {
		t.Fatal("mua gói sinh key mới mà không trả chuỗi nguyên văn lần nào")
	}
	key, _ := body["key"].(map[string]any)
	keyID, _ := key["id"].(string)
	if keyID == "" {
		t.Fatalf("trả lời không nói key nào vừa sinh: %v", body)
	}

	user, errRead := account.ByID(h.db, userID)
	if errRead != nil {
		t.Fatalf("đọc lại tài khoản: %v", errRead)
	}
	if user.Balance != 10_000_000-price {
		t.Fatalf("số dư còn %d, muốn %d", user.Balance, 10_000_000-price)
	}
	sum, errSum := account.LedgerSum(h.db, userID)
	if errSum != nil {
		t.Fatalf("cộng sổ cái: %v", errSum)
	}
	if sum != user.Balance {
		t.Fatalf("số dư %d khác tổng sổ cái %d", user.Balance, sum)
	}

	lines, errLines := plans.List(h.db, keyID)
	if errLines != nil {
		t.Fatalf("đọc hạn mức của key mới: %v", errLines)
	}
	if len(lines) != 1 {
		t.Fatalf("key mới có %d dòng hạn mức, muốn 1", len(lines))
	}

	// Đơn hàng phải nằm trong lịch sử, và phải nối được về chính key vừa sinh.
	_, orders := h.call(c, "GET", "/me/orders", nil, nil)
	list, _ := orders["orders"].([]any)
	if len(list) != 1 {
		t.Fatalf("có %d đơn hàng, muốn 1", len(list))
	}
	order, _ := list[0].(map[string]any)
	if order["key_id"] != keyID {
		t.Fatalf("đơn hàng trỏ về key %v, muốn %s", order["key_id"], keyID)
	}
	if order["status"] != "paid" {
		t.Fatalf("đơn hàng ở trạng thái %v, muốn paid", order["status"])
	}
}

// TestQuayBanGoiDungTenTruongTrangDoc canh một lỗi lặng: plans.Package và
// plans.Window KHÔNG khai thẻ JSON nào, nên trả thẳng chúng ra sẽ cho tên
// trường viết hoa kiểu Go, và trang hiện một quầy hàng toàn ô trống mà không
// có lỗi nào ở đâu cả.
func TestQuayBanGoiDungTenTruongTrangDoc(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	h.makePackage("goi co ban", 2_000_000)

	_, body := h.call(c, "GET", "/me/packages", nil, nil)
	list, _ := body["packages"].([]any)
	if len(list) != 1 {
		t.Fatalf("quầy bày %d gói, muốn 1", len(list))
	}
	pkg, _ := list[0].(map[string]any)
	for _, field := range []string{"id", "name", "price_credit", "duration_days", "windows"} {
		if _, found := pkg[field]; !found {
			t.Errorf("gói thiếu trường %q: %v", field, pkg)
		}
	}
	if pkg["name"] != "goi co ban" {
		t.Errorf("tên gói là %v, muốn goi co ban", pkg["name"])
	}
	if pkg["price_credit"] != float64(2_000_000) {
		t.Errorf("giá gói là %v, muốn 2000000", pkg["price_credit"])
	}
	windows, _ := pkg["windows"].([]any)
	if len(windows) != 1 {
		t.Fatalf("gói có %d dòng hạn mức, muốn 1", len(windows))
	}
	line, _ := windows[0].(map[string]any)
	for _, field := range []string{"dimension", "unit_label", "total_amount", "window_hours", "period_label"} {
		if _, found := line[field]; !found {
			t.Errorf("dòng hạn mức thiếu trường %q: %v", field, line)
		}
	}
}

func TestMuaGoiKhiViKhongDuThiKhongDongGiCa(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoingheo", "matkhaurat-dai")
	userID := h.userID(c)
	pkg := h.makePackage("goi dat", 9_000_000)

	status, _ := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if status != http.StatusPaymentRequired {
		t.Fatalf("mua khi ví rỗng trả %d, muốn 402", status)
	}
	user, errRead := account.ByID(h.db, userID)
	if errRead != nil {
		t.Fatalf("đọc lại tài khoản: %v", errRead)
	}
	if user.Balance != 0 {
		t.Fatalf("ví đổi thành %d sau một lần mua hỏng", user.Balance)
	}
	// Và không có key hay đơn hàng nào được sinh ra dở dang.
	_, keysBody := h.call(c, "GET", "/me/keys", nil, nil)
	if items, _ := keysBody["keys"].([]any); len(items) != 0 {
		t.Fatalf("một lần mua hỏng vẫn sinh %d key", len(items))
	}
	_, orders := h.call(c, "GET", "/me/orders", nil, nil)
	if items, _ := orders["orders"].([]any); len(items) != 0 {
		t.Fatalf("một lần mua hỏng vẫn ghi %d đơn hàng", len(items))
	}
}

func TestGoiDaAnThiKhongMuaDuoc(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	pkg := h.makePackage("goi da go khoi quay", 0)
	// Đi qua ĐÚNG đường mà trang quản trị đi: cho gói nghỉ bán. Ghi thẳng cột
	// visible là kiểm một trạng thái mà không phép nào trong bản chạy tạo ra.
	if err := plans.RetirePackage(h.db, pkg.ID, 0); err != nil {
		t.Fatalf("cho gói nghỉ bán: %v", err)
	}
	status, _ := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if status != http.StatusNotFound {
		t.Fatalf("mua gói đã ẩn trả %d, muốn 404", status)
	}
	// Quầy cũng không được bày nó nữa.
	_, shop := h.call(c, "GET", "/me/packages", nil, nil)
	if items, _ := shop["packages"].([]any); len(items) != 0 {
		t.Fatalf("quầy vẫn bày %d gói đã ẩn", len(items))
	}
}

// TestKiemKeyCongKhaiKhongCanDangNhap canh tầng công khai: chuỗi key LÀ bằng
// chứng, và nó chỉ mở ra tình trạng của chính key đó.
func TestKiemKeyCongKhaiKhongCanDangNhap(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("chukey", "matkhaurat-dai")
	userID := h.userID(c)
	const price int64 = 0
	pkg := h.makePackage("goi mien phi", price)

	status, body := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if status != http.StatusOK {
		t.Fatalf("mua gói miễn phí trả %d: %v", status, body)
	}
	plaintext, _ := body["plaintext"].(string)

	// Một trình duyệt hoàn toàn mới, không cookie nào.
	guest := h.client()
	status, info := h.call(guest, "GET", "/v1/key/check?key="+plaintext, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("kiểm key công khai trả %d: %v", status, info)
	}
	if masked, _ := info["masked"].(string); masked == "" || masked == plaintext {
		t.Fatalf("tuyến công khai trả %v, phải là dạng che chứ không phải chuỗi gốc", info["masked"])
	}
	// Không được lộ chủ key ra ngoài.
	if _, leaked := info["user_id"]; leaked {
		t.Fatal("tuyến kiểm key công khai lộ mã chủ sở hữu")
	}
	if _, leakedName := info["username"]; leakedName {
		t.Fatal("tuyến kiểm key công khai lộ tên chủ sở hữu")
	}

	status, logs := h.call(guest, "GET", "/v1/key/logs?key="+plaintext, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("nhật ký công khai trả %d: %v", status, logs)
	}
	if _, ok := logs["logs"].([]any); !ok {
		t.Fatalf("nhật ký công khai không trả danh sách: %v", logs)
	}

	// Chuỗi key sai thì không mở được gì.
	if status, _ := h.call(guest, "GET", "/v1/key/check?key=sk-doan-bua", nil, nil); status != http.StatusNotFound {
		t.Fatalf("chuỗi key bịa trả %d, muốn 404", status)
	}
	if userID == "" {
		t.Fatal("không đọc được mã người dùng")
	}
}

// TestQuayBanKhongRoMaCredential canh một đường rò dữ liệu, không phải một lỗi
// hiển thị.
//
// Mã của credential dạng OAuth là TÊN TỆP ĐĂNG NHẬP, và tên tệp đó chứa địa
// chỉ email của tài khoản bên thứ ba: "codex-12345678-a@gmail.com-free.json".
// Quầy bán là trang của người mua, nên trả nguyên mã sang là đưa email của
// những tài khoản người vận hành đã mua cho người ngoài đọc. Người mua cần
// biết gói mở tới nhà cung cấp nào và trần bao nhiêu; đó là tất cả.
func TestQuayBanKhongRoMaCredential(t *testing.T) {
	const mãOAuth = "codex-12345678-a@gmail.com-free.json"

	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	pkg := h.makePackage("goi ghim", 0)
	if err := plans.ReplaceCredentials(h.db, pkg.ID, []plans.Credential{
		{PackageID: pkg.ID, AccountRef: "codex:" + mãOAuth,
			CapDimension: plans.DimensionToken, CapAmount: 5000, CapWindowHours: 24},
		{PackageID: pkg.ID, AccountRef: "claude:claude:apikey:a1a1a1a1a1a1",
			CapDimension: plans.DimensionToken, CapAmount: 5000, CapWindowHours: 24},
	}); err != nil {
		t.Fatalf("ghim credential: %v", err)
	}

	_, thô := h.callRaw(c, "GET", "/me/packages", nil, nil)
	for _, rò := range []string{mãOAuth, "a@gmail.com", "a1a1a1a1a1a1", "apikey"} {
		if strings.Contains(thô, rò) {
			t.Errorf("quầy bán trả chuỗi %q, tức rò mã credential: %s", rò, thô)
		}
	}
	// Và vẫn phải nói đủ thứ người mua cần.
	for _, cần := range []string{`"provider":"codex"`, `"provider":"claude"`, `"cap_amount":5000`} {
		if !strings.Contains(thô, cần) {
			t.Errorf("quầy bán thiếu %q: %s", cần, thô)
		}
	}
}

// TestMuaGoiHongOBuocGanThiHoanTienVaKhongDeKeyMoCoi canh ĐÚNG lỗi đã có trong
// bản trước: nhánh nối đơn hàng với key `return` thẳng mà không hoàn tiền, nên
// ví bị trừ, key đã sinh, không gói nào gắn, và không dòng nào đọc được để
// biết chuyện đó đã xảy ra.
//
// Cách làm cho bước gắn hỏng mà không cần một cái móc giả: gieo một dòng hạn
// mức có đại lượng lạ thẳng vào gói. Đường tạo gói chặn nó, nhưng dữ liệu cũ
// hoặc một lần sửa tay thì không, và AttachTx đọc đúng dòng ấy rồi từ chối.
func TestMuaGoiHongOBuocGanThiHoanTienVaKhongDeKeyMoCoi(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	pkg := h.makePackage("goi hong o buoc gan", 0)
	if _, err := h.db.SQL().Exec(
		`UPDATE package_windows SET dimension = 'dai-luong-la' WHERE package_id = ?`,
		pkg.ID); err != nil {
		t.Fatalf("gieo dòng hạn mức lạ: %v", err)
	}

	_, trướcKhiMua := h.call(c, "GET", "/me", nil, nil)
	dư := func(body map[string]any) float64 {
		u, _ := body["user"].(map[string]any)
		v, _ := u["balance"].(float64)
		return v
	}
	dưTrước := dư(trướcKhiMua)

	status, _ := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if status == http.StatusOK {
		t.Fatal("gói có dòng hạn mức lạ mà vẫn mua được")
	}

	_, sauKhiMua := h.call(c, "GET", "/me", nil, nil)
	if dư(sauKhiMua) != dưTrước {
		t.Fatalf("ví còn %v, trước khi mua là %v: đơn hỏng mà không hoàn tiền",
			dư(sauKhiMua), dưTrước)
	}

	// Đơn phải mang dấu đã hoàn, để một người đọc sổ biết chuyện gì đã xảy ra.
	var đãHoàn int
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM orders WHERE status = 'refunded'`).Scan(&đãHoàn); err != nil {
		t.Fatalf("đếm đơn đã hoàn: %v", err)
	}
	if đãHoàn != 1 {
		t.Fatalf("có %d đơn mang dấu đã hoàn, muốn 1", đãHoàn)
	}

	// Và KHÔNG được để lại key mồ côi: một key không có dòng hạn mức nào là
	// một key không gọi được gì.
	var mồCôi int
	if err := h.db.SQL().QueryRow(`
		SELECT COUNT(*) FROM keys k
		 WHERE NOT EXISTS (SELECT 1 FROM key_packages WHERE key_id = k.id)`).Scan(&mồCôi); err != nil {
		t.Fatalf("đếm key mồ côi: %v", err)
	}
	if mồCôi != 0 {
		t.Fatalf("còn %d key không có dòng hạn mức nào sau khi đơn hỏng", mồCôi)
	}
}

// TestGoiGieoTronBoPresetVaoKeyMoi canh mục tiêu Cậu chốt: user không tạo được
// key, nên GÓI là nơi đặt sẵn mọi quyền hạn mà admin vốn cài tay cho từng key.
//
// Bản trước chỉ chép model và rpm, nên một gói khai chế độ log hay cách gán
// credential thì key sinh ra vẫn mang mặc định của hệ.
func TestGoiGieoTronBoPresetVaoKeyMoi(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")

	pkg, errPkg := plans.CreatePackage(h.db, plans.Package{
		ID: "pkg_preset", Name: "goi mang preset", Visible: true,
		RPM: 77, AllowedModels: []string{"claude-*"},
		LogMode: "full", BindingMode: "plugin", BindingStrategy: "round-robin",
		OverflowToWallet: true, IPAllowlist: []string{"10.0.0.1"},
	})
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}
	tổng := int64(100000)
	if err := plans.ReplaceWindows(h.db, pkg.ID, []plans.Window{{
		PackageID: pkg.ID, Dimension: plans.DimensionToken, TotalAmount: &tổng}}); err != nil {
		t.Fatalf("dòng hạn mức: %v", err)
	}

	status, body := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if status != http.StatusOK {
		t.Fatalf("mua gói trả %d: %v", status, body)
	}
	keyRow, _ := body["key"].(map[string]any)
	keyID, _ := keyRow["id"].(string)
	if keyID == "" {
		t.Fatalf("câu trả lời không mang key: %v", body)
	}

	var logMode, bindingMode, bindingStrategy, ipList string
	var rpm int
	var overflow int
	if err := h.db.SQL().QueryRow(`
		SELECT log_mode, binding_mode, binding_strategy, ip_allowlist, rpm, overflow_to_wallet
		  FROM keys WHERE id = ?`, keyID).Scan(
		&logMode, &bindingMode, &bindingStrategy, &ipList, &rpm, &overflow); err != nil {
		t.Fatalf("đọc key mới: %v", err)
	}
	for _, c := range []struct {
		tên, được, muốn string
	}{
		{"log_mode", logMode, "full"},
		{"binding_mode", bindingMode, "plugin"},
		{"binding_strategy", bindingStrategy, "round-robin"},
	} {
		if c.được != c.muốn {
			t.Errorf("key mới có %s = %q, muốn %q", c.tên, c.được, c.muốn)
		}
	}
	if rpm != 77 {
		t.Errorf("key mới có rpm = %d, muốn 77", rpm)
	}
	if overflow != 1 {
		t.Error("key mới không thừa hưởng overflow_to_wallet của gói")
	}
	if !strings.Contains(ipList, "10.0.0.1") {
		t.Errorf("key mới có danh sách IP %q, muốn chứa 10.0.0.1", ipList)
	}
}

// TestHetLuotMuaThiTuyenThatTuChoiVaQuayNoiRoLyDo đi qua ĐÚNG tuyến mà người
// mua đi, vì phép kiểm đơn vị của CanSell không nói được hai điều: tuyến có
// gọi nó không, và quầy có nói ra lý do không.
func TestHetLuotMuaThiTuyenThatTuChoiVaQuayNoiRoLyDo(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")

	một := int64(1)
	pkg, errPkg := plans.CreatePackage(h.db, plans.Package{
		ID: "pkg_motluot", Name: "goi mot luot moi nguoi", Visible: true, MaxPerUser: &một,
	})
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}
	tổng := int64(100000)
	if err := plans.ReplaceWindows(h.db, pkg.ID, []plans.Window{{
		PackageID: pkg.ID, Dimension: plans.DimensionToken, TotalAmount: &tổng}}); err != nil {
		t.Fatalf("dòng hạn mức: %v", err)
	}

	// Lượt một qua được.
	if st, bd := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil); st != http.StatusOK {
		t.Fatalf("lượt mua đầu trả %d: %v", st, bd)
	}
	// Lượt hai phải bị từ chối, và bằng 404 chứ không phải 500.
	st2, bd2 := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if st2 != http.StatusNotFound {
		t.Fatalf("lượt mua thứ hai trả %d, muốn 404: %v", st2, bd2)
	}
	if lý, _ := bd2["error"].(string); !strings.Contains(lý, "lượt") {
		t.Fatalf("câu từ chối %q không nói lý do là hết lượt", lý)
	}

	// Và QUẦY phải nói trước, để không mời bấm một nút chắc chắn bị từ chối.
	_, shop := h.call(c, "GET", "/me/packages", nil, nil)
	items, _ := shop["packages"].([]any)
	var thấy bool
	for _, it := range items {
		p, _ := it.(map[string]any)
		if p["id"] != pkg.ID {
			continue
		}
		thấy = true
		if muaĐược, _ := p["can_buy"].(bool); muaĐược {
			t.Error("quầy vẫn nói mua được gói người này đã hết lượt")
		}
		if lý, _ := p["block_reason"].(string); lý == "" {
			t.Error("quầy chặn mà không nói lý do")
		}
	}
	if !thấy {
		t.Fatalf("quầy không bày gói nào có mã %s: %v", pkg.ID, items)
	}
}

// Phạm vi nguồn của dòng cũng không được rò mã credential: quầy chỉ nói nhà
// cung cấp, kèm "một tài khoản" khi dòng áp cho một credential cụ thể.
func TestQuayBanKhongRoMaCredentialTrongPhamViNguon(t *testing.T) {
	const mãOAuth = "codex-12345678-a@gmail.com-free.json"

	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	pkg := h.makePackage("goi nguon", 0)
	tổng, riêng := int64(1000), int64(100)
	if err := plans.ReplaceWindows(h.db, pkg.ID, []plans.Window{
		{Dimension: plans.DimensionToken, TotalAmount: &tổng},
		{Dimension: plans.DimensionToken, TotalAmount: &riêng, ScopeRefs: []string{"codex:" + mãOAuth}},
	}); err != nil {
		t.Fatalf("khai dòng gói: %v", err)
	}
	_, thô := h.callRaw(c, "GET", "/me/packages", nil, nil)
	for _, rò := range []string{mãOAuth, "a@gmail.com", "12345678"} {
		if strings.Contains(thô, rò) {
			t.Errorf("quầy bán trả chuỗi %q, tức rò mã credential: %s", rò, thô)
		}
	}
	if !strings.Contains(thô, `codex (một tài khoản)`) {
		t.Errorf("quầy bán không nói dòng áp cho một tài khoản codex: %s", thô)
	}
}

// TestMuaCungLucKhongVuotGioiHan: điều kiện bán đếm đơn TRƯỚC giao dịch trừ tiền,
// nên các lượt mua tới cùng lúc từng cùng thấy "chưa mua" và cùng mua được.
func TestMuaCungLucKhongVuotGioiHan(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	userID := h.userID(c)
	một := int64(1)
	for tên, đặt := range map[string]func(*plans.Package){
		"mỗi người một lượt": func(p *plans.Package) { p.MaxPerUser = &một },
		"chỉ một suất":       func(p *plans.Package) { p.StockTotal = &một },
	} {
		pkg := h.makePackage("dùng thử "+tên, 0)
		đặt(&pkg)
		if err := h.server.chargeOrder(userID, newID("ord"), pkg, orderNewKey, ""); err != nil {
			t.Fatalf("%s: lượt đầu: %v", tên, err)
		}
		if err := h.server.chargeOrder(userID, newID("ord"), pkg, orderNewKey, ""); !errors.Is(err, plans.ErrNotForSale) {
			t.Errorf("%s: lượt thứ hai trả %v, muốn từ chối bán", tên, err)
		}
	}

	pkg := h.makePackage("dùng thử qua cổng", 0)
	if _, err := h.db.SQL().Exec(`UPDATE packages SET max_per_user = 1 WHERE id = ?`, pkg.ID); err != nil {
		t.Fatal(err)
	}
	var được atomic.Int64
	var chờ sync.WaitGroup
	for range 8 {
		chờ.Go(func() {
			status, body := h.call(c, "POST", "/me/orders", map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
			switch status {
			case http.StatusOK:
				được.Add(1)
			case http.StatusNotFound:
			default:
				t.Errorf("mua cùng lúc trả %d: %v", status, body)
			}
		})
	}
	chờ.Wait()
	if được.Load() != 1 {
		t.Errorf("tám lượt mua cùng lúc được %d gói, muốn 1", được.Load())
	}
}
