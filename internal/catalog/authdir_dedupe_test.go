package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// writeAuthFile ghi một file credential giả vào dir.
func writeAuthFile(t *testing.T, dir, name string, v any) {
	t.Helper()
	raw, _ := json.Marshal(v)
	if errWrite := os.WriteFile(filepath.Join(dir, name), raw, 0o600); errWrite != nil {
		t.Fatal(errWrite)
	}
}

func catalogIDs(t *testing.T, db *store.DB) map[string]bool {
	t.Helper()
	rows, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	out := map[string]bool{}
	for _, acc := range rows {
		out[acc.ID] = true
	}
	return out
}

// CPA ĐỔI TÊN file credential khi nạp lại: chèn 8 ký tự hex và hậu tố "-free",
// "codex-a@b.com.json" thành "codex-ab9410db-a@b.com-free.json". Bản trước
// ImportFromAuthDir chỉ có vế ghi thêm, nên mỗi lần đổi tên là catalog phình một
// hàng cho CÙNG một tài khoản.
//
// Đo trên DB thật 2026-09-03: 41 hàng catalog cho 26 credential thật; 6 tài khoản
// codex bị đếm gấp đôi (tên cũ config/active + tên mới scheduler/active), nên
// panel đếm sai số credential và picker hiện hai dòng cho một tài khoản.
func TestAuthDirDropsRenamedDuplicate(t *testing.T) {
	db := catalogTestDB(t)
	dir := t.TempDir()

	const oldName = "codex-a@b.com.json"
	const newName = "codex-ab9410db-a@b.com-free.json"

	writeAuthFile(t, dir, oldName, map[string]any{"type": "codex", "email": "a@b.com"})
	if found := SyncAuthDirs(db, []string{dir}); found == 0 {
		t.Fatal("luot dau phai ghi duoc credential")
	}
	if !catalogIDs(t, db)[oldName] {
		t.Fatalf("luot dau phai co hang cho %s", oldName)
	}

	// CPA đổi tên: file cũ biến mất, file mới xuất hiện.
	if errRemove := os.Remove(filepath.Join(dir, oldName)); errRemove != nil {
		t.Fatal(errRemove)
	}
	writeAuthFile(t, dir, newName, map[string]any{"type": "codex", "email": "a@b.com"})

	SyncAuthDirs(db, []string{dir})
	ids := catalogIDs(t, db)
	if ids[oldName] {
		t.Errorf("hang cua ten CU van con: %s (catalog phinh them ban trung)", oldName)
	}
	if !ids[newName] {
		t.Errorf("hang cua ten MOI phai co: %s", newName)
	}
	if len(ids) != 1 {
		t.Errorf("1 tai khoan phai la 1 hang, dang co %d: %v", len(ids), ids)
	}
}

// Hàng còn BINDING trỏ tới thì không được xoá: xoá là làm key route vào chỗ
// trống, còn giữ lại thì admin thấy mà gán lại. Đây là lý do vế dọn có điều kiện
// `id NOT IN (SELECT account_ref FROM key_account_bindings)`.
func TestAuthDirKeepsRowStillBound(t *testing.T) {
	db := catalogTestDB(t)
	dir := t.TempDir()

	const boundName = "codex-bound@b.com.json"
	const otherName = "codex-other@b.com.json"

	writeAuthFile(t, dir, boundName, map[string]any{"type": "codex", "email": "bound@b.com"})
	writeAuthFile(t, dir, otherName, map[string]any{"type": "codex", "email": "other@b.com"})
	if found := SyncAuthDirs(db, []string{dir}); found == 0 {
		t.Fatal("luot dau phai ghi duoc credential")
	}

	insertBinding(t, db, seedBindingKey(t, db, "bound"), boundName)

	// Cả hai file biến mất, chỉ còn một file thứ ba (để count > 0, vế dọn mới chạy).
	for _, name := range []string{boundName, otherName} {
		if errRemove := os.Remove(filepath.Join(dir, name)); errRemove != nil {
			t.Fatal(errRemove)
		}
	}
	writeAuthFile(t, dir, "codex-third@b.com.json", map[string]any{"type": "codex", "email": "third@b.com"})
	SyncAuthDirs(db, []string{dir})

	ids := catalogIDs(t, db)
	if !ids[boundName] {
		t.Errorf("hang con binding bi xoa: %s", boundName)
	}
	if ids[otherName] {
		t.Errorf("hang khong con file va khong binding phai bi xoa: %s", otherName)
	}
}

