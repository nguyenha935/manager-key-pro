package scheduler

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Cổng provider và cổng binding chỉ có giá trị nếu chúng THẬT SỰ chặn được. Trước
// bộ test này, cả hai "chặn" bằng PickResponse{Handled:true} rỗng — thứ mà host
// đọc thành "plugin không xử lý" rồi tự chọn credential. Mỗi test dưới đây vì thế
// khẳng định trên Decision.Refuse, không phải trên Handled.

func newDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "sched.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func seedKey(t *testing.T, db *store.DB, providers []string) store.Key {
	t.Helper()
	user, errUser := db.Users().Create("u-"+t.Name(), "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	key, errKey := db.Keys().Create(store.CreateKeyInput{
		UserID: user.ID, KeyHash: "hash-" + t.Name(),
		KeyCipher: []byte("cipher"), KeyNonce: []byte("nonce12bytes"),
		Prefix: "sk-test", Name: "test key", QuotaKind: "credit", ExpiresAt: -1,
		AllowedProviders: providers,
	})
	if errKey != nil {
		t.Fatalf("create key: %v", errKey)
	}
	return key
}

func cand(id, provider string) AuthCandidate {
	return AuthCandidate{ID: id, Provider: provider, Status: "active"}
}

func TestPickRefusesProviderOutsideAllowlist(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, []string{"kiro"})
	got := HandlePick(db, PickRequest{
		Provider:   "openai-compatibility",
		Candidates: []AuthCandidate{cand("auth-1", "openai-compatibility")},
	}, key.KeyHash)
	if !got.Refuse {
		t.Fatalf("provider ngoài allowlist phải bị từ chối, nhận %+v", got)
	}
	if got.Code != "provider_not_allowed" || got.Status != 403 {
		t.Fatalf("mã từ chối sai: %+v", got)
	}
	if got.Resp.Handled || got.Resp.DelegateBuiltin != "" {
		t.Fatalf("từ chối không được kèm response cho host: %+v", got.Resp)
	}
}

func TestPickAllowsProviderInAllowlist(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, []string{"kiro"})
	got := HandlePick(db, PickRequest{
		Provider:   "kiro",
		Candidates: []AuthCandidate{cand("auth-1", "kiro")},
	}, key.KeyHash)
	if got.Refuse {
		t.Fatalf("provider trong allowlist bị từ chối: %+v", got)
	}
	// Không có binding nào và host chỉ hỏi về một provider đã được phép: để host chọn.
	if got.Resp.Handled {
		t.Fatalf("không có binding thì phải trả lại cho host: %+v", got.Resp)
	}
}

func TestPickNarrowsMixedCandidatesToAllowlist(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, []string{"kiro"})
	got := HandlePick(db, PickRequest{
		Provider:  "",
		Providers: []string{"kiro", "codex"},
		Candidates: []AuthCandidate{
			cand("auth-codex", "codex"),
			cand("auth-kiro", "kiro"),
			cand("auth-blank", ""),
		},
	}, key.KeyHash)
	if got.Refuse {
		t.Fatalf("còn candidate được phép mà vẫn từ chối: %+v", got)
	}
	if got.Resp.AuthID != "auth-kiro" {
		t.Fatalf("phải tự chọn candidate được phép, nhận %q", got.Resp.AuthID)
	}
	if !got.Resp.Handled {
		t.Fatal("cắt danh sách rồi thì KHÔNG được trả lại cho host: host không biết allowlist")
	}
}

func TestPickRefusesWhenMixedHasNoAllowedProvider(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, []string{"kiro"})
	got := HandlePick(db, PickRequest{
		Providers:  []string{"codex"},
		Candidates: []AuthCandidate{cand("auth-codex", "codex"), cand("auth-blank", "")},
	}, key.KeyHash)
	if !got.Refuse || got.Code != "provider_not_allowed" {
		t.Fatalf("không candidate nào được phép thì phải từ chối, nhận %+v", got)
	}
}

func TestPickWithoutAllowlistNeverTouchesCandidates(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, nil)
	got := HandlePick(db, PickRequest{
		Provider:   "bat-ky-provider-nao",
		Candidates: []AuthCandidate{cand("auth-1", "bat-ky-provider-nao")},
	}, key.KeyHash)
	if got.Refuse || got.Resp.Handled {
		t.Fatalf("allowlist rỗng = cho mọi nhà cung cấp: %+v", got)
	}
}

