package plans

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const hour = int64(3600_000)

// TestCuaSoDangChayLaHamThuan canh phép tính, vì mọi thứ còn lại đứng trên nó.
func TestCuaSoDangChayLaHamThuan(t *testing.T) {
	const anchor = int64(1_000_000_000)
	for _, tc := range []struct {
		ten    string
		now    int64
		window int64
		want   int64
	}{
		{"ngay tại mốc neo", anchor, 1, anchor},
		{"trước mốc neo thì không lùi", anchor - hour, 1, anchor},
		{"giữa cửa sổ đầu", anchor + hour/2, 1, anchor},
		{"đúng ranh giới thứ nhất", anchor + hour, 1, anchor + hour},
		{"một mili giây trước ranh giới", anchor + hour - 1, 1, anchor},
		{"bỏ lỡ ba cửa sổ", anchor + 3*hour + 5, 1, anchor + 3*hour},
		{"cửa sổ năm giờ", anchor + 11*hour, 5, anchor + 10*hour},
		{"không có chu kỳ thì trả mốc neo", anchor + 99*hour, 0, anchor},
	} {
		if got := CurrentCycleStart(anchor, tc.window, tc.now); got != tc.want {
			t.Errorf("%s: ra %d, muốn %d (lệch %d)", tc.ten, got, tc.want, got-tc.want)
		}
	}
}

// TestPhanDaDungCuaCuaSoDaDongLaKhong canh luật trung tâm.
func TestPhanDaDungCuaCuaSoDaDongLaKhong(t *testing.T) {
	now := store.Now()
	line := KeyPackage{
		QuotaMode: ModeRolling, WindowHours: 1,
		CycleStart: now - 3*hour, UsedRaw: 900, UsedCycle: now - 3*hour,
	}
	if got := line.EffectiveUsed(now); got != 0 {
		t.Fatalf("nhãn thuộc cửa sổ ba giờ trước mà phần đã dùng hiệu lực = %d", got)
	}
	// Nhãn của chính cửa sổ đang chạy thì con số vẫn đứng.
	line.UsedCycle = line.CurrentCycleStart(now)
	if got := line.EffectiveUsed(now); got != 900 {
		t.Fatalf("nhãn đúng cửa sổ mà phần đã dùng = %d, muốn 900", got)
	}
	// Gói trọn đời không có chu kỳ nên con số luôn đứng.
	life := KeyPackage{QuotaMode: ModeLifetime, UsedRaw: 900}
	if got := life.EffectiveUsed(now); got != 900 {
		t.Fatalf("gói trọn đời bị coi là hết chu kỳ: %d", got)
	}
}

