package plugin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// hashForTest băm key y hệt đường thật, vì hook tra key bằng chính hàm này.
func hashForTest(plaintext string) string { return crypto.HashKey(plaintext) }

func seedTestKey(t *testing.T, booted *App, username string) store.Key {
	t.Helper()
	user, errUser := booted.db.Users().Create(username, "", "", "user")
	if errUser != nil {
		t.Fatalf("seed user: %v", errUser)
	}
	key, errKey := booted.db.Keys().Create(store.CreateKeyInput{
		UserID: user.ID, KeyHash: "hash-" + username,
		KeyCipher: []byte("cipher"), KeyNonce: []byte("nonce12bytes"),
		Prefix: "sk-test", Name: "key cũ", QuotaKind: "credit", ExpiresAt: -1, RPM: 60,
	})
	if errKey != nil {
		t.Fatalf("seed key: %v", errKey)
	}
	return key
}

// Tắt một key phải làm được mà không xoá nó. Trước endpoint này trang admin chỉ có
// "Xoá key này", nên dừng một key đang bị lạm dụng là mất luôn gói và liên kết đơn.
func TestKeyStatusDisableThenReenable(t *testing.T) {
	booted := bootTestApp(t)
	key := seedTestKey(t, booted, "u-toggle")

	status, out := mgmtCall(t, "POST", "/keys/status", map[string]any{"id": key.ID, "status": "disabled"})
	if status != 200 {
		t.Fatalf("http %d khi tạm tắt: %v", status, out)
	}
	got, _ := booted.db.Keys().ByID(key.ID)
	if got.IsActive() {
		t.Fatal("tạm tắt rồi mà cổng admission vẫn cho key đi")
	}
	status, out = mgmtCall(t, "POST", "/keys/status", map[string]any{"id": key.ID, "status": "active"})
	if status != 200 {
		t.Fatalf("http %d khi bật lại: %v", status, out)
	}
	got, _ = booted.db.Keys().ByID(key.ID)
	if !got.IsActive() {
		t.Fatal("bật lại không có tác dụng")
	}
}

func TestKeyStatusRejectsUnknownValue(t *testing.T) {
	booted := bootTestApp(t)
	key := seedTestKey(t, booted, "u-badstatus")
	status, out := mgmtCall(t, "POST", "/keys/status", map[string]any{"id": key.ID, "status": "revoked"})
	if status != 400 {
		t.Fatalf("http %d, muốn 400: 'revoked' không nằm trong CHECK của bảng keys (%v)", status, out)
	}
	got, _ := booted.db.Keys().ByID(key.ID)
	if got.Status != "active" {
		t.Fatalf("giá trị lạ vẫn ghi được: %q", got.Status)
	}
}

func TestBannedKeyCannotBeReenabled(t *testing.T) {
	booted := bootTestApp(t)
	key := seedTestKey(t, booted, "u-banned")
	if status, out := mgmtCall(t, "POST", "/keys/status",
		map[string]any{"id": key.ID, "status": "banned"}); status != 200 {
		t.Fatalf("http %d khi thu hồi: %v", status, out)
	}
	status, out := mgmtCall(t, "POST", "/keys/status", map[string]any{"id": key.ID, "status": "active"})
	if status != 409 {
		t.Fatalf("http %d, muốn 409: thu hồi là một chiều (%v)", status, out)
	}
	got, _ := booted.db.Keys().ByID(key.ID)
	if got.Status != "banned" {
		t.Fatalf("key đã thu hồi bị bật lại thành %q", got.Status)
	}
}

// Rào phải đứng TRƯỚC lần ghi đầu tiên. Bản trước gọi tám phương thức Set* nối
// nhau và LogMode — cái duy nhất tự kiểm giá trị — nằm gần cuối, nên một log_mode
// sai chính tả trả về 400 sau khi tên, hạn dùng, model, IP, RPM đều đã đổi xong.
func TestUpdateKeyRejectsBadLogModeBeforeWritingAnything(t *testing.T) {
	booted := bootTestApp(t)
	key := seedTestKey(t, booted, "u-atomic")
	status, out := mgmtCall(t, "POST", "/keys/update", map[string]any{
		"id": key.ID, "name": "tên mới", "rpm": 7, "log_mode": "verbose",
	})
	if status != 400 {
		t.Fatalf("http %d, muốn 400: log_mode lạ phải bị chặn (%v)", status, out)
	}
	got, _ := booted.db.Keys().ByID(key.ID)
	if got.Name != "key cũ" || got.RPM != 60 {
		t.Fatalf("lần lưu bị từ chối vẫn đổi được cột khác: name=%q rpm=%d", got.Name, got.RPM)
	}
}