func TestPickRefusesWhenBoundCredentialIsNotACandidate(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, nil)
	if errSet := SetBindings(db, key.ID, []Binding{
		{AccountRef: "auth-bound", SharePercent: 100, Enabled: true},
	}); errSet != nil {
		t.Fatalf("set bindings: %v", errSet)
	}
	got := HandlePick(db, PickRequest{
		Provider:   "kiro",
		Candidates: []AuthCandidate{cand("auth-other", "kiro")},
	}, key.KeyHash)
	if !got.Refuse || got.Code != "binding_unavailable" || got.Status != 503 {
		t.Fatalf("gán credential rồi mà không cái nào dùng được thì phải dừng, nhận %+v", got)
	}
	if got.Resp.DelegateBuiltin != "" {
		t.Fatal("không được delegate round-robin: trang admin hứa key chỉ đi qua credential đã gán")
	}
}

func TestPickUsesBoundCandidate(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, nil)
	if errSet := SetBindings(db, key.ID, []Binding{
		{AccountRef: "auth-bound", SharePercent: 100, Enabled: true},
	}); errSet != nil {
		t.Fatalf("set bindings: %v", errSet)
	}
	got := HandlePick(db, PickRequest{
		Provider:   "kiro",
		Candidates: []AuthCandidate{cand("auth-other", "kiro"), cand("auth-bound", "kiro")},
	}, key.KeyHash)
	if got.Refuse || got.Resp.AuthID != "auth-bound" {
		t.Fatalf("phải chọn đúng credential đã gán, nhận %+v", got)
	}
}

func TestPickIgnoresDisabledBindings(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, nil)
	if errSet := SetBindings(db, key.ID, []Binding{
		{AccountRef: "auth-bound", SharePercent: 100, Enabled: false},
	}); errSet != nil {
		t.Fatalf("set bindings: %v", errSet)
	}
	got := HandlePick(db, PickRequest{
		Provider:   "kiro",
		Candidates: []AuthCandidate{cand("auth-other", "kiro")},
	}, key.KeyHash)
	if got.Refuse {
		t.Fatalf("binding đã tắt không được chặn gì: %+v", got)
	}
	if got.Resp.Handled {
		t.Fatalf("mọi binding đã tắt = coi như chưa gán, để host chọn: %+v", got.Resp)
	}
}

func TestPickWithoutKeyIsNeverHandled(t *testing.T) {
	db := newDB(t)
	got := HandlePick(db, PickRequest{Provider: "kiro",
		Candidates: []AuthCandidate{cand("auth-1", "kiro")}}, "")
	if got.Refuse || got.Resp.Handled {
		t.Fatalf("traffic không có key mkp phải đi nguyên: %+v", got)
	}
	got = HandlePick(db, PickRequest{Provider: "kiro",
		Candidates: []AuthCandidate{cand("auth-1", "kiro")}}, "bam-khong-ton-tai")
	if got.Refuse || got.Resp.Handled {
		t.Fatalf("key lạ phải đi nguyên: %+v", got)
	}
}

func TestPickSpreadsBySharePercent(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, nil)
	if errSet := SetBindings(db, key.ID, []Binding{
		{AccountRef: "auth-a", SharePercent: 75, Enabled: true},
		{AccountRef: "auth-b", SharePercent: 25, Enabled: true},
	}); errSet != nil {
		t.Fatalf("set bindings: %v", errSet)
	}
	seen := map[string]int{}
	for i := 0; i < 100; i++ {
		got := HandlePick(db, PickRequest{
			Provider:   "kiro",
			Candidates: []AuthCandidate{cand("auth-a", "kiro"), cand("auth-b", "kiro")},
		}, key.KeyHash)
		if got.Refuse {
			t.Fatalf("lượt %d bị từ chối: %+v", i, got)
		}
		seen[got.Resp.AuthID]++
	}
	if seen["auth-a"] != 75 || seen["auth-b"] != 25 {
		t.Fatalf("chia lượt sai tỷ lệ 75/25: %v", seen)
	}
}