// putRollingLine dựng một dòng chu kỳ với cửa sổ đã lùi về quá khứ và phần đã
// dùng CẠN SẠCH, mang nhãn của chính cửa sổ cũ ấy.
//
// Đây đúng là trạng thái mà bản trước để lại sau khi một chu kỳ trôi qua mà
// chưa ai làm mới.
func putRollingLine(t *testing.T, db *store.DB, id, keyID, userID string, total, used, windowHours int64) {
	t.Helper()
	now := store.Now()
	start := now - 3*windowHours*hour
	if _, err := db.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority,
			quota_mode, dimension, total_amount, used_amount, used_cycle, window_hours,
			cycle_start, cycle_end, valid_until, status, created_at, updated_at, created_by)
		VALUES (?,?,?,?,0,'rolling','credit',?,?,?,?,?,?,-1,'active',?,?,'thu')`,
		id, keyID, userID, "g_"+id, total, used, start, windowHours, start, start+windowHours*hour,
		now, now); err != nil {
		t.Fatalf("dựng dòng chu kỳ: %v", err)
	}
}

// usedOf đọc con số thô trong bảng. Dùng nó thay cho giá trị trả về của
// ConsumeTxAs: hàm ấy trả số TRỪ ĐƯỢC của riêng lượt đó, không phải phần đã
// dùng sau lượt đó.
func usedOf(t *testing.T, db *store.DB, id string) int64 {
	t.Helper()
	var used int64
	if err := db.SQL().QueryRow(
		`SELECT used_amount FROM key_packages WHERE id = ?`, id).Scan(&used); err != nil {
		t.Fatalf("đọc phần đã dùng của %s: %v", id, err)
	}
	return used
}

// TestKhongLamMoiVanPhucVuDung là phép chứng minh của cả đợt sửa này.
//
// Không một lượt làm mới nào chạy. Cửa sổ lưu trong bảng đã đóng từ ba nhịp
// trước và phần đã dùng đang cạn sạch. Nếu tính đúng đắn còn phụ thuộc vào ai
// đó nhớ gọi RenewDue thì phép kiểm này đỏ.
func TestKhongLamMoiVanPhucVuDung(t *testing.T) {
	db := newTestDB(t)
	user := seedKey(t, db, "key_nolamoi")
	putRollingLine(t, db, "kp_nolamoi", "key_nolamoi", user, 1000, 1000, 1)
	now := store.Now()

	chain, errChain := EligibleChain(db, "key_nolamoi", now)
	if errChain != nil {
		t.Fatalf("đọc chuỗi nhóm: %v", errChain)
	}
	if len(chain) != 1 {
		t.Fatalf("có %d nhóm dùng được, muốn 1: cửa sổ mới phải mở dù không ai làm mới", len(chain))
	}
	if !chain[0].HasRoomAt(now) {
		t.Fatal("nhóm bị coi là hết chỗ trong khi cửa sổ mới vừa mở")
	}

	// Và phép trừ phải tính trên cửa sổ MỚI, không cộng dồn vào con số cũ.
	if err := db.Tx(func(tx *sql.Tx) error {
		_, errConsume := ConsumeTxAs(tx, MoveInput{
			KeyPackageID: "kp_nolamoi", KeyID: "key_nolamoi",
			Action: ActionHold, Delta: 300, Actor: "thu",
		})
		return errConsume
	}); err != nil {
		t.Fatalf("trừ hạn mức: %v", err)
	}
	if after := usedOf(t, db, "kp_nolamoi"); after != 300 {
		t.Fatalf("sau khi trừ 300 trên cửa sổ mới, phần đã dùng = %d, muốn 300", after)
	}
}

// TestHaiLuotTruQuaRanhGioiCongDonVoiNhau canh tính nguyên tử.
//
// Hai lượt trừ liên tiếp qua cùng một ranh giới phải cộng dồn với nhau, chứ
// không được lượt nào cũng tự coi mình là lượt đầu của cửa sổ mới.
func TestHaiLuotTruQuaRanhGioiCongDonVoiNhau(t *testing.T) {
	db := newTestDB(t)
	user := seedKey(t, db, "key_haiLuot")
	putRollingLine(t, db, "kp_haiLuot", "key_haiLuot", user, 1000, 1000, 1)

	for i := 0; i < 2; i++ {
		if err := db.Tx(func(tx *sql.Tx) error {
			_, errConsume := ConsumeTxAs(tx, MoveInput{
				KeyPackageID: "kp_haiLuot", KeyID: "key_haiLuot",
				Action: ActionHold, Delta: 200, Actor: "thu",
			})
			return errConsume
		}); err != nil {
			t.Fatalf("lượt trừ %d: %v", i+1, err)
		}
	}
	if last := usedOf(t, db, "kp_haiLuot"); last != 400 {
		t.Fatalf("hai lượt trừ 200 để lại %d, muốn 400", last)
	}
}

// TestSoSoVaConSoLuuKhopSauKhiVuotRanhGioi canh sổ và con số lưu không
// rời nhau, vì đó là bất biến verify-prod canh trên máy thật.
func TestSoSoVaConSoLuuKhopSauKhiVuotRanhGioi(t *testing.T) {
	db := newTestDB(t)
	user := seedKey(t, db, "key_so")
	putRollingLine(t, db, "kp_so", "key_so", user, 1000, 700, 1)

	if err := db.Tx(func(tx *sql.Tx) error {
		_, errConsume := ConsumeTxAs(tx, MoveInput{
			KeyPackageID: "kp_so", KeyID: "key_so",
			Action: ActionHold, Delta: 250, Actor: "thu",
		})
		return errConsume
	}); err != nil {
		t.Fatalf("trừ hạn mức: %v", err)
	}

	var used, delta int64
	if err := db.SQL().QueryRow(
		`SELECT used_amount FROM key_packages WHERE id = 'kp_so'`).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL().QueryRow(`
		SELECT COALESCE(SUM(delta),0) FROM quota_ledger
		 WHERE key_package_id = 'kp_so'`).Scan(&delta); err != nil {
		t.Fatal(err)
	}
	if used != 250 || delta != 250 {
		t.Fatalf("con số lưu %d, tổng sổ %d, muốn cả hai bằng 250: phần của cửa sổ cũ phải rơi lại", used, delta)
	}
}

// lệchSổ chạy ĐÚNG câu đối chiếu của scripts/verify-prod, trả số dòng lệch.
func lệchSổ(t *testing.T, db *store.DB) int {
	t.Helper()
	raw, err := os.ReadFile("../../scripts/verify-prod")
	if err != nil {
		t.Fatal(err)
	}
	_, sau, thấy := strings.Cut(string(raw), `check "hạn mức đã dùng lệch tổng sổ hạn mức"`)
	_, sau, mở := strings.Cut(sau, `"`)
	câu, _, đóng := strings.Cut(sau, `"`)
	if !thấy || !mở || !đóng {
		t.Fatal("không tìm thấy câu đối chiếu trong scripts/verify-prod")
	}
	var n int
	if err := db.SQL().QueryRow(câu).Scan(&n); err != nil {
		t.Fatalf("chạy câu đối chiếu: %v", err)
	}
	return n
}

