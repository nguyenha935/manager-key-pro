package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestChuyenKhoaGiuNguyenBanRo là phép kiểm của đường chuyển khoá.
//
// Sau khi chuyển, bản mã mới phải giải được bằng khoá MỚI và cho đúng chuỗi key
// cũ, còn khoá CŨ thì không giải được nữa. key_hash không đổi nên quyền gọi API
// của khách không bị ảnh hưởng.
func TestChuyenKhoaGiuNguyenBanRo(t *testing.T) {
	thư := t.TempDir()
	đường := filepath.Join(thư, "mkp.db")
	cũ := strings.Repeat("11", 32)
	mới := strings.Repeat("22", 32)
	t.Setenv("MKP_TEST_CU", cũ)
	t.Setenv("MKP_TEST_MOI", mới)

	bíMậtCũ, errCũ := crypto.ParseSecret(cũ)
	if errCũ != nil {
		t.Fatalf("khoá cũ: %v", errCũ)
	}
	bíMậtMới, errMới := crypto.ParseSecret(mới)
	if errMới != nil {
		t.Fatalf("khoá mới: %v", errMới)
	}

	db, errOpen := store.Open(đường)
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO users (id, username, password_hash, referral_code, created_at)
		 VALUES ('u1', 'nguoidung', 'x', 'ma', 1)`); err != nil {
		t.Fatalf("dựng người dùng: %v", err)
	}
	chuỗi := map[string]string{}
	bămCũ := map[string]string{}
	for _, id := range []string{"k1", "k2"} {
		_, rõ, errTạo := keys.Create(db, bíMậtCũ, keys.CreateInput{
			ID: id, UserID: "u1", Name: id, ExpiresAt: keys.NeverExpires,
		})
		if errTạo != nil {
			t.Fatalf("tạo key %s: %v", id, errTạo)
		}
		chuỗi[id] = rõ
		// key_hash không nằm trên struct Key - đúng, nó là bí mật của gói keys -
		// nên đọc thẳng cột để so trước sau.
		var băm string
		if errBăm := db.SQL().QueryRow(
			`SELECT key_hash FROM keys WHERE id = ?`, id).Scan(&băm); errBăm != nil {
			t.Fatalf("đọc key_hash của %s: %v", id, errBăm)
		}
		bămCũ[id] = băm
	}
	if err := db.Close(); err != nil {
		t.Fatalf("đóng cơ sở dữ liệu: %v", err)
	}

	// dry-run không được ghi gì.
	if err := rotateSecret([]string{"--db", đường, "--old-secret-env", "MKP_TEST_CU",
		"--new-secret-env", "MKP_TEST_MOI", "--dry-run"}); err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if got := đọcLại(t, đường, "k1", bíMậtCũ); got != chuỗi["k1"] {
		t.Error("dry-run đã ghi: khoá cũ không còn giải được bản mã cũ")
	}

	if err := rotateSecret([]string{"--db", đường, "--old-secret-env", "MKP_TEST_CU",
		"--new-secret-env", "MKP_TEST_MOI"}); err != nil {
		t.Fatalf("chuyển khoá: %v", err)
	}
	for id, rõ := range chuỗi {
		if got := đọcLại(t, đường, id, bíMậtMới); got != rõ {
			t.Errorf("key %s: khoá mới giải ra %q, muốn chuỗi cũ", id, maskLength(got))
		}
		if got := đọcLại(t, đường, id, bíMậtCũ); got != "" {
			t.Errorf("key %s: khoá CŨ vẫn giải được sau khi chuyển", id)
		}
	}
	// key_hash không đổi: quyền gọi API của khách giữ nguyên.
	db2, err := store.Open(đường)
	if err != nil {
		t.Fatalf("mở lại: %v", err)
	}
	defer func() {
		if errClose := db2.Close(); errClose != nil {
			t.Errorf("đóng: %v", errClose)
		}
	}()
	for id, băm := range bămCũ {
		var sau string
		if errĐọc := db2.SQL().QueryRow(
			`SELECT key_hash FROM keys WHERE id = ?`, id).Scan(&sau); errĐọc != nil {
			t.Fatalf("đọc key_hash của %s: %v", id, errĐọc)
		}
		if sau != băm {
			t.Errorf("key %s: key_hash đã đổi", id)
		}
	}
}

// TestChuyenKhoaTuChoiKhoaSai: khoá cũ sai thì KHÔNG được ghi gì.
func TestChuyenKhoaTuChoiKhoaSai(t *testing.T) {
	thư := t.TempDir()
	đường := filepath.Join(thư, "mkp.db")
	t.Setenv("MKP_TEST_CU", strings.Repeat("11", 32))
	t.Setenv("MKP_TEST_SAI", strings.Repeat("33", 32))
	t.Setenv("MKP_TEST_MOI", strings.Repeat("22", 32))
	bíMậtCũ, _ := crypto.ParseSecret(strings.Repeat("11", 32))

	db, errOpen := store.Open(đường)
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO users (id, username, password_hash, referral_code, created_at)
		 VALUES ('u1', 'nguoidung', 'x', 'ma', 1)`); err != nil {
		t.Fatalf("dựng người dùng: %v", err)
	}
	_, rõ, errTạo := keys.Create(db, bíMậtCũ, keys.CreateInput{
		ID: "k1", UserID: "u1", Name: "k1", ExpiresAt: keys.NeverExpires,
	})
	if errTạo != nil {
		t.Fatalf("tạo key: %v", errTạo)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("đóng: %v", err)
	}

	if err := rotateSecret([]string{"--db", đường, "--old-secret-env", "MKP_TEST_SAI",
		"--new-secret-env", "MKP_TEST_MOI"}); err == nil {
		t.Fatal("khoá cũ sai mà lệnh vẫn chạy xong")
	}
	if got := đọcLại(t, đường, "k1", bíMậtCũ); got != rõ {
		t.Error("lệnh đã ghi dù khoá cũ sai")
	}
	// Và khoá mới trùng khoá cũ thì từ chối.
	if err := rotateSecret([]string{"--db", đường, "--old-secret-env", "MKP_TEST_CU",
		"--new-secret-env", "MKP_TEST_CU"}); err == nil {
		t.Error("khoá mới trùng khoá cũ mà vẫn chạy")
	}
}

// đọcLại giải bản mã của một key bằng bí mật cho trước; chuỗi rỗng nghĩa là
// không giải được.
func đọcLại(t *testing.T, đường, id string, bíMật []byte) string {
	t.Helper()
	db, err := store.Open(đường)
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	defer func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", errClose)
		}
	}()
	var cipher, nonce []byte
	if errRow := db.SQL().QueryRow(
		`SELECT key_cipher, key_nonce FROM keys WHERE id = ?`, id).Scan(&cipher, &nonce); errRow != nil {
		t.Fatalf("đọc bản mã của %s: %v", id, errRow)
	}
	rõ, errGiải := crypto.DecryptKey(cipher, nonce, bíMật)
	if errGiải != nil {
		return ""
	}
	return rõ
}

// maskLength che bản rõ trong thông điệp lỗi: chỉ nói độ dài.
func maskLength(s string) string {
	return "<" + itoa(len(s)) + " ký tự>"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

var _ = os.Getenv
