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

// Cửa lọc quan trọng nhất của vòng làm mới: không ai đặt trần thì không dò.
func TestKhôngAiĐặtTrầnThìKhôngDòMộtLượtNào(t *testing.T) {
	db := mởDB(t)
	targets, err := TargetsForCaps(db)
	if err != nil {
		t.Fatalf("liệt kê mục tiêu: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("bảng ràng buộc rỗng mà ra %d mục tiêu", len(targets))
	}
	h := &fakeHost{status: 200, body: `{}`}
	rep := Refresh(context.Background(), db, h, targets, 1000)
	if rep.ĐãDò != 0 || h.lastURL != "" {
		t.Errorf("không có mục tiêu mà vẫn gọi ra ngoài: %s", rep)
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
