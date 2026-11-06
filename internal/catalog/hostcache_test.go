package catalog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoaiTruTheoKyTuDaiDien(t *testing.T) {
	m := ConfigModel{Name: "text-embedding-3-large", Alias: "emb-large"}
	for _, p := range []string{"text-embedding-*", "*-LARGE", "emb-large"} {
		if !Excluded([]string{p}, m) {
			t.Errorf("mẫu %q không loại %v", p, m)
		}
	}
	for _, p := range []string{"text-embedding", "gpt-*", ""} {
		if Excluded([]string{p}, m) {
			t.Errorf("mẫu %q loại nhầm %v", p, m)
		}
	}
}

// Sửa config.yaml thì lần đọc sau phải thấy, kể cả khi độ dài tệp không đổi.
func TestBoDemDocLaiKhiTepDoi(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	write := func(key string, mod time.Time) {
		t.Helper()
		body := "gemini-api-key:\n  - api-key: " + key + "\n    models:\n      - name: m-1\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	var c HostCache
	t0 := time.Now().Add(-time.Hour)
	write("khoa-aaaa", t0)
	first, err := c.Read(path)
	if err != nil || len(first.Credentials) != 1 || first.Credentials[0].APIKey != "khoa-aaaa" {
		t.Fatalf("lần đọc đầu: %+v %v", first, err)
	}
	write("khoa-bbbb", t0.Add(time.Minute))
	second, err := c.Read(path)
	if err != nil || len(second.Credentials) != 1 || second.Credentials[0].APIKey != "khoa-bbbb" {
		t.Fatalf("tệp đã đổi mà vẫn trả bản cũ: %+v %v", second, err)
	}
}
