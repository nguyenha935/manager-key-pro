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

// TestPhucVuKhachBangBanDocDuocGanNhat: config.yaml hỏng thì đường phục vụ khách dùng bản cũ,
// còn Read vẫn báo lỗi để phép quét không xoá hàng oan.
func TestPhucVuKhachBangBanDocDuocGanNhat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	ghi := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const tốt = "gemini-api-key:\n  - api-key: khoa-aaaa\n    models:\n      - name: m-1\n"
	var c HostCache
	ghi("gemini-api-key: [")
	if got := c.Serving(path); len(got.Credentials) != 0 {
		t.Fatalf("chưa đọc được lần nào mà có %d credential", len(got.Credentials))
	}
	ghi(tốt)
	if got := c.Serving(path); len(got.Credentials) != 1 {
		t.Fatalf("tệp tốt: %+v", got)
	}
	ghi(tốt + "  hong: [\n")
	if got := c.Serving(path); len(got.Credentials) != 1 || got.Credentials[0].APIKey != "khoa-aaaa" {
		t.Errorf("tệp hỏng mà không dùng bản cũ: %+v", got)
	}
	if _, err := c.Read(path); err == nil {
		t.Error("Read không báo tệp hỏng")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := c.Serving(path); len(got.Credentials) != 1 {
		t.Error("tệp đang được thay mà mất bản cũ")
	}
	if got := c.Serving(filepath.Join(t.TempDir(), "khac.yaml")); len(got.Credentials) != 0 {
		t.Error("đường dẫn khác mà trả credential của tệp cũ")
	}
}
