package catalog

import (
	"context"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Nhãn của credential api-key là khoá đã che ĐÚNG khuôn panel CPA, để hai màn
// hình gọi một credential bằng cùng một tên. Bản trước nhãn rỗng, và màn hình
// ghép "sk…" với đuôi MÃ BĂM: key sk******14 trên panel hiện thành sk…a25b.

// TestCheKhoaGiongPanelCPA chép đúng các ca của hàm che khoá trong
// static/management.html: dài từ bốn ký tự thì hai đầu hai ký tự và sáu sao,
// ngắn hơn thì một ký tự mỗi đầu và tám sao.
func TestCheKhoaGiongPanelCPA(t *testing.T) {
	for khoa, muon := range map[string]string{
		"sk-vector-key-1-dai-14":   "sk******14",
		"abcd":                     "ab******cd",
		"abc":                      "a********c",
		"x":                        "x********x",
		"  sk-co-khoang-trang-9x ": "sk******9x",
		"":                         "",
	} {
		if got := maskAPIKey(khoa); got != muon {
			t.Errorf("maskAPIKey(%q) = %q, muốn %q", khoa, got, muon)
		}
	}
}

func TestNhapConfigGanNhanKhoaDaChe(t *testing.T) {
	const khoaClaude, khoaCompat = "sk-vector-key-claude-14", "sk-compat-entry-key-7q"
	path := writeFile(t, t.TempDir(), "config.yaml", strings.Join([]string{
		"claude-api-key:",
		"  - api-key: " + khoaClaude,
		"    base-url: https://claude.relay.example",
		"openai-compatibility:",
		"  - name: relaya",
		"    base-url: https://api.relay.example/v1",
		"    api-key-entries:",
		"      - api-key: " + khoaCompat,
	}, "\n"))
	accounts, err := importFromHostConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	nhan := map[string]string{}
	for _, a := range accounts {
		nhan[a.Kind] = a.Label
		if strings.Contains(a.Label, khoaClaude[3:12]) || strings.Contains(a.Label, khoaCompat[3:12]) {
			t.Fatalf("nhãn %q lộ phần giữa của khoá", a.Label)
		}
	}
	if nhan["claude:apikey"] != "sk******14" || nhan["openai-compatibility:relaya"] != "sk******7q" {
		t.Fatalf("nhãn = %v, muốn khoá đã che sk******14 và sk******7q", nhan)
	}
}

// TestLamTuoiSuaNhanChupLaDuoiMaBam canh phép sửa log cũ: hàng request có nhãn
// chụp đúng bằng đuôi mã băm được thay bằng nhãn thật; hàng có nhãn thật khác
// và hàng của credential không còn khoá để che thì giữ nguyên.
func TestLamTuoiSuaNhanChupLaDuoiMaBam(t *testing.T) {
	db := openTestDB(t)
	const khoa = "sk-vector-key-claude-14"
	path := writeFile(t, t.TempDir(), "config.yaml", strings.Join([]string{
		"claude-api-key:",
		"  - api-key: " + khoa,
		"    base-url: https://claude.relay.example",
	}, "\n"))
	id := cpaAuthID("claude:apikey", khoa, "https://claude.relay.example", "", "", "")
	const daGo = "claude:apikey:0123456789ab"
	for _, r := range [][3]string{
		{"r1", id, id[len(id)-4:]},
		{"r2", id, "nhãn người vận hành"},
		{"r3", daGo, daGo[len(daGo)-4:]},
		{"r4", "codex-a@example.com.json", "a@example.com"},
	} {
		if _, err := db.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at, selected_auth_id, auth_label)
			VALUES (?, 'k', 'u', ?, ?, ?)`, r[0], store.Now(), r[1], r[2]); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := Refresh(context.Background(), db, Config{
		HostConfigPath: path,
		AuthDirs:       []string{t.TempDir()},
		FetchHostAuths: func() ([]HostAuth, error) { return nil, nil },
	}, true); err != nil {
		t.Fatalf("làm tươi: %v", err)
	}

	// Phép sửa đọc cả bảng request nên chỉ chạy một lần: hàng tới sau lần ấy không bị đụng.
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, started_at, selected_auth_id, auth_label)
		VALUES ('r5', 'k', 'u', ?, ?, ?)`, store.Now(), id, id[len(id)-4:]); err != nil {
		t.Fatal(err)
	}
	if _, err := Refresh(context.Background(), db, Config{HostConfigPath: path, AuthDirs: []string{t.TempDir()}}, true); err != nil {
		t.Fatal(err)
	}

	for req, muon := range map[string]string{
		"r5": id[len(id)-4:],
		"r1": "sk******14",
		"r2": "nhãn người vận hành",
		"r3": daGo[len(daGo)-4:],
		"r4": "a@example.com",
	} {
		var got string
		if err := db.SQL().QueryRow(`SELECT auth_label FROM requests WHERE request_id = ?`, req).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != muon {
			t.Errorf("%s: nhãn chụp %q, muốn %q", req, got, muon)
		}
	}
}
