package account

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// openDB mở một tệp dữ liệu mới cho mỗi phép kiểm. Tệp thật chứ không phải bộ
// nhớ: phép chống ghi hai lần dựa vào khoá ghi của SQLite, và chế độ bộ nhớ
// không cho kiểm được điều đó.
func openDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func mustCreate(t *testing.T, db *store.DB, in CreateUserInput) User {
	t.Helper()
	u, errCreate := Create(db, in)
	if errCreate != nil {
		t.Fatalf("tạo người dùng %q: %v", in.Username, errCreate)
	}
	return u
}

// adjust chạy AdjustBalance trong một giao dịch riêng, đúng như người gọi thật.
func adjust(t *testing.T, db *store.DB, userID string, delta int64, reason string) (int64, error) {
	t.Helper()
	var after int64
	errTx := db.Tx(func(tx *sql.Tx) error {
		balance, errAdjust := AdjustBalance(tx, userID, delta, reason, "", "test", "")
		if errAdjust != nil {
			return errAdjust
		}
		after = balance
		return nil
	})
	return after, errTx
}

func balanceOf(t *testing.T, db *store.DB, userID string) int64 {
	t.Helper()
	u, errUser := ByID(db, userID)
	if errUser != nil {
		t.Fatalf("đọc người dùng: %v", errUser)
	}
	return u.Balance
}

// requireInvariant canh bất biến trung tâm của ví: số dư bằng tổng sổ cái.
func requireInvariant(t *testing.T, db *store.DB, userID string) {
	t.Helper()
	sum, errSum := LedgerSum(db, userID)
	if errSum != nil {
		t.Fatalf("cộng sổ cái: %v", errSum)
	}
	if balance := balanceOf(t, db, userID); balance != sum {
		t.Fatalf("số dư %d khác tổng sổ cái %d", balance, sum)
	}
}

func TestBalanceAlwaysMatchesLedger(t *testing.T) {
	db := openDB(t)
	u := mustCreate(t, db, CreateUserInput{Username: "người dùng một"})

	if _, errRecharge := Recharge(db, u.ID, 5_000_000, ReasonRecharge, "tx-1", "admin",
		ReferralConfig{}); errRecharge != nil {
		t.Fatalf("nạp tiền: %v", errRecharge)
	}
	requireInvariant(t, db, u.ID)

	for _, step := range []struct {
		delta  int64
		reason string
	}{
		{-1_200_000, ReasonUsage},
		{-800_000, ReasonPurchase},
		{300_000, ReasonRefund},
		{-50_000, ReasonHold},
		{50_000, ReasonRelease},
		{-1, ReasonAdjust},
	} {
		if _, errAdjust := adjust(t, db, u.ID, step.delta, step.reason); errAdjust != nil {
			t.Fatalf("chuyển %d vì %s: %v", step.delta, step.reason, errAdjust)
		}
		requireInvariant(t, db, u.ID)
	}

	if balance := balanceOf(t, db, u.ID); balance != 3_299_999 {
		t.Fatalf("số dư cuối là %d, mong đợi 3.299.999", balance)
	}

	// Dòng sổ cái cuối cùng phải mang đúng số dư sau khi chuyển, nếu không thì
	// màn hình lịch sử ví nói một con số khác với ví.
	entries, errLedger := Ledger(db, u.ID, 10)
	if errLedger != nil {
		t.Fatalf("đọc sổ cái: %v", errLedger)
	}
	if len(entries) != 7 {
		t.Fatalf("có %d dòng sổ cái, mong đợi 7", len(entries))
	}
	if entries[0].BalanceAfter != 3_299_999 {
		t.Fatalf("dòng mới nhất ghi số dư %d, mong đợi 3.299.999", entries[0].BalanceAfter)
	}
}

