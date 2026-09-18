package quota

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// NULL phải đi qua cả vòng ghi rồi đọc mà vẫn là NULL.
//
// Đây là chỗ một cột "NOT NULL DEFAULT 0" sẽ âm thầm biến "nhà cung cấp không
// khai" thành "đã cạn", và không phép kiểm nào ở tầng trên bắt được.
func TestKhôngKhaiGhiRồiĐọcVẫnLàKhôngKhai(t *testing.T) {
	db := mởDB(t)
	o := NoReading(DimPercent)
	o.AuthID = "cre-1"
	o.Source = "probe:thử"
	if err := Save(db, o, 1000); err != nil {
		t.Fatalf("ghi: %v", err)
	}
	rows, err := Load(db, "cre-1")
	if err != nil {
		t.Fatalf("đọc: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("đọc ra %d hàng, muốn 1", len(rows))
	}
	if rows[0].RemainingPercent != nil {
		t.Errorf("phần trăm còn lại = %v, muốn nil — nhà cung cấp không khai",
			*rows[0].RemainingPercent)
	}
	if _, ok := rows[0].PercentUsed(); ok {
		t.Error("đọc lại từ cơ sở dữ liệu mà hoá ra có số")
	}
}

func TestKhaiĐãCạnGhiRồiĐọcVẫnLàĐãCạn(t *testing.T) {
	db := mởDB(t)
	o := FromRemainingPercent(0, DimPercent)
	o.AuthID = "cre-1"
	if err := Save(db, o, 1000); err != nil {
		t.Fatalf("ghi: %v", err)
	}
	rows, _ := Load(db, "cre-1")
	if len(rows) != 1 || rows[0].RemainingPercent == nil {
		t.Fatalf("hàng đọc ra = %+v, muốn có phần trăm", rows)
	}
	got, ok := rows[0].PercentUsed()
	if !ok || got != 100 {
		t.Errorf("ra (%v, %v), muốn (100, true)", got, ok)
	}
}

// Một lần dò THẤT BẠI phải tiến mốc thử mà giữ nguyên con số đọc được trước
// đó. Xoá con số là tự làm mù mình vì một lỗi mạng.
func TestDòThấtBạiGiữNguyênConSốCũVàTiếnMốcThử(t *testing.T) {
	db := mởDB(t)
	o := FromUsedTotal(100, 400, DimRequest)
	o.AuthID = "cre-1"
	if err := Save(db, o, 1000); err != nil {
		t.Fatalf("ghi: %v", err)
	}
	if err := MarkAttempt(db, "cre-1", "", 50_000, "hạn mức kiro trả 503"); err != nil {
		t.Fatalf("ghi lần thử: %v", err)
	}
	rows, _ := Load(db, "cre-1")
	if len(rows) != 1 {
		t.Fatalf("đọc ra %d hàng, muốn 1", len(rows))
	}
	r := rows[0]
	if got, ok := r.PercentUsed(); !ok || got != 25 {
		t.Errorf("sau lần dò lỗi ra (%v, %v), muốn giữ (25, true)", got, ok)
	}
	if r.AttemptedAt != 50_000 {
		t.Errorf("mốc thử = %d, muốn tiến lên 50000", r.AttemptedAt)
	}
	if r.ObservedAt != 1000 {
		t.Errorf("mốc đọc = %d, muốn giữ 1000", r.ObservedAt)
	}
	if r.FailCount != 1 || r.FailNote == "" {
		t.Errorf("số lần lỗi = %d, ghi chú = %q, muốn 1 và khác rỗng", r.FailCount, r.FailNote)
	}
}

// Sàn ba mươi giây tính từ lần THỬ gần nhất, kể cả lần thử lỗi. Đây là cách
// một lần dò lỗi không khuếch đại thành một loạt lời gọi vào nhà cung cấp đang
// trả 429.
func TestSànBaMươiGiâyTínhCảLầnThửLỗi(t *testing.T) {
	r := Row{AttemptedAt: 100_000, Observation: Observation{ObservedAt: 0}}
	if DueForProbe(r, 120_000) {
		t.Error("mới thử hai mươi giây trước mà đã cho dò lại")
	}
	if !DueForProbe(r, 131_000) {
		t.Error("đã qua ba mươi giây mà vẫn chặn")
	}
}

// Có con số còn hạn thì KHÔNG dò lại. Giữa kỳ là việc của phép đếm tại chỗ.
func TestCònHạnThìKhôngDòLại(t *testing.T) {
	now := int64(1_000_000)
	con := Row{
		AttemptedAt: now - 60_000,
		Observation: Observation{ObservedAt: now - 60_000, ResetAt: now + 3_600_000},
	}
	if DueForProbe(con, now) {
		t.Error("bản chụp còn hạn mà vẫn dò lại")
	}
	het := Row{
		AttemptedAt: now - 60_000,
		Observation: Observation{ObservedAt: now - 60_000, ResetAt: now - 1},
	}
	if !DueForProbe(het, now) {
		t.Error("bản chụp đã qua mốc làm mới mà không dò lại")
	}
}

// Phép đếm tại chỗ neo vào mốc của bản chụp, KHÔNG đếm cả lịch sử.
//
// Đây là bài học 9router ghi ở lifetimeStartedAt: thiếu mốc neo thì một
// credential chạy nhiều tháng bị coi là cạn ngay giây đầu tiên bật trần.
func TestĐếmTạiChỗNeoVàoMốcBảnChụp(t *testing.T) {
	db := mởDB(t)
	// Ba lượt TRƯỚC mốc neo, hai lượt SAU.
	thêmDòngChốt(t, db, "cre-1", 1_000, 100)
	thêmDòngChốt(t, db, "cre-1", 2_000, 100)
	thêmDòngChốt(t, db, "cre-1", 3_000, 100)
	thêmDòngChốt(t, db, "cre-1", 11_000, 100)
	thêmDòngChốt(t, db, "cre-1", 12_000, 100)

	got, err := CountSince(db, "cre-1", 10_000)
	if err != nil {
		t.Fatalf("đếm: %v", err)
	}
	if got.Requests != 2 {
		t.Errorf("đếm được %d lượt, muốn 2 — ba lượt trước mốc neo KHÔNG được tính",
			got.Requests)
	}
	if got.Tokens != 200 {
		t.Errorf("đếm được %d token, muốn 200", got.Tokens)
	}
}

func TestĐếmTạiChỗChỉVàoKhiNhàCungCấpKhôngKhaiMứcDùng(t *testing.T) {
	db := mởDB(t)
	thêmDòngChốt(t, db, "cre-1", 11_000, 100)
	thêmDòngChốt(t, db, "cre-1", 12_000, 100)

	// Nhà cung cấp KHAI mức dùng: con số của họ thắng, vì nó gồm cả phần tiêu
	// qua đường khác mà MKP không thấy.
	khai := FromUsedTotal(300, 400, DimRequest)
	khai.AuthID = "cre-1"
	khai.ObservedAt = 10_000
	khai.Source = "probe:thử"
	got, err := ApplyLocal(db, khai, 13_000)
	if err != nil {
		t.Fatalf("áp phép đếm tại chỗ: %v", err)
	}
	if pct, _ := got.PercentUsed(); pct != 75 {
		t.Errorf("nhà cung cấp khai 300 trên 400 mà ra %v phần trăm, muốn giữ 75", pct)
	}
	if got.Source != "probe:thử" {
		t.Errorf("nguồn = %q, muốn giữ nguyên vì không dùng phép đếm tại chỗ", got.Source)
	}

	// Nhà cung cấp KHÔNG khai mức dùng: phép đếm tại chỗ vào thay, và nguồn
	// phải nói rõ đây là số tự suy.
	im := FromUsedTotal(0, 400, DimRequest)
	im.AuthID = "cre-1"
	im.ObservedAt = 10_000
	im.Source = "probe:thử"
	got, err = ApplyLocal(db, im, 13_000)
	if err != nil {
		t.Fatalf("áp phép đếm tại chỗ: %v", err)
	}
	if got.Used != 2 {
		t.Errorf("mức dùng = %v, muốn 2 lượt MKP tự đếm", got.Used)
	}
	if pct, _ := got.PercentUsed(); pct != 0.5 {
		t.Errorf("2 trên 400 ra %v phần trăm, muốn 0,5", pct)
	}
	if got.Source != "probe:thử+local" {
		t.Errorf("nguồn = %q, muốn nói rõ có phần tự suy", got.Source)
	}
}

func TestKhôngCóMẫuSốThìPhépĐếmTạiChỗKhôngLàmGì(t *testing.T) {
	db := mởDB(t)
	thêmDòngChốt(t, db, "cre-1", 11_000, 100)
	// codex và antigravity chỉ cho phần trăm, không cho mẫu số: không quy được
	// một lượt thành bao nhiêu phần trăm, nên KHÔNG được đoán.
	o := FromRemainingPercent(60, DimPercent)
	o.AuthID = "cre-1"
	o.ObservedAt = 10_000
	got, err := ApplyLocal(db, o, 13_000)
	if err != nil {
		t.Fatalf("áp phép đếm tại chỗ: %v", err)
	}
	if pct, _ := got.PercentUsed(); pct != 40 {
		t.Errorf("ra %v phần trăm, muốn giữ nguyên 40 của nhà cung cấp", pct)
	}
	if got.Used != 0 {
		t.Errorf("mức dùng = %v, muốn 0 vì không có mẫu số để đếm vào", got.Used)
	}
}

// KHÔNG AI ĐẶT TRẦN THÌ VẪN PHẢI DÒ.
//
// Đây là phép kiểm thay cho một phép kiểm cũ canh đúng điều ngược lại. Phép
// kiểm cũ tên là "không ai đặt trần thì không dò một lượt nào", và nó xanh
// suốt, trong khi hậu quả trên máy thật là: bảng ràng buộc rỗng hoàn toàn, nên
// vòng dò xét 0 credential và đường dò chủ động chưa từng chạy một lần nào.
// Sáu bể duy nhất có trong bảng đều đến từ nguồn bị động đọc tiêu đề phản hồi.
//
// Một phép kiểm canh đúng cái tiền đề sai thì nó bảo vệ lỗi chứ không bắt lỗi.
func TestChưaĐặtTrầnVẫnDòĐượcCredentialOAuth(t *testing.T) {
	db := mởDB(t)
	thêmCredential(t, db, "cre-oauth", "codex", "oauth", "")
	targets, err := TargetsProbeable(db)
	if err != nil {
		t.Fatalf("liệt kê mục tiêu: %v", err)
	}
	if len(targets) != 1 || targets[0].AuthID != "cre-oauth" {
		t.Fatalf("mong đúng cre-oauth, ra %+v", targets)
	}
}

// Credential api-key KHÔNG được đưa vào vòng dò của một đường đòi OAuth.
//
// Cả 17 credential mang tên nhà cung cấp claude trên máy thật đều là
// claude:apikey trỏ vào reseller. Đưa chúng vào vòng là mỗi lượt thêm 17 lần
// thử chắc chắn thất bại, và bảng hạn mức đầy ghi chú lỗi cho một điều không
// phải lỗi.
func TestApikeyKhôngVàoVòngDòCủaĐườngĐòiOAuth(t *testing.T) {
	db := mởDB(t)
	thêmCredential(t, db, "cre-apikey", "claude", "claude:apikey", "")
	targets, err := TargetsProbeable(db)
	if err != nil {
		t.Fatalf("liệt kê mục tiêu: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("api-key vào được vòng dò đòi OAuth: %+v", targets)
	}
	if Probeable("claude", "", "claude:apikey") {
		t.Error("Probeable nói api-key claude dò được")
	}
	if !Probeable("claude", "", "oauth") {
		t.Error("Probeable nói OAuth claude không dò được")
	}
}

// Credential đang bị trần phần trăm CHẶN xếp trước, vì con số của nó đang được
// dùng để từ chối request, nên nó già đi là chặn sai chiều.
func TestCredentialCóTrầnPhầnTrămXếpTrước(t *testing.T) {
	db := mởDB(t)
	thêmCredential(t, db, "aaa-khong-tran", "codex", "oauth", "")
	thêmCredential(t, db, "zzz-co-tran", "codex", "oauth", "")
	thêmRàngBuộcTrầnPhầnTrăm(t, db, "zzz-co-tran")
	targets, err := TargetsProbeable(db)
	if err != nil {
		t.Fatalf("liệt kê mục tiêu: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("mong 2 mục tiêu, ra %d", len(targets))
	}
	if targets[0].AuthID != "zzz-co-tran" {
		t.Errorf("mục tiêu đầu là %q, muốn credential đang bị trần chặn", targets[0].AuthID)
	}
}

// Credential máy chủ không còn thấy, hoặc người vận hành đã tắt, thì không dò:
// 110 hàng trên máy thật không nguồn nào còn thấy, và dò chúng là gọi ra ngoài
// cho những credential đã không còn phục vụ lượt nào.
func TestCredentialĐãGỡHoặcĐãTắtThìKhôngDò(t *testing.T) {
	db := mởDB(t)
	thêmCredential(t, db, "cre-gone", "codex", "oauth", "gone")
	thêmCredential(t, db, "cre-tat", "codex", "oauth", "")
	nếuLỗi(t, db, `UPDATE upstream_accounts SET disabled = 1 WHERE id = 'cre-tat'`)
	targets, err := TargetsProbeable(db)
	if err != nil {
		t.Fatalf("liệt kê mục tiêu: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("dò cả credential đã gỡ hoặc đã tắt: %+v", targets)
	}
}

// Không có mục tiêu thì không một lời gọi nào ra ngoài. Phần này của phép kiểm
// cũ vẫn đúng và vẫn cần: nó canh chính vòng lặp, không canh cửa lọc.
func TestKhôngCóMụcTiêuThìKhôngGọiRaNgoài(t *testing.T) {
	db := mởDB(t)
	h := &fakeHost{status: 200, body: `{}`}
	rep := Refresh(context.Background(), db, h, nil, 1000, 0)
	if rep.ĐãDò != 0 || h.lastURL != "" {
		t.Errorf("không có mục tiêu mà vẫn gọi ra ngoài: %s", rep)
	}
}

// Thất bại liên tiếp thì VÒNG ĐỊNH KỲ giãn khoảng nghỉ.
//
// Sàn ba mươi giây một mình không đủ: vòng dò năm phút một lượt sẽ gọi lại
// mọi lượt, tức mười hai lần một giờ, cho một đường chắc chắn không trả về gì.
// Sáu credential codex trên máy thật đang mang trạng thái error nằm đúng trong
// hình ấy.
func TestThấtBạiNhiềuLầnThìGiãnKhoảngNghỉ(t *testing.T) {
	// Ba lần lỗi: sàn là 30 giây nhân 2^3, tức bốn phút.
	r := Row{FailCount: 3, AttemptedAt: 1_000_000}
	if DueForProbe(r, 1_000_000+2*60_000) {
		t.Error("hai phút sau ba lần lỗi đã cho dò lại")
	}
	if !DueForProbe(r, 1_000_000+5*60_000) {
		t.Error("năm phút sau ba lần lỗi vẫn chưa cho dò lại")
	}
	// Số mũ chặn ở tám, nên khoảng nghỉ không bao giờ dài hơn hai giờ mười
	// phút: một credential hỏng hẳn vẫn tự sống lại được trong ngày mà không
	// cần ai bấm gì. Đây là phép kiểm canh chính cái chặn ấy.
	lâu := Row{FailCount: 50, AttemptedAt: 1_000_000}
	if DueForProbe(lâu, 1_000_000+60*60*1000) {
		t.Error("một giờ sau năm mươi lần lỗi đã cho dò lại")
	}
	if !DueForProbe(lâu, 1_000_000+3*60*60*1000) {
		t.Error("ba giờ sau vẫn chưa cho dò lại, cái chặn ở tám không ăn")
	}
}

// NÚT DÒ TAY KHÔNG BỊ BACKOFF KHOÁ.
//
// Người vận hành bấm nút thường là vừa sửa xong credential và đang muốn biết
// kết quả. Một cái sàn sáu giờ ở đây biến nút thành vô dụng đúng lúc nó cần
// nhất. Chỉ sàn ba mươi giây áp lên họ.
func TestNútDòTayChỉChịuSànBaMươiGiây(t *testing.T) {
	r := Row{FailCount: 8, AttemptedAt: 1_000_000}
	if DueForProbeNow(r, 1_000_000+10_000) {
		t.Error("mười giây sau đã cho bấm dò lại")
	}
	if !DueForProbeNow(r, 1_000_000+31_000) {
		t.Error("ba mươi một giây sau vẫn khóa nút dò tay")
	}
	// Và nó cũng bỏ qua phép hỏi "bản chụp còn tươi không": người bấm nút
	// đang muốn một con số MỚI, không phải con số cũ còn trong hạn.
	tươi := Row{AttemptedAt: 1_000_000, Observation: Observation{
		ObservedAt: 1_000_000, ResetAt: 9_000_000_000_000}}
	tươi.ObservedAt = 1_000_000
	if DueForProbe(tươi, 1_000_000+60_000) {
		t.Error("vòng định kỳ dò lại một bản chụp còn tươi")
	}
	if !DueForProbeNow(tươi, 1_000_000+60_000) {
		t.Error("nút dò tay không dò lại được bản chụp còn tươi")
	}
}

// -------------------------------------------------------------- phụ trợ

func mởDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// thêmDòngChốt ghi một dòng chốt tiền đã phục vụ cho một credential.
// thêmCredential dựng một hàng upstream_accounts tối thiểu để thử cửa lọc.
func thêmCredential(t *testing.T, db *store.DB, id, provider, kind, status string) {
	t.Helper()
	_, err := db.SQL().Exec(`
		INSERT INTO upstream_accounts
			(id, auth_index, provider, kind, status, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?, 1, 1)`, id, id, provider, kind, status)
	if err != nil {
		t.Fatalf("thêm credential %s: %v", id, err)
	}
}

// thêmRàngBuộcTrầnPhầnTrăm gán một trần phần trăm cho một credential.
//
// Nó dựng cả người dùng và key, vì khoá ngoài đang bật: một ràng buộc không
// treo lơ lủng được, và phép kiểm phải dựng đúng hình dạng dữ liệu thật.
func thêmRàngBuộcTrầnPhầnTrăm(t *testing.T, db *store.DB, accountRef string) {
	t.Helper()
	nếuLỗi(t, db, `INSERT OR IGNORE INTO users (id, username, referral_code, created_at)
		VALUES ('nd-thu', 'nguoi-thu', 'ma-thu', 1)`)
	nếuLỗi(t, db, `INSERT OR IGNORE INTO keys
			(id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('key-thu', 'nd-thu', 'bam-thu', x'00', x'00', 1, 1)`)
	_, err := db.SQL().Exec(`
		INSERT INTO key_account_bindings
			(key_id, account_ref, share_percent, priority, enabled, cap_kind, created_at)
		VALUES ('key-thu', ?, 100, 0, 1, 'quota_percent', 1)`, accountRef)
	if err != nil {
		t.Fatalf("thêm ràng buộc cho %s: %v", accountRef, err)
	}
}

func nếuLỗi(t *testing.T, db *store.DB, câu string) {
	t.Helper()
	if _, err := db.SQL().Exec(câu); err != nil {
		t.Fatalf("chạy %q: %v", câu, err)
	}
}

func thêmDòngChốt(t *testing.T, db *store.DB, authID string, at, tokens int64) {
	t.Helper()
	id := fmt.Sprintf("req-%s-%d", authID, at)
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, started_at)
		VALUES (?, 'k1', 'u1', ?)`, id, at); err != nil {
		t.Fatalf("thêm request: %v", err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id,
		    auth_id, total_tokens, settled_at, settled_by)
		VALUES (?, 'served', 'chat', 'k1', 'u1', ?, ?, ?, 'test')`,
		id, authID, tokens, at); err != nil {
		t.Fatalf("thêm dòng chốt: %v", err)
	}
}
