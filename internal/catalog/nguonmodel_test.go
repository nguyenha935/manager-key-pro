package catalog

import (
	"sort"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// đặtLạiNguồn xoá trạng thái bộ nhớ của bản đồ nguồn: nó là biến của gói, nên
// phép kiểm trước để lại thì phép sau đọc nhầm.
func đặtLạiNguồn(t *testing.T) {
	t.Helper()
	reset := func() {
		nguồnMu.Lock()
		nguồnChờXả = map[[2]string]nguồnChờ{}
		mốcSổRequest = 0
		đãĐọcSổLầnĐầu = false
		nguồnMu.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

func gieoCred(t *testing.T, db *store.DB, id, provider string, disabled int) {
	t.Helper()
	now := store.Now()
	if _, err := db.SQL().Exec(`INSERT INTO upstream_accounts (id, provider, status, disabled, first_seen, last_seen)
		VALUES (?,?,'active',?,?,?)`, id, provider, disabled, now, now); err != nil {
		t.Fatalf("gieo credential: %v", err)
	}
}

func nguồnCủa(t *testing.T, db *store.DB, model string) (string, bool) {
	t.Helper()
	dùng, biết, err := ModelSources(db, store.Now())
	if err != nil {
		t.Fatalf("đọc nguồn model: %v", err)
	}
	ids := []string{}
	for _, c := range dùng[model] {
		ids = append(ids, c.Provider+":"+c.ID)
	}
	sort.Strings(ids)
	return strings.Join(ids, ","), biết[model]
}

// Ứng viên của lượt chọn credential đi vào bộ nhớ, chỉ xuống bảng khi xả.
func TestUngVienChonCredentialThanhNguonModel(t *testing.T) {
	đặtLạiNguồn(t)
	db := openTestDB(t)
	gieoCred(t, db, "kiro-a.json", "kiro", 0)
	gieoCred(t, db, "devin-a.json", "devin", 0)
	NoteModelCandidates("claude-opus-5-5", []scheduler.Candidate{
		{ID: "kiro-a.json", Provider: "kiro"}, {ID: "devin-a.json", Provider: "devin"}})
	if got, biết := nguồnCủa(t, db, "claude-opus-5-5"); got != "" || biết {
		t.Fatalf("chưa xả mà bảng đã có nguồn: %q", got)
	}
	if err := FlushModelSources(db, store.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ := nguồnCủa(t, db, "claude-opus-5-5"); got != "devin:devin-a.json,kiro:kiro-a.json" {
		t.Fatalf("nguồn model sau khi xả: %q", got)
	}
}

// Sổ request cho nguồn theo cả tên khách hỏi (bí danh) lẫn tên đã giải; lượt
// đầu đọc lại cả cửa sổ, các lượt sau chỉ đọc phần mới.
func TestSoRequestChoNguonTheoBiDanhVaTenDaGiai(t *testing.T) {
	đặtLạiNguồn(t)
	db := openTestDB(t)
	gieoCred(t, db, "codex-a.json", "codex", 0)
	now := store.Now()
	if _, err := db.SQL().Exec(`INSERT INTO requests (request_id, key_id, user_id, started_at,
		model_requested, model_resolved, selected_auth_id, auth_provider)
		VALUES ('r1','k','u',?,'bao-an','gpt-6.2-sol','codex-a.json','codex')`, now-3600_000); err != nil {
		t.Fatal(err)
	}
	if err := FlushModelSources(db, now); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"bao-an", "gpt-6.2-sol"} {
		if got, _ := nguồnCủa(t, db, m); got != "codex:codex-a.json" {
			t.Fatalf("nguồn của %s: %q", m, got)
		}
	}
	// Request cũ hơn mốc đã đọc không được đọc lại.
	gieoCred(t, db, "codex-b.json", "codex", 0)
	if _, err := db.SQL().Exec(`INSERT INTO requests (request_id, key_id, user_id, started_at,
		model_requested, model_resolved, selected_auth_id, auth_provider)
		VALUES ('r2','k','u',?,'gpt-moi','gpt-moi','codex-b.json','codex')`, now+1000); err != nil {
		t.Fatal(err)
	}
	if err := FlushModelSources(db, now+2000); err != nil {
		t.Fatal(err)
	}
	if got, _ := nguồnCủa(t, db, "gpt-moi"); got != "codex:codex-b.json" {
		t.Fatalf("lượt xả sau không đọc phần mới của sổ: %q", got)
	}
}

// Credential bị tắt hay đã mất khỏi danh mục không còn là nguồn dùng được, nhưng
// model vẫn được tính là ĐÃ BIẾT nguồn. Credential tạm không dùng được (cooldown)
// vẫn là nguồn.
func TestNguonModelBoCredentialTatVaMatGiuCooldown(t *testing.T) {
	đặtLạiNguồn(t)
	db := openTestDB(t)
	gieoCred(t, db, "tat.json", "kiro", 1)
	gieoCred(t, db, "cool.json", "kiro", 0)
	if _, err := db.SQL().Exec(`UPDATE upstream_accounts SET unavailable = 1 WHERE id = 'cool.json'`); err != nil {
		t.Fatal(err)
	}
	NoteModelCandidates("m-tat", []scheduler.Candidate{{ID: "tat.json", Provider: "kiro"}, {ID: "mat.json", Provider: "kiro"}})
	NoteModelCandidates("m-cool", []scheduler.Candidate{{ID: "cool.json", Provider: "kiro"}})
	if err := FlushModelSources(db, store.Now()); err != nil {
		t.Fatal(err)
	}
	if got, biết := nguồnCủa(t, db, "m-tat"); got != "" || !biết {
		t.Fatalf("m-tat: nguồn %q, đã biết %v; muốn không nguồn nào nhưng đã biết", got, biết)
	}
	if got, _ := nguồnCủa(t, db, "m-cool"); got != "kiro:cool.json" {
		t.Fatalf("credential cooldown bị bỏ khỏi nguồn: %q", got)
	}
}

// TestModelSourcesKhongChetViMaMuonAoBM canh lỗi mã khoá mượn ảo ":bm-"
// không nằm trong upstream_accounts khiến ModelSources trả về rỗng dù nguồn
// gốc vẫn đang sống.
func TestModelSourcesKhongChetViMaMuonAoBM(t *testing.T) {
	đặtLạiNguồn(t)
	db := openTestDB(t)
	gieoCred(t, db, "mkp-rerank:ecb1af36a727", "mkp-rerank-ecb1af36a727", 0)
	now := store.Now()
	if _, err := db.SQL().Exec(`INSERT INTO requests (request_id, key_id, user_id, started_at,
		model_requested, model_resolved, selected_auth_id, auth_provider)
		VALUES ('r-bm','k','u',?,'bge-reranker-base','@cf/baai/bge-reranker-base','mkp-rerank:ecb1af36a727:bm-0d1f22','mkp-rerank-ecb1af36a727')`,
		now-1000); err != nil {
		t.Fatal(err)
	}
	if err := FlushModelSources(db, now); err != nil {
		t.Fatal(err)
	}
	dùng, biết, err := ModelSources(db, store.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !biết["bge-reranker-base"] || len(dùng["bge-reranker-base"]) != 1 {
		t.Fatalf("nguồn sống cho bge-reranker-base = %+v (biết=%v), muốn 1 ứng viên sống",
			dùng["bge-reranker-base"], biết["bge-reranker-base"])
	}
	if dùng["bge-reranker-base"][0].ID != "mkp-rerank:ecb1af36a727:bm-0d1f22" {
		t.Fatalf("ID = %q, muốn giữ nguyên mã :bm-", dùng["bge-reranker-base"][0].ID)
	}
	// Khi nguồn gốc bị tắt, ModelSources không còn trả ứng viên sống nữa.
	if _, err := db.SQL().Exec(`UPDATE upstream_accounts SET disabled = 1 WHERE id = 'mkp-rerank:ecb1af36a727'`); err != nil {
		t.Fatal(err)
	}
	dùng2, biết2, err := ModelSources(db, store.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !biết2["bge-reranker-base"] || len(dùng2["bge-reranker-base"]) != 0 {
		t.Fatalf("khi nguồn gốc tắt, nhận %+v (biết=%v), muốn 0", dùng2["bge-reranker-base"], biết2["bge-reranker-base"])
	}
}