func TestPrepaidNeverGoesNegative(t *testing.T) {
	db := openDB(t)
	u := mustCreate(t, db, CreateUserInput{Username: "ví trả trước"})
	if _, errRecharge := Recharge(db, u.ID, 1_000, ReasonRecharge, "tx-1", "admin",
		ReferralConfig{}); errRecharge != nil {
		t.Fatalf("nạp tiền: %v", errRecharge)
	}

	if _, errSpend := adjust(t, db, u.ID, -1_001, ReasonUsage); !errors.Is(errSpend, ErrInsufficientBalance) {
		t.Fatalf("trừ quá số dư trả về %v, mong đợi ErrInsufficientBalance", errSpend)
	}
	if balance := balanceOf(t, db, u.ID); balance != 1_000 {
		t.Fatalf("lần trừ hỏng vẫn đổi số dư thành %d", balance)
	}
	requireInvariant(t, db, u.ID)

	// Trừ đúng bằng số dư thì được, số dư về 0.
	if _, errSpend := adjust(t, db, u.ID, -1_000, ReasonUsage); errSpend != nil {
		t.Fatalf("trừ đúng bằng số dư: %v", errSpend)
	}
	if balance := balanceOf(t, db, u.ID); balance != 0 {
		t.Fatalf("số dư còn %d, mong đợi 0", balance)
	}
	requireInvariant(t, db, u.ID)
}

func TestPostpaidStopsAtCreditLimit(t *testing.T) {
	db := openDB(t)
	u := mustCreate(t, db, CreateUserInput{
		Username:    "ví trả sau",
		WalletMode:  WalletPostpaid,
		CreditLimit: 2_000_000,
	})

	if _, errSpend := adjust(t, db, u.ID, -2_000_000, ReasonUsage); errSpend != nil {
		t.Fatalf("trừ tới đúng hạn mức nợ: %v", errSpend)
	}
	if balance := balanceOf(t, db, u.ID); balance != -2_000_000 {
		t.Fatalf("số dư %d, mong đợi -2.000.000", balance)
	}
	requireInvariant(t, db, u.ID)

	if _, errSpend := adjust(t, db, u.ID, -1, ReasonUsage); !errors.Is(errSpend, ErrInsufficientBalance) {
		t.Fatalf("vượt hạn mức nợ trả về %v, mong đợi ErrInsufficientBalance", errSpend)
	}
	if balance := balanceOf(t, db, u.ID); balance != -2_000_000 {
		t.Fatalf("lần trừ hỏng vẫn đổi số dư thành %d", balance)
	}
	requireInvariant(t, db, u.ID)

	// Ví đang âm vẫn phải nạp vào được, nếu không thì không có đường nào ra.
	if _, errRecharge := Recharge(db, u.ID, 3_000_000, ReasonRecharge, "tx-1", "admin",
		ReferralConfig{}); errRecharge != nil {
		t.Fatalf("nạp tiền cho ví đang âm: %v", errRecharge)
	}
	if balance := balanceOf(t, db, u.ID); balance != 1_000_000 {
		t.Fatalf("số dư sau khi nạp là %d, mong đợi 1.000.000", balance)
	}
	requireInvariant(t, db, u.ID)
}

