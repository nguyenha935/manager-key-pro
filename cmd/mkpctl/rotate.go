package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// rotateSecret mã lại bản mã của MỌI key khách từ khoá cũ sang khoá mới.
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

	type hàng struct {
		id     string
		cipher []byte
		nonce  []byte
	}
	var đọc []hàng
	rows, errQuery := db.SQL().Query(`SELECT id, key_cipher, key_nonce FROM keys ORDER BY id`)
	if errQuery != nil {
		return fmt.Errorf("đọc bảng key: %w", errQuery)
	}
	for rows.Next() {
		var h hàng
		if errScan := rows.Scan(&h.id, &h.cipher, &h.nonce); errScan != nil {
			_ = rows.Close()
			return fmt.Errorf("đọc hàng key: %w", errScan)
		}
		đọc = append(đọc, h)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return fmt.Errorf("duyệt bảng key: %w", errRows)
	}
	if errClose := rows.Close(); errClose != nil {
		return fmt.Errorf("đóng con trỏ: %w", errClose)
	}
	fmt.Printf("đọc %d key\n", len(đọc))

	// Giải TRƯỚC toàn bộ, ngoài giao dịch: một hàng không giải được là dừng
	// ngay, chưa ghi gì cả.
	bảnRõ := make(map[string]string, len(đọc))
	for _, h := range đọc {
		rõ, errGiải := crypto.DecryptKey(h.cipher, h.nonce, cũ)
		if errGiải != nil {
			return fmt.Errorf("khoá cũ không giải được key %s: %w", h.id, errGiải)
		}
		bảnRõ[h.id] = rõ
	}
	fmt.Printf("khoá cũ giải được cả %d key\n", len(bảnRõ))
	if *dryRun {
		fmt.Println("dry-run: không ghi gì")
		return nil
	}

	đổi := 0
	errTx := db.Tx(func(tx *sql.Tx) error {
		for _, h := range đọc {
			cipherMới, nonceMới, errMã := crypto.EncryptKey(bảnRõ[h.id], mới)
			if errMã != nil {
				return fmt.Errorf("mã lại key %s: %w", h.id, errMã)
			}
			// Kiểm NGAY: bản mã mới phải giải lại đúng bản rõ cũ.
			lại, errLại := crypto.DecryptKey(cipherMới, nonceMới, mới)
			if errLại != nil {
				return fmt.Errorf("bản mã mới của key %s không giải lại được: %w", h.id, errLại)
			}
			if lại != bảnRõ[h.id] {
				return fmt.Errorf("bản mã mới của key %s giải ra khác bản rõ cũ", h.id)
			}
			res, errUp := tx.Exec(
				`UPDATE keys SET key_cipher = ?, key_nonce = ?, updated_at = ? WHERE id = ?`,
				cipherMới, nonceMới, store.Now(), h.id)
			if errUp != nil {
				return fmt.Errorf("ghi key %s: %w", h.id, errUp)
			}
			n, errRows := res.RowsAffected()
			if errRows != nil {
				return fmt.Errorf("đếm hàng đã ghi của key %s: %w", h.id, errRows)
			}
			if n != 1 {
				return fmt.Errorf("ghi key %s đụng %d hàng, muốn 1", h.id, n)
			}
			đổi++
		}
		return nil
	})
	if errTx != nil {
		return errTx
	}
	fmt.Printf("đã chuyển %d key sang khoá mới\n", đổi)
	fmt.Println("BƯỚC KẾ: đặt khoá mới vào encryption_key của config.yaml rồi khởi động lại dịch vụ")
	return nil
}
