package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// rotateSecret mã lại MỌI bản mã từ khoá cũ sang khoá mới: chuỗi key khách và
// khoá nhà cung cấp của nguồn embedding riêng, và khoá riêng của nguồn System
// One.
//
// VÌ SAO CẦN LỆNH NÀY. Bản trước rơi về một khoá 64 hex ghi cứng trong
// internal/config/config.go, tức một khoá nằm trong kho mã, và bản chạy thật
// dùng đúng giá trị ấy. Xoay sang khoá mới mà không mã lại thì mọi key đã lưu
// không giải được nữa và đường Reveal hỏng vĩnh viễn.
//
// BA PHÉP CANH, và lệnh dừng ngay khi một phép nào không đạt:
//
//  1. Khoá cũ giải được TẤT CẢ các hàng. Một hàng không giải được nghĩa là
//     khoá cũ sai, và lúc đó mã lại là phá dữ liệu.
//  2. Bản mã mới giải lại được và cho ĐÚNG bản rõ cũ, kiểm ngay trong cùng
//     giao dịch trước khi commit.
//  3. Khoá mới khác khoá cũ. Chạy lại với cùng một khoá là một lần ghi vô ích
//     trên dữ liệu bí mật.
//
// Cả hai khoá nhận qua TÊN biến môi trường, theo đúng luật của công cụ này:
// tham số dòng lệnh nằm lại trong lịch sử vỏ lệnh và trong bảng tiến trình.
//
// Bản rõ của key KHÔNG bao giờ được in ra, kể cả khi lỗi.
func rotateSecret(args []string) error {
	fs := flag.NewFlagSet("rotate-secret", flag.ExitOnError)
	dbPath := fs.String("db", "", "tệp dữ liệu")
	oldEnv := fs.String("old-secret-env", "", "TÊN biến môi trường chứa khoá CŨ")
	newEnv := fs.String("new-secret-env", "", "TÊN biến môi trường chứa khoá MỚI")
	dryRun := fs.Bool("dry-run", false, "chỉ thử giải, không ghi gì")
	if errParse := fs.Parse(args); errParse != nil {
		return errParse
	}
	cũ, errCũ := secretFromEnv(*oldEnv)
	if errCũ != nil {
		return fmt.Errorf("khoá cũ: %w", errCũ)
	}
	mới, errMới := secretFromEnv(*newEnv)
	if errMới != nil {
		return fmt.Errorf("khoá mới: %w", errMới)
	}
	if string(cũ) == string(mới) {
		return errors.New("khoá mới trùng khoá cũ, không có gì để chuyển")
	}
	db, errOpen := openDB(*dbPath)
	if errOpen != nil {
		return errOpen
	}
	defer func() { _ = db.Close() }()

	// MỌI bảng giữ bản mã bằng khoá này, không chỉ bảng key. Thiếu một bảng
	// ở đây thì sau lần xoay khoá, bản mã của bảng ấy không giải được nữa và
	// không ai biết cho tới khi có người cần tới nó.
	type bảngMã struct {
		tên, nhãn string
	}
	bảng := []bảngMã{
		{"keys", "key"},
		// Bảng hợp nhất các khoá riêng của 4 đường API bổ sung (4C: xoay đồng
		// thời cùng 3 bảng cũ bên dưới để rollback tức thì không gãy giải mã).
		{"extra_source_keys", "khoá nguồn API bổ sung"},
		// Khoá nhà cung cấp của nguồn embedding riêng. Nguồn không có khoá
		// (máy chủ nội bộ như Ollama) thì không có bản mã để chuyển.
		{"embed_providers", "khoá nguồn embedding"},
		// Khoá riêng của nguồn System One. Nguồn mượn khoá của CPA không có
		// bản mã nào ở đây.
		{"systemone_sources", "khoá nguồn System One"},
		// Khoá riêng của nguồn rerank. Nguồn mượn khoá qua key_from hoặc máy
		// chủ nội bộ không có bản mã nào ở đây.
		{"rerank_providers", "khoá nguồn rerank"},
	}
	type hàng struct {
		bảng, nhãn string
		id         string
		cipher     []byte
		nonce      []byte
	}
	var đọc []hàng
	for _, b := range bảng {
		rows, errQuery := db.SQL().Query(`SELECT id, key_cipher, key_nonce FROM ` + b.tên +
			` WHERE key_cipher IS NOT NULL AND length(key_cipher) > 0 ORDER BY id`)
		if errQuery != nil {
			return fmt.Errorf("đọc bảng %s: %w", b.tên, errQuery)
		}
		n := 0
		for rows.Next() {
			h := hàng{bảng: b.tên, nhãn: b.nhãn}
			if errScan := rows.Scan(&h.id, &h.cipher, &h.nonce); errScan != nil {
				_ = rows.Close()
				return fmt.Errorf("đọc hàng %s: %w", b.tên, errScan)
			}
			đọc = append(đọc, h)
			n++
		}
		if errRows := rows.Err(); errRows != nil {
			_ = rows.Close()
			return fmt.Errorf("duyệt bảng %s: %w", b.tên, errRows)
		}
		if errClose := rows.Close(); errClose != nil {
			return fmt.Errorf("đóng con trỏ: %w", errClose)
		}
		fmt.Printf("đọc %d %s\n", n, b.nhãn)
	}

	// Giải TRƯỚC toàn bộ, ngoài giao dịch: một hàng không giải được là dừng
	// ngay, chưa ghi gì cả.
	bảnRõ := make(map[string]string, len(đọc))
	khoáHàng := func(h hàng) string { return h.bảng + "\x00" + h.id }
	for _, h := range đọc {
		rõ, errGiải := crypto.DecryptKey(h.cipher, h.nonce, cũ)
		if errGiải != nil {
			return fmt.Errorf("khoá cũ không giải được %s %s: %w", h.nhãn, h.id, errGiải)
		}
		bảnRõ[khoáHàng(h)] = rõ
	}
	fmt.Printf("khoá cũ giải được cả %d bản mã\n", len(bảnRõ))
	if *dryRun {
		fmt.Println("dry-run: không ghi gì")
		return nil
	}

	đổi := 0
	errTx := db.Tx(func(tx *sql.Tx) error {
		for _, h := range đọc {
			rõ := bảnRõ[khoáHàng(h)]
			cipherMới, nonceMới, errMã := crypto.EncryptKey(rõ, mới)
			if errMã != nil {
				return fmt.Errorf("mã lại %s %s: %w", h.nhãn, h.id, errMã)
			}
			// Kiểm NGAY: bản mã mới phải giải lại đúng bản rõ cũ.
			lại, errLại := crypto.DecryptKey(cipherMới, nonceMới, mới)
			if errLại != nil {
				return fmt.Errorf("bản mã mới của %s %s không giải lại được: %w", h.nhãn, h.id, errLại)
			}
			if lại != rõ {
				return fmt.Errorf("bản mã mới của %s %s giải ra khác bản rõ cũ", h.nhãn, h.id)
			}
			res, errUp := tx.Exec(
				`UPDATE `+h.bảng+` SET key_cipher = ?, key_nonce = ?, updated_at = ? WHERE id = ?`,
				cipherMới, nonceMới, store.Now(), h.id)
			if errUp != nil {
				return fmt.Errorf("ghi %s %s: %w", h.nhãn, h.id, errUp)
			}
			n, errRows := res.RowsAffected()
			if errRows != nil {
				return fmt.Errorf("đếm hàng đã ghi của %s %s: %w", h.nhãn, h.id, errRows)
			}
			if n != 1 {
				return fmt.Errorf("ghi %s %s đụng %d hàng, muốn 1", h.nhãn, h.id, n)
			}
			đổi++
		}
		return nil
	})
	if errTx != nil {
		return errTx
	}
	fmt.Printf("đã chuyển %d bản mã sang khoá mới\n", đổi)
	fmt.Println("BƯỚC KẾ: đặt khoá mới vào encryption_key của config.yaml rồi khởi động lại dịch vụ")
	return nil
}