func TestUpdateKeyRejectsBlankName(t *testing.T) {
	booted := bootTestApp(t)
	key := seedTestKey(t, booted, "u-blankname")
	status, out := mgmtCall(t, "POST", "/keys/update", map[string]any{"id": key.ID, "name": "   "})
	if status != 400 {
		t.Fatalf("http %d, muốn 400: tên rỗng bị bỏ qua êm rồi báo 200 là dối (%v)", status, out)
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "tên key") {
		t.Fatalf("thông báo lỗi %q không nói admin phải sửa gì", msg)
	}
}

func TestUpdateKeyRejectsNegativeRPM(t *testing.T) {
	booted := bootTestApp(t)
	key := seedTestKey(t, booted, "u-negrpm")
	if status, _ := mgmtCall(t, "POST", "/keys/update",
		map[string]any{"id": key.ID, "rpm": -5}); status != 400 {
		t.Fatalf("http %d, muốn 400 với RPM âm", status)
	}
	// 0 là giá trị THẬT: không giới hạn. Nó không được bị lẫn với "chưa gõ gì".
	if status, out := mgmtCall(t, "POST", "/keys/update",
		map[string]any{"id": key.ID, "rpm": 0}); status != 200 {
		t.Fatalf("http %d, muốn 200 với RPM 0 (%v)", status, out)
	}
	got, _ := booted.db.Keys().ByID(key.ID)
	if got.RPM != 0 {
		t.Fatalf("RPM 0 bị đổi thành %d", got.RPM)
	}
}

// -1 là cách DUY NHẤT bỏ hạn dùng: 0 nghĩa là "để nguyên". Trang admin từng gửi 0
// cho ô ngày trống nên hint "Bỏ trống = không giới hạn" chưa bao giờ đúng.
func TestUpdateKeyClearsExpiryWithMinusOne(t *testing.T) {
	booted := bootTestApp(t)
	key := seedTestKey(t, booted, "u-expiry")
	if errSet := booted.db.Keys().SetExpiry(key.ID, 1893456000000); errSet != nil {
		t.Fatalf("set expiry: %v", errSet)
	}
	if status, out := mgmtCall(t, "POST", "/keys/update",
		map[string]any{"id": key.ID, "expires_at": 0}); status != 200 {
		t.Fatalf("http %d: %v", status, out)
	}
	got, _ := booted.db.Keys().ByID(key.ID)
	if got.ExpiresAt != 1893456000000 {
		t.Fatalf("0 phải là 'để nguyên', hạn đã thành %d", got.ExpiresAt)
	}
	if status, out := mgmtCall(t, "POST", "/keys/update",
		map[string]any{"id": key.ID, "expires_at": -1}); status != 200 {
		t.Fatalf("http %d: %v", status, out)
	}
	got, _ = booted.db.Keys().ByID(key.ID)
	if got.ExpiresAt != -1 {
		t.Fatalf("-1 không bỏ được hạn dùng: %d", got.ExpiresAt)
	}
}

// Chuyển chủ phải kéo gói theo, và mọi cột khác trong cùng lần lưu vẫn phải vào.
func TestUpdateKeyTransferMovesPackagesAndKeepsOtherFields(t *testing.T) {
	booted := bootTestApp(t)
	key := seedTestKey(t, booted, "u-src")
	to, errTo := booted.db.Users().Create("u-dst", "", "", "user")
	if errTo != nil {
		t.Fatalf("seed target: %v", errTo)
	}
	total := int64(1000)
	pkg, errPkg := booted.db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("seed package: %v", errPkg)
	}
	status, out := mgmtCall(t, "POST", "/keys/update", map[string]any{
		"id": key.ID, "user_id": to.ID, "name": "tên mới", "rpm": 9,
	})
	if status != 200 {
		t.Fatalf("http %d: %v", status, out)
	}
	got, _ := booted.db.Keys().ByID(key.ID)
	if got.UserID != to.ID || got.Name != "tên mới" || got.RPM != 9 {
		t.Fatalf("lưu thiếu: %+v", got)
	}
	var owner string
	if errRow := booted.db.SQL().QueryRow(
		`SELECT user_id FROM key_packages WHERE id = ?`, pkg.ID).Scan(&owner); errRow != nil {
		t.Fatalf("read package owner: %v", errRow)
	}
	if owner != to.ID {
		t.Fatalf("gói vẫn ghi chủ cũ %s", owner)
	}
}