// TestDoiChieuSoDungSauKhiChuKyGiuPhanDaDung: phần dùng chốt sau mốc được giữ
// khi chu kỳ đẩy, mà dòng sổ của nó nằm TRƯỚC dấu mốc. Câu đối chiếu chạy trên
// máy thật phải coi đó là khớp, và vẫn bắt được một con số lệch thật.
func TestDoiChieuSoDungSauKhiChuKyGiuPhanDaDung(t *testing.T) {
	db := newTestDB(t)
	user := seedKey(t, db, "key_dc")
	now := store.Now()
	putRollingLine(t, db, "kp_dc", "key_dc", user, 1000, 0, 1)
	if _, err := db.SQL().Exec(`UPDATE key_packages SET cycle_start = ?, cycle_end = ?, used_cycle = 0 WHERE id = 'kp_dc'`,
		now-hour-60_000, now-60_000); err != nil {
		t.Fatal(err)
	}
	dùng := func(n int64) {
		t.Helper()
		if err := db.Tx(func(tx *sql.Tx) error {
			_, err := ConsumeTxAs(tx, MoveInput{KeyPackageID: "kp_dc", KeyID: "key_dc", Action: ActionUsage, Delta: n, Actor: "thu"})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	dùng(250)
	if err := RenewDue(db, "key_dc", store.Now()); err != nil {
		t.Fatal(err)
	}
	dùng(40)
	if got := usedOf(t, db, "kp_dc"); got != 290 {
		t.Fatalf("phần đã dùng %d, muốn 290", got)
	}
	if n := lệchSổ(t, db); n != 0 {
		t.Errorf("dữ liệu đúng mà câu đối chiếu báo lệch %d dòng", n)
	}
	if _, err := db.SQL().Exec(`UPDATE key_packages SET used_amount = 291 WHERE id = 'kp_dc'`); err != nil {
		t.Fatal(err)
	}
	if n := lệchSổ(t, db); n != 1 {
		t.Errorf("con số lệch thật mà câu đối chiếu báo %d dòng, muốn 1", n)
	}
}