func TestFixedReferralPaysOnce(t *testing.T) {
	db := openDB(t)
	parent := mustCreate(t, db, CreateUserInput{Username: "người giới thiệu"})
	child := mustCreate(t, db, CreateUserInput{Username: "tuyến dưới", ReferredBy: parent.ID})

	cfg := ReferralConfig{
		Mode:            ReferralFixed,
		FixedCredit:     5_000_000,
		QualifyRecharge: 10_000_000,
	}

	// Chưa đủ ngưỡng thì chưa trả gì.
	if _, errRecharge := Recharge(db, child.ID, 6_000_000, ReasonRecharge, "tx-1", "admin", cfg); errRecharge != nil {
		t.Fatalf("nạp lần một: %v", errRecharge)
	}
	if balance := balanceOf(t, db, parent.ID); balance != 0 {
		t.Fatalf("trả hoa hồng khi chưa đủ ngưỡng, số dư người giới thiệu %d", balance)
	}

	// Đủ ngưỡng: trả đúng một lần.
	if _, errRecharge := Recharge(db, child.ID, 6_000_000, ReasonRecharge, "tx-2", "admin", cfg); errRecharge != nil {
		t.Fatalf("nạp lần hai: %v", errRecharge)
	}
	if balance := balanceOf(t, db, parent.ID); balance != 5_000_000 {
		t.Fatalf("số dư người giới thiệu %d, mong đợi 5.000.000", balance)
	}

	// Nạp thêm nữa không được trả lần hai.
	if _, errRecharge := Recharge(db, child.ID, 6_000_000, ReasonRecharge, "tx-3", "admin", cfg); errRecharge != nil {
		t.Fatalf("nạp lần ba: %v", errRecharge)
	}
	if balance := balanceOf(t, db, parent.ID); balance != 5_000_000 {
		t.Fatalf("hoa hồng cố định trả hai lần, số dư %d", balance)
	}

	var rows int
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM referral_earnings WHERE user_id = ? AND from_user_id = ?`,
		parent.ID, child.ID).Scan(&rows); errRow != nil {
		t.Fatalf("đếm dòng hoa hồng: %v", errRow)
	}
	if rows != 1 {
		t.Fatalf("có %d dòng hoa hồng, mong đợi 1", rows)
	}

	requireInvariant(t, db, parent.ID)
	requireInvariant(t, db, child.ID)

	report, errReport := Report(db)
	if errReport != nil {
		t.Fatalf("tổng hợp hoa hồng: %v", errReport)
	}
	if len(report) != 1 || report[0].UserID != parent.ID || report[0].TotalReward != 5_000_000 {
		t.Fatalf("bản tổng hợp sai: %+v", report)
	}
}

func TestPercentReferralWalksUpline(t *testing.T) {
	db := openDB(t)
	top := mustCreate(t, db, CreateUserInput{Username: "tầng trên cùng"})
	middle := mustCreate(t, db, CreateUserInput{Username: "tầng giữa", ReferredBy: top.ID})
	bottom := mustCreate(t, db, CreateUserInput{Username: "tầng dưới", ReferredBy: middle.ID})

	cfg := ReferralConfig{Mode: ReferralPercent, Tiers: []int{10, 5}}
	if _, errRecharge := Recharge(db, bottom.ID, 1_000_000, ReasonRecharge, "tx-1", "admin", cfg); errRecharge != nil {
		t.Fatalf("nạp tiền: %v", errRecharge)
	}

	if balance := balanceOf(t, db, middle.ID); balance != 100_000 {
		t.Fatalf("tầng một nhận %d, mong đợi 100.000", balance)
	}
	if balance := balanceOf(t, db, top.ID); balance != 50_000 {
		t.Fatalf("tầng hai nhận %d, mong đợi 50.000", balance)
	}
	for _, id := range []string{top.ID, middle.ID, bottom.ID} {
		requireInvariant(t, db, id)
	}

	// Khác chế độ cố định: phần trăm trả cho MỖI lần nạp.
	if _, errRecharge := Recharge(db, bottom.ID, 1_000_000, ReasonRecharge, "tx-2", "admin", cfg); errRecharge != nil {
		t.Fatalf("nạp lần hai: %v", errRecharge)
	}
	if balance := balanceOf(t, db, middle.ID); balance != 200_000 {
		t.Fatalf("tầng một nhận %d sau hai lần nạp, mong đợi 200.000", balance)
	}
}

func TestValidateUsername(t *testing.T) {
	bad := []string{
		"",
		"   ",
		"ten'co-nhay-don",
		`ten"co-nhay-kep`,
		"ten<script>",
		"ten>day",
		`ten\co-cheo-nguoc`,
		"ten`co-backtick",
		"ten\x00co-ky-tu-dieu-khien",
		"ten\ncó-xuống-dòng",
		strings.Repeat("a", 65),
	}
	for _, name := range bad {
		if errName := ValidateUsername(name); errName == nil {
			t.Fatalf("tên %q phải bị từ chối", name)
		}
	}

	good := []string{
		"nguyenha",
		"Nguyễn Thành Hà",
		"tên có dấu và khoảng trắng",
		"user_01-02.03",
		"người dùng 🙂",
		strings.Repeat("ữ", 64),
	}
	for _, name := range good {
		if errName := ValidateUsername(name); errName != nil {
			t.Fatalf("tên %q phải được chấp nhận: %v", name, errName)
		}
	}
}

