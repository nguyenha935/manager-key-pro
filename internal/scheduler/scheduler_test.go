package scheduler

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// openTestDB dựng một tệp dữ liệu tạm với một người dùng và một key.
func openTestDB(t *testing.T, keyID, keyHash string, allowedProviders []string) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", errClose)
		}
	})

	now := store.Now()
	if _, errUser := db.SQL().Exec(
		`INSERT INTO users (id, username, referral_code, created_at) VALUES (?, ?, ?, ?)`,
		"user-1", "nguoi-dung", "ref-"+keyID, now); errUser != nil {
		t.Fatalf("thêm người dùng: %v", errUser)
	}
	raw, errMarshal := json.Marshal(allowedProviders)
	if errMarshal != nil {
		t.Fatalf("mã hoá danh sách nhà cung cấp: %v", errMarshal)
	}
	if _, errKey := db.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, allowed_providers, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		keyID, "user-1", keyHash, []byte{1}, []byte{2}, string(raw), now, now); errKey != nil {
		t.Fatalf("thêm key: %v", errKey)
	}
	return db
}

func addBinding(t *testing.T, db *store.DB, keyID, ref string, share, priority int64, enabled bool) {
	t.Helper()
	flag := 0
	if enabled {
		flag = 1
	}
	if _, errExec := db.SQL().Exec(`
		INSERT INTO key_account_bindings (key_id, account_ref, share_percent, priority, enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		keyID, ref, share, priority, flag, store.Now()); errExec != nil {
		t.Fatalf("thêm ràng buộc %s: %v", ref, errExec)
	}
}

// TestPickIgnoresRequestsWithoutKey canh luật nền: request không mang key của
// plugin không bao giờ bị đụng tới.
func TestPickIgnoresRequestsWithoutKey(t *testing.T) {
	db := openTestDB(t, "key-1", "hash-1", nil)
	req := PickRequest{Provider: "codex", Candidates: []Candidate{{ID: "c1", Provider: "codex"}}}

	resp, refusal, errPick := HandlePick(db, req, "")
	if errPick != nil || refusal != nil || resp.Handled {
		t.Fatalf("băm rỗng phải trả chưa xử lý, nhận resp=%+v refusal=%v err=%v", resp, refusal, errPick)
	}
	resp, refusal, errPick = HandlePick(db, req, "hash-khong-co-trong-bang")
	if errPick != nil || refusal != nil || resp.Handled {
		t.Fatalf("key lạ phải trả chưa xử lý, nhận resp=%+v refusal=%v err=%v", resp, refusal, errPick)
	}
}

// TestProvidersRunBeforeBindings là phép thử của THỨ TỰ, thứ dễ đảo nhất khi
// viết lại.
//
// Key chỉ được đi qua claude, nhưng ràng buộc lại trỏ vào một credential codex.
// Lọc đúng thứ tự thì codex bị cắt trước, và lượt này kết thúc bằng từ chối
// 503 vì không còn credential nào được gán dùng được. Lọc ngược lại thì
// credential codex được chọn, tức một ràng buộc trỏ vào nhà cung cấp bị cấm
// vẫn chạy.
func TestProvidersRunBeforeBindings(t *testing.T) {
	db := openTestDB(t, "key-order", "hash-order", []string{"claude"})
	addBinding(t, db, "key-order", "codex-cred", 100, 0, true)

	req := PickRequest{
		// Provider rỗng: chế độ trộn, nhà cung cấp nằm ở từng ứng viên.
		Candidates: []Candidate{
			{ID: "claude-cred", Provider: "claude"},
			{ID: "codex-cred", Provider: "codex"},
		},
	}
	resp, refusal, errPick := HandlePick(db, req, "hash-order")
	if errPick != nil {
		t.Fatalf("lỗi không mong đợi: %v", errPick)
	}
	if resp.AuthID == "codex-cred" {
		t.Fatal("ràng buộc đã chạy trước danh sách nhà cung cấp: credential bị cấm vẫn được chọn")
	}
	if refusal == nil {
		t.Fatalf("phải từ chối, nhận resp=%+v", resp)
	}
	if refusal.Code != outcome.CodeBindingUnavailable || refusal.HTTPStatus != 503 {
		t.Fatalf("từ chối = %q/%d, muốn %q/503", refusal.Code, refusal.HTTPStatus, outcome.CodeBindingUnavailable)
	}
}

// TestRefusalCarriesHTTPStatus canh vế "từ chối phải là lỗi có mã trạng thái".
// Một câu trả lời rỗng bị máy chủ hiểu là chưa xử lý, rồi nó tự chọn lại và
// cổng chặn thành vô hiệu.
func TestRefusalCarriesHTTPStatus(t *testing.T) {
	db := openTestDB(t, "key-refuse", "hash-refuse", []string{"claude"})
	req := PickRequest{Provider: "codex", Candidates: []Candidate{{ID: "codex-cred", Provider: "codex"}}}

	resp, refusal, errPick := HandlePick(db, req, "hash-refuse")
	if errPick != nil {
		t.Fatalf("lỗi không mong đợi: %v", errPick)
	}
	if refusal == nil {
		t.Fatalf("nhà cung cấp bị cấm phải bị từ chối, nhận resp=%+v", resp)
	}
	if refusal.Code != outcome.CodeProviderNotAllowed || refusal.HTTPStatus != 403 {
		t.Fatalf("từ chối = %q/%d, muốn %q/403", refusal.Code, refusal.HTTPStatus, outcome.CodeProviderNotAllowed)
	}
	if refusal.Error() == "" {
		t.Fatal("từ chối phải là một error có câu chữ")
	}
	if resp.Handled {
		t.Fatal("từ chối không được kèm câu trả lời đã xử lý")
	}
}

// TestProviderEntryPinsOneCredential canh hai hình dạng của một mục danh sách:
// tên nhà cung cấp thuần cho cả nhà cung cấp, "provider:id" chỉ cho đúng một
// credential. Tách bằng dấu hai chấm ĐẦU TIÊN, vì id của máy chủ tự nó chứa
// nhiều dấu hai chấm.
func TestProviderEntryPinsOneCredential(t *testing.T) {
	db := openTestDB(t, "key-pin", "hash-pin", []string{"codex:claude:apikey:fd74e9378020"})
	req := PickRequest{
		Provider: "codex",
		Candidates: []Candidate{
			{ID: "claude:apikey:fd74e9378020", Provider: "codex"},
			{ID: "codex-khac", Provider: "codex"},
		},
	}
	resp, refusal, errPick := HandlePick(db, req, "hash-pin")
	if errPick != nil || refusal != nil {
		t.Fatalf("phải chọn được, nhận refusal=%v err=%v", refusal, errPick)
	}
	if resp.AuthID != "claude:apikey:fd74e9378020" {
		t.Fatalf("AuthID = %q, muốn credential đã ghim", resp.AuthID)
	}
}

// TestWeightedShareSplit canh phép chia lượt theo trọng số: 70/30 trên 100 lượt
// phải ra ĐÚNG 70 và 30. Người vận hành đặt tỉ lệ để canh hạn mức của nhà cung
// cấp, nên sai số ngẫu nhiên ở đây là sai số thật trên hoá đơn.
func TestWeightedShareSplit(t *testing.T) {
	db := openTestDB(t, "key-share", "hash-share", nil)
	addBinding(t, db, "key-share", "cred-a", 70, 0, true)
	addBinding(t, db, "key-share", "cred-b", 30, 1, true)

	req := PickRequest{
		Provider: "codex",
		Candidates: []Candidate{
			{ID: "cred-a", Provider: "codex"},
			{ID: "cred-b", Provider: "codex"},
		},
	}
	counts := map[string]int{}
	for i := 0; i < 100; i++ {
		resp, refusal, errPick := HandlePick(db, req, "hash-share")
		if errPick != nil || refusal != nil {
			t.Fatalf("lượt %d: refusal=%v err=%v", i, refusal, errPick)
		}
		if !resp.Handled {
			t.Fatalf("lượt %d: phải được xử lý", i)
		}
		counts[resp.AuthID]++
	}
	if counts["cred-a"] != 70 || counts["cred-b"] != 30 {
		t.Fatalf("chia lượt = %v, muốn cred-a 70 và cred-b 30", counts)
	}
}

// TestPrioritySortsOnlyDoesNotWeight canh vế "priority chỉ để sắp thứ tự đọc":
// hai ràng buộc cùng tỉ lệ nhưng khác priority vẫn nhận số lượt bằng nhau.
func TestPrioritySortsOnlyDoesNotWeight(t *testing.T) {
	db := openTestDB(t, "key-prio", "hash-prio", nil)
	addBinding(t, db, "key-prio", "cred-a", 50, 9, true)
	addBinding(t, db, "key-prio", "cred-b", 50, 0, true)

	req := PickRequest{
		Provider: "codex",
		Candidates: []Candidate{
			{ID: "cred-a", Provider: "codex"},
			{ID: "cred-b", Provider: "codex"},
		},
	}
	counts := map[string]int{}
	for i := 0; i < 100; i++ {
		resp, _, errPick := HandlePick(db, req, "hash-prio")
		if errPick != nil {
			t.Fatalf("lượt %d: %v", i, errPick)
		}
		counts[resp.AuthID]++
	}
	if counts["cred-a"] != 50 || counts["cred-b"] != 50 {
		t.Fatalf("chia lượt = %v, muốn 50/50 vì priority không tham gia phép chia", counts)
	}
}

// TestBindingUnavailableWhenNoneMatch canh vế "gán credential là một quyết
// định": không cái nào dùng được thì dừng, chứ không lặng lẽ đi qua tài khoản
// khác.
func TestBindingUnavailableWhenNoneMatch(t *testing.T) {
	db := openTestDB(t, "key-unavail", "hash-unavail", nil)
	addBinding(t, db, "key-unavail", "cred-da-go", 100, 0, true)

	req := PickRequest{Provider: "codex", Candidates: []Candidate{{ID: "cred-khac", Provider: "codex"}}}
	resp, refusal, errPick := HandlePick(db, req, "hash-unavail")
	if errPick != nil {
		t.Fatalf("lỗi không mong đợi: %v", errPick)
	}
	if resp.AuthID != "" {
		t.Fatalf("không được chọn credential ngoài danh sách gán, nhận %q", resp.AuthID)
	}
	if refusal == nil || refusal.Code != outcome.CodeBindingUnavailable || refusal.HTTPStatus != 503 {
		t.Fatalf("từ chối = %+v, muốn %q/503", refusal, outcome.CodeBindingUnavailable)
	}
}

// TestKeyWithoutRulesIsNotHandled canh vế cuối: key không khai gì thì máy chủ
// tự chọn như khi không có plugin.
func TestKeyWithoutRulesIsNotHandled(t *testing.T) {
	db := openTestDB(t, "key-tron", "hash-tron", nil)
	req := PickRequest{Provider: "codex", Candidates: []Candidate{{ID: "cred-a", Provider: "codex"}}}

	resp, refusal, errPick := HandlePick(db, req, "hash-tron")
	if errPick != nil || refusal != nil {
		t.Fatalf("refusal=%v err=%v", refusal, errPick)
	}
	if resp.Handled {
		t.Fatal("key không khai gì thì phải để máy chủ tự chọn")
	}
}

// TestCandidateMatchesBothShapes canh khớp hai chiều giữa dạng đầy đủ
// "provider:kind:id" và phần đuôi trần.
func TestCandidateMatchesBothShapes(t *testing.T) {
	cases := []struct {
		name        string
		candidateID string
		accountRef  string
		provider    string
		want        bool
	}{
		{"trùng nguyên văn", "abc.json", "abc.json", "codex", true},
		{"ràng buộc đầy đủ, ứng viên trần", "fd74e9378020", "claude:apikey:fd74e9378020", "claude", true},
		{"ràng buộc đầy đủ nhưng sai nhà cung cấp", "fd74e9378020", "claude:apikey:fd74e9378020", "codex", false},
		{"ứng viên đầy đủ, ràng buộc trần", "claude:apikey:fd74e9378020", "fd74e9378020", "claude", true},
		{"không liên quan", "a", "b", "claude", false},
		{"chuỗi rỗng không bao giờ khớp", "", "", "claude", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := candidateMatches(tc.candidateID, tc.accountRef, tc.provider); got != tc.want {
				t.Fatalf("candidateMatches = %v, muốn %v", got, tc.want)
			}
		})
	}
}