// Thư mục TRỐNG không phải bằng chứng để dọn. app.go thử nhiều thư mục ứng viên
// nên một thư mục sai (không chứa credential nào) tuyệt đối không được xoá hàng
// của thư mục đúng — đó là cách toàn bộ catalog có thể bị xoá sạch trong một lượt
// boot.
func TestAuthDirEmptyDirDeletesNothing(t *testing.T) {
	db := catalogTestDB(t)
	real, empty := t.TempDir(), t.TempDir()

	writeAuthFile(t, real, "codex-keep@b.com.json", map[string]any{"type": "codex", "email": "keep@b.com"})
	SyncAuthDirs(db, []string{real})
	SyncAuthDirs(db, []string{empty})
	if !catalogIDs(t, db)["codex-keep@b.com.json"] {
		t.Error("thu muc trong da xoa hang cua thu muc that")
	}
}

// Id dạng BĂM (api-key khai trong config.yaml) không bao giờ bị vế này đụng tới:
// host.auth.list chỉ trả credential CÓ FILE nên chúng luôn "vắng mặt" ở đây, và
// luật "vắng mặt là chết" hoàn toàn sai với chúng. DeleteSynthesizedNotIn mới là
// chỗ lo cho chúng, dựa trên chính config.yaml.
func TestAuthDirNeverTouchesHashIDs(t *testing.T) {
	db := catalogTestDB(t)
	dir := t.TempDir()

	const hashID = "claude:apikey:fd74e9378020"
	if errUpsert := db.UpstreamAccounts().Upsert(store.UpstreamAccount{
		ID: hashID, Provider: "claude", Source: store.AccountSourceConfig, Status: "active",
	}); errUpsert != nil {
		t.Fatal(errUpsert)
	}
	writeAuthFile(t, dir, "codex-x@b.com.json", map[string]any{"type": "codex", "email": "x@b.com"})
	SyncAuthDirs(db, []string{dir})
	if !catalogIDs(t, db)[hashID] {
		t.Errorf("da xoa id dang bam: %s", hashID)
	}
}

// Credential nằm rải ở HAI thư mục ứng viên: quét cả hai rồi mới dọn, nên không
// thư mục nào xoá hàng của thư mục kia.
//
// Bản trước app.go `break` ngay ở thư mục đầu tiên có credential. Với vế dọn thì
// dừng sớm là tai hoạ: tập "credential đang có" thiếu hẳn thư mục còn lại, và mọi
// hàng của nó bị xoá oan.
func TestSyncAuthDirsAcrossTwoDirsKeepsBoth(t *testing.T) {
	db := catalogTestDB(t)
	first, second := t.TempDir(), t.TempDir()

	writeAuthFile(t, first, "codex-first@b.com.json", map[string]any{"type": "codex", "email": "first@b.com"})
	writeAuthFile(t, second, "codex-second@b.com.json", map[string]any{"type": "codex", "email": "second@b.com"})

	if found := SyncAuthDirs(db, []string{first, second}); found != 2 {
		t.Fatalf("phai ghi 2 credential, thuc te %d", found)
	}
	ids := catalogIDs(t, db)
	for _, want := range []string{"codex-first@b.com.json", "codex-second@b.com.json"} {
		if !ids[want] {
			t.Errorf("hang bi xoa oan: %s", want)
		}
	}
	if len(ids) != 2 {
		t.Errorf("phai con dung 2 hang, dang co %d: %v", len(ids), ids)
	}
}

// Một thư mục ứng viên đọc KHÔNG ĐƯỢC (quyền, mount lỗi) thì cả lượt mất quyền
// dọn: thư mục đó có thể đang giữ credential mà ta không thấy, xoá là xoá oan.
// Điều kiện last_seen < since không đỡ được ca này, vì hàng của nó do lượt boot
// TRƯỚC ghi nên đã cũ hơn mốc.
func TestSyncAuthDirsSkipsPruneWhenADirCannotBeRead(t *testing.T) {
	db := catalogTestDB(t)
	good := t.TempDir()

	// Ứng viên trỏ vào một FILE, không phải thư mục: os.ReadDir trả ENOTDIR —
	// lỗi đọc THẬT, khác hẳn "thư mục không tồn tại" (cái đó importAuthDir trả
	// nil vì máy chỉ dùng api-key thì không có auth-dir). Dùng file thay vì
	// chmod 000 vì test chạy bằng root, quyền 000 không chặn được root.
	notADir := filepath.Join(t.TempDir(), "khong-phai-thu-muc")
	if errWrite := os.WriteFile(notADir, []byte("x"), 0o600); errWrite != nil {
		t.Fatal(errWrite)
	}

	// Hàng của thư mục đọc lỗi, ghi từ "lượt boot trước" (last_seen cũ).
	if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, source, status, first_seen, last_seen)
		VALUES ('codex-blocked@b.com.json', 'codex', 'config', 'active', 1, 1)`); errExec != nil {
		t.Fatal(errExec)
	}
	writeAuthFile(t, good, "codex-good@b.com.json", map[string]any{"type": "codex", "email": "good@b.com"})

	SyncAuthDirs(db, []string{good, notADir})

	if !catalogIDs(t, db)["codex-blocked@b.com.json"] {
		t.Error("da xoa hang trong khi mot thu muc auth-dir doc khong duoc")
	}
}