// Create phải đi qua ValidateUsername, vì đó là lý do phép kiểm nằm trong
// Create chứ không nằm ở tầng HTTP.
func TestCreateRejectsDangerousUsername(t *testing.T) {
	db := openDB(t)
	if _, errCreate := Create(db, CreateUserInput{Username: "tên'nguy hiểm"}); errCreate == nil {
		t.Fatal("Create chấp nhận tên chứa nháy đơn")
	}
}

func TestSessionStoresOnlyHash(t *testing.T) {
	db := openDB(t)
	u := mustCreate(t, db, CreateUserInput{Username: "người đăng nhập"})

	token, errCreate := CreateSession(db, u.ID, "1.2.3.4", "bộ duyệt thử", 7)
	if errCreate != nil {
		t.Fatalf("tạo phiên: %v", errCreate)
	}
	if len(token) < 40 {
		t.Fatalf("chuỗi phiên quá ngắn: %d ký tự", len(token))
	}

	var stored string
	if errRow := db.SQL().QueryRow(
		`SELECT token_hash FROM sessions WHERE user_id = ?`, u.ID).Scan(&stored); errRow != nil {
		t.Fatalf("đọc bảng phiên: %v", errRow)
	}
	if stored == token {
		t.Fatal("bảng phiên lưu chuỗi thô thay vì băm")
	}
	if stored != HashToken(token) {
		t.Fatal("băm lưu trong bảng không khớp băm của chuỗi thô")
	}
	if strings.Contains(stored, token) {
		t.Fatal("chuỗi thô lọt vào cột băm")
	}

	session, errByToken := SessionByToken(db, token)
	if errByToken != nil {
		t.Fatalf("tra phiên theo chuỗi thô: %v", errByToken)
	}
	if session.UserID != u.ID {
		t.Fatalf("phiên thuộc về %q, mong đợi %q", session.UserID, u.ID)
	}
	if _, errWrong := SessionByToken(db, "chuỗi không tồn tại"); !errors.Is(errWrong, ErrNotFound) {
		t.Fatalf("tra chuỗi sai trả về %v, mong đợi ErrNotFound", errWrong)
	}

	if errDelete := DeleteSession(db, HashToken(token)); errDelete != nil {
		t.Fatalf("xoá phiên: %v", errDelete)
	}
	if _, errGone := SessionByToken(db, token); !errors.Is(errGone, ErrNotFound) {
		t.Fatalf("phiên đã xoá vẫn tra được: %v", errGone)
	}
}

func TestPasswordHashing(t *testing.T) {
	const password = "mật khẩu rất dài và có dấu"
	encoded, errHash := HashPassword(password)
	if errHash != nil {
		t.Fatalf("băm mật khẩu: %v", errHash)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Fatalf("chuỗi băm sai định dạng: %s", encoded)
	}

	ok, errVerify := VerifyPassword(encoded, password)
	if errVerify != nil || !ok {
		t.Fatalf("xác minh mật khẩu đúng trả về (%v, %v)", ok, errVerify)
	}
	wrong, errWrong := VerifyPassword(encoded, "mật khẩu rất dài và có dấu ")
	if errWrong != nil || wrong {
		t.Fatalf("xác minh mật khẩu sai trả về (%v, %v)", wrong, errWrong)
	}

	// Hai lần băm cùng một mật khẩu phải cho hai chuỗi khác nhau, vì muối ngẫu
	// nhiên: giống nhau nghĩa là muối không được dùng.
	again, errAgain := HashPassword(password)
	if errAgain != nil {
		t.Fatalf("băm lần hai: %v", errAgain)
	}
	if again == encoded {
		t.Fatal("hai lần băm cho cùng một chuỗi, muối không có tác dụng")
	}

	for _, broken := range []string{"", "không phải chuỗi băm", "$argon2i$v=19$m=65536,t=3,p=4$AAAA$BBBB"} {
		if _, errFormat := VerifyPassword(broken, password); !errors.Is(errFormat, ErrPasswordHashFormat) {
			t.Fatalf("chuỗi băm hỏng %q trả về %v", broken, errFormat)
		}
	}
}