// Cổng provider chỉ có tác dụng nếu nó đi qua ĐÚNG hình dạng dây mà host đọc.
//
// handleSchedulerPick phải trả ENVELOPE LỖI kèm http_status. Trả một
// PickResponse{Handled:true} rỗng thì normalizeSchedulerResponse của host chấm
// "missing auth id or delegate", đổi thành not-handled, rồi host tự chọn
// credential — tức chặn xong mà request vẫn đi qua đúng provider vừa bị cấm.
func TestSchedulerPickRefusalIsAnErrorEnvelopeWithStatus(t *testing.T) {
	booted := bootTestApp(t)
	user, errUser := booted.db.Users().Create("u-pick", "", "", "user")
	if errUser != nil {
		t.Fatalf("seed user: %v", errUser)
	}
	plaintext := "mkp_test_pick_key_0123456789"
	if _, errKey := booted.db.Keys().Create(store.CreateKeyInput{
		UserID: user.ID, KeyHash: hashForTest(plaintext),
		KeyCipher: []byte("cipher"), KeyNonce: []byte("nonce12bytes"),
		Prefix: "mkp_test", Name: "key chặn provider", QuotaKind: "credit", ExpiresAt: -1,
		AllowedProviders: []string{"kiro"},
	}); errKey != nil {
		t.Fatalf("seed key: %v", errKey)
	}
	payload := mustJSON(t, map[string]any{
		"Provider": "openai-compatibility",
		"Options":  map[string]any{"Headers": map[string][]string{"Authorization": {"Bearer " + plaintext}}},
		"Candidates": []map[string]any{
			{"ID": "auth-1", "Provider": "openai-compatibility", "Status": "active"},
		},
	})
	raw, errPick := handleSchedulerPick(payload)
	if errPick != nil {
		t.Fatalf("handleSchedulerPick: %v", errPick)
	}
	var env struct {
		OK    bool `json:"ok"`
		Error *struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			HTTPStatus int    `json:"http_status"`
		} `json:"error"`
	}
	if errEnv := json.Unmarshal(raw, &env); errEnv != nil {
		t.Fatalf("decode envelope %s: %v", string(raw), errEnv)
	}
	if env.OK {
		t.Fatalf("từ chối phải là envelope LỖI, nhận ok=true: %s", string(raw))
	}
	if env.Error == nil || env.Error.Code != "provider_not_allowed" {
		t.Fatalf("mã lỗi sai: %s", string(raw))
	}
	if env.Error.HTTPStatus != 403 {
		t.Fatalf("thiếu http_status 403 nên client sẽ thấy 500: %s", string(raw))
	}
	if !strings.Contains(env.Error.Message, "openai-compatibility") {
		t.Fatalf("câu lỗi không nói provider nào bị chặn: %q", env.Error.Message)
	}
}

// Key được phép thì hook phải trả về kết quả BÌNH THƯỜNG, không phải lỗi.
func TestSchedulerPickAllowedProviderPassesThrough(t *testing.T) {
	booted := bootTestApp(t)
	user, errUser := booted.db.Users().Create("u-pick-ok", "", "", "user")
	if errUser != nil {
		t.Fatalf("seed user: %v", errUser)
	}
	plaintext := "mkp_test_pick_ok_0123456789"
	if _, errKey := booted.db.Keys().Create(store.CreateKeyInput{
		UserID: user.ID, KeyHash: hashForTest(plaintext),
		KeyCipher: []byte("cipher"), KeyNonce: []byte("nonce12bytes"),
		Prefix: "mkp_test", Name: "key mở", QuotaKind: "credit", ExpiresAt: -1,
		AllowedProviders: []string{"kiro"},
	}); errKey != nil {
		t.Fatalf("seed key: %v", errKey)
	}
	payload := mustJSON(t, map[string]any{
		"Provider":   "kiro",
		"Options":    map[string]any{"Headers": map[string][]string{"Authorization": {"Bearer " + plaintext}}},
		"Candidates": []map[string]any{{"ID": "auth-1", "Provider": "kiro", "Status": "active"}},
	})
	raw, errPick := handleSchedulerPick(payload)
	if errPick != nil {
		t.Fatalf("handleSchedulerPick: %v", errPick)
	}
	var env struct {
		OK bool `json:"ok"`
	}
	if errEnv := json.Unmarshal(raw, &env); errEnv != nil || !env.OK {
		t.Fatalf("provider được phép mà bị từ chối: %s", string(raw))
	}
}
