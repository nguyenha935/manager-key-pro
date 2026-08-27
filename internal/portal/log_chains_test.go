package portal

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Chuỗi retry phải đi kèm phản hồi danh sách log, với id tài khoản nội bộ được
// che thành số thứ tự (slot). Lỗi của từng lượt thuộc về lượt đó; request chỉ
// một lượt thì không sinh chuỗi.
func TestLogListCarriesAttemptChains(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "chains.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u1', 'alice', 'user', 'active', 'ref-u1', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES ('k1', 'u1', 'hash-k1', x'00', x'00', 'sk-x', 'k', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}
	for _, req := range []string{"r-multi", "r-one"} {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, user_id, mode, outcome, created_at)
			VALUES (?, 'k1', 'u1', 'standard', 'succeeded', 1)`, req); errExec != nil {
			t.Fatalf("seed log %s: %v", req, errExec)
		}
	}
	// Hai lượt trên hai tài khoản khác nhau: lỗi rồi chuyển key, lượt sau thành công.
	for _, acct := range []string{"claude:apikey:aaaa1111bbbb", "claude:apikey:cccc2222dddd"} {
		if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
			RequestID: "r-multi", KeyID: "k1", UpstreamAccount: acct,
		}); errReg != nil {
			t.Fatalf("register: %v", errReg)
		}
	}
	if _, _, ok, errClaim := db.RequestAttempts().Claim("k1", "claude:apikey:aaaa1111bbbb",
		store.AttemptUsage{Outcome: "failed", HTTPStatus: 502,
			ErrorCode: "upstream_failing", ErrorType: "upstream"}, 0); errClaim != nil || !ok {
		t.Fatalf("claim 1: %v ok=%v", errClaim, ok)
	}
	if _, _, ok, errClaim := db.RequestAttempts().Claim("k1", "claude:apikey:cccc2222dddd",
		store.AttemptUsage{Outcome: "succeeded", TotalTokens: 500}, 0); errClaim != nil || !ok {
		t.Fatalf("claim 2: %v ok=%v", errClaim, ok)
	}
	if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: "r-one", KeyID: "k1", UpstreamAccount: "claude:apikey:eeee3333ffff",
	}); errReg != nil {
		t.Fatalf("register single: %v", errReg)
	}

	s := &Server{db: db}
	rec := httptest.NewRecorder()
	s.writeKeyLogs(rec, httptest.NewRequest("GET", "/v1/key/logs?page=1", nil),
		store.Key{ID: "k1", Name: "k", UserID: "u1"})
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Logs   []json.RawMessage `json:"logs"`
		Chains map[string][]struct {
			AttemptNo    int    `json:"attempt_no"`
			Slot         int    `json:"slot"`
			Outcome      string `json:"outcome"`
			ErrorCode    string `json:"error_code"`
			SwitchedAway bool   `json:"switched_away"`
		} `json:"chains"`
	}
	if errDecode := json.Unmarshal(rec.Body.Bytes(), &body); errDecode != nil {
		t.Fatalf("decode: %v", errDecode)
	}

	multi := body.Chains["r-multi"]
	if len(multi) != 2 {
		t.Fatalf("phải có 2 lượt trong chuỗi, có %d", len(multi))
	}
	if multi[0].Outcome != "failed" || multi[0].ErrorCode != "upstream_failing" || !multi[0].SwitchedAway {
		t.Errorf("lượt 1 sai: %+v", multi[0])
	}
	if multi[0].Slot != 1 || multi[1].Slot != 2 {
		t.Errorf("slot sai: %d, %d", multi[0].Slot, multi[1].Slot)
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "aaaa1111bbbb") {
		t.Error("phơi auth id nội bộ ra phản hồi portal")
	}
	if _, has := body.Chains["r-one"]; has {
		t.Error("request một lượt không được sinh chuỗi")
	}
}