func TestLoginLockResetsCounter(t *testing.T) {
	db := openDB(t)
	u := mustCreate(t, db, CreateUserInput{Username: "người gõ sai"})

	for i := 0; i < 2; i++ {
		lockedUntil, errFail := RecordFailedLogin(db, u.ID, 3, 60_000)
		if errFail != nil {
			t.Fatalf("ghi lần sai thứ %d: %v", i+1, errFail)
		}
		if lockedUntil != 0 {
			t.Fatalf("khoá quá sớm ở lần sai thứ %d", i+1)
		}
	}
	lockedUntil, errFail := RecordFailedLogin(db, u.ID, 3, 60_000)
	if errFail != nil {
		t.Fatalf("ghi lần sai thứ ba: %v", errFail)
	}
	if lockedUntil <= store.Now() {
		t.Fatalf("mốc hết khoá %d không nằm ở tương lai", lockedUntil)
	}

	locked, errUser := ByID(db, u.ID)
	if errUser != nil {
		t.Fatalf("đọc người dùng: %v", errUser)
	}
	if !locked.IsLocked(store.Now()) {
		t.Fatal("tài khoản phải đang bị khoá")
	}
	// Bộ đếm về 0 để lần khoá sau bắt đầu một cửa sổ mới.
	if locked.FailedLogins != 0 {
		t.Fatalf("bộ đếm còn %d, mong đợi 0", locked.FailedLogins)
	}

	if errClear := ClearLock(db, u.ID); errClear != nil {
		t.Fatalf("mở khoá: %v", errClear)
	}
	cleared, errCleared := ByID(db, u.ID)
	if errCleared != nil {
		t.Fatalf("đọc người dùng: %v", errCleared)
	}
	if cleared.IsLocked(store.Now()) {
		t.Fatal("tài khoản vẫn bị khoá sau khi mở tay")
	}
}

func TestDeleteRefusesWhileHistoryExists(t *testing.T) {
	db := openDB(t)
	u := mustCreate(t, db, CreateUserInput{Username: "người sắp xoá"})

	counts, errPre := DeletePreflight(db, u.ID)
	if errPre != nil {
		t.Fatalf("đếm trước khi xoá: %v", errPre)
	}
	if !counts.Clean() {
		t.Fatalf("tài khoản mới đã có vật chặn: %v", counts.Blockers())
	}

	if _, errRecharge := Recharge(db, u.ID, 1_000, ReasonRecharge, "tx-1", "admin",
		ReferralConfig{}); errRecharge != nil {
		t.Fatalf("nạp tiền: %v", errRecharge)
	}
	blocked, errDelete := Delete(db, u.ID)
	if !errors.Is(errDelete, ErrHasHistory) {
		t.Fatalf("xoá khi còn sổ cái trả về %v, mong đợi ErrHasHistory", errDelete)
	}
	if blocked.Ledger != 1 {
		t.Fatalf("đếm được %d dòng sổ cái, mong đợi 1", blocked.Ledger)
	}
	if _, errStill := ByID(db, u.ID); errStill != nil {
		t.Fatalf("tài khoản bị xoá dù có vật chặn: %v", errStill)
	}

	// Dọn sạch vật chặn rồi xoá được.
	if _, errWipe := db.SQL().Exec(`DELETE FROM credit_ledger WHERE user_id = ?`, u.ID); errWipe != nil {
		t.Fatalf("dọn sổ cái: %v", errWipe)
	}
	if _, errDelete := Delete(db, u.ID); errDelete != nil {
		t.Fatalf("xoá tài khoản sạch: %v", errDelete)
	}
	if _, errGone := ByID(db, u.ID); !errors.Is(errGone, ErrNotFound) {
		t.Fatalf("tài khoản vẫn còn sau khi xoá: %v", errGone)
	}
}

func TestUpdateFieldsRefusesBalance(t *testing.T) {
	db := openDB(t)
	u := mustCreate(t, db, CreateUserInput{Username: "không sửa ví tay"})
	if errUpdate := UpdateFields(db, u.ID, map[string]any{"balance": int64(1_000_000)}); !errors.Is(errUpdate, ErrInvalidValue) {
		t.Fatalf("sửa thẳng số dư trả về %v, mong đợi ErrInvalidValue", errUpdate)
	}
	if balance := balanceOf(t, db, u.ID); balance != 0 {
		t.Fatalf("số dư đổi thành %d dù lời gọi bị từ chối", balance)
	}
	if errUpdate := UpdateFields(db, u.ID, map[string]any{
		"status": StatusDisabled,
		"role":   RoleAdmin,
	}); errUpdate != nil {
		t.Fatalf("cập nhật hợp lệ: %v", errUpdate)
	}
	updated, errUser := ByID(db, u.ID)
	if errUser != nil {
		t.Fatalf("đọc người dùng: %v", errUser)
	}
	if updated.Status != StatusDisabled || !updated.IsAdmin() {
		t.Fatalf("cập nhật không ăn: %+v", updated)
	}
	if errStatus := SetStatus(db, u.ID, "không-có-thật"); !errors.Is(errStatus, ErrInvalidValue) {
		t.Fatalf("đặt trạng thái lạ trả về %v, mong đợi ErrInvalidValue", errStatus)
	}
}

func TestVerifyLoginWidget(t *testing.T) {
	const botToken = "123456:token-thử"
	fields := map[string]string{
		"id":         "42",
		"first_name": "Hà",
		"username":   "nguyenha",
		"auth_date":  "",
	}
	fields["auth_date"] = nowSeconds()

	fields["hash"] = signTelegram(botToken, fields)
	if errVerify := VerifyLoginWidget(botToken, fields); errVerify != nil {
		t.Fatalf("chữ ký đúng bị từ chối: %v", errVerify)
	}

	// Sửa một trường bất kỳ là chữ ký phải trượt.
	tampered := map[string]string{}
	for k, v := range fields {
		tampered[k] = v
	}
	tampered["id"] = "43"
	if errVerify := VerifyLoginWidget(botToken, tampered); errVerify == nil {
		t.Fatal("chữ ký của dữ liệu đã sửa vẫn được chấp nhận")
	}

	// Chữ ký cũ hơn 24 giờ bị từ chối dù đúng.
	old := map[string]string{"id": "42", "auth_date": secondsAgo(25 * 3600)}
	old["hash"] = signTelegram(botToken, old)
	if errVerify := VerifyLoginWidget(botToken, old); errVerify == nil {
		t.Fatal("chữ ký quá hạn vẫn được chấp nhận")
	}

	// Thiếu hash thì không có gì để kiểm.
	if errVerify := VerifyLoginWidget(botToken, map[string]string{"id": "42"}); errVerify == nil {
		t.Fatal("thiếu hash vẫn được chấp nhận")
	}
}

func nowSeconds() string { return secondsAgo(0) }

func secondsAgo(seconds int64) string {
	return strconv.FormatInt(time.Now().Unix()-seconds, 10)
}

// signTelegram dựng lại chữ ký theo đúng cách Telegram ký, để phép kiểm so với
// một chữ ký thật chứ không so với chính mã đang được kiểm.
func signTelegram(botToken string, fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		if key == "hash" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, key+"="+fields[key])
	}
	secret := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(strings.Join(pairs, "\n")))
	return hex.EncodeToString(mac.Sum(nil))
}
