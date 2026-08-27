package store

import (
	"fmt"
	"log"
	"strings"
)

// migrateV16 upgrades schema v15 -> v16 (2026-08-27). Chỉ SỬA NHÃN.
//
// Thân lỗi là TRANG HTML của gateway (Cloudflare/nginx trả 502 kèm cả trang):
// error_message hiện nguyên "<!DOCTYPE html>…" trong bảng log — vô nghĩa với
// người đọc. Từ bản này ErrorSummary bóc <title>, nên dữ liệu MỚI không còn
// như vậy; migrate này dọn 62 hàng cũ: đổi câu thành tiêu đề trang lỗi và gắn
// mã upstream_gateway_error (502 = gateway trước upstream lỗi, khác
// upstream_failing là upstream nhận rồi tự báo lỗi).
func (d *DB) migrateV16() error {
	rows, errQuery := d.sql.Query(`
		SELECT id, COALESCE(error_message,''), COALESCE(upstream_status,0)
		  FROM request_logs
		 WHERE error_message LIKE '<!DOCTYPE%' OR error_message LIKE '<html%'`)
	if errQuery != nil {
		return fmt.Errorf("migrate v16 list html bodies: %w", errQuery)
	}
	type fix struct {
		id      int64
		summary string
		code    string
	}
	fixes := make([]fix, 0, 8)
	for rows.Next() {
		var id int64
		var body string
		var status int
		if errScan := rows.Scan(&id, &body, &status); errScan != nil {
			continue
		}
		summary := htmlTitleOf(body)
		if summary == "" {
			summary = "upstream trả về trang lỗi HTML"
		}
		code := "upstream_failing"
		low := strings.ToLower(summary)
		switch {
		case status == 502, strings.Contains(low, "bad gateway"):
			code = "upstream_gateway_error"
		case status == 504, strings.Contains(low, "gateway time-out"), strings.Contains(low, "gateway timeout"):
			code = "upstream_timeout"
		case status == 503, strings.Contains(low, "unavailable"):
			code = "upstream_overloaded"
		}
		fixes = append(fixes, fix{id: id, summary: summary, code: code})
	}
	_ = rows.Close()

	for _, f := range fixes {
		if _, errExec := d.sql.Exec(
			`UPDATE request_logs SET error_message = ?, error_code = ? WHERE id = ?`,
			f.summary, f.code, f.id); errExec != nil {
			return fmt.Errorf("migrate v16 rewrite row %d: %w", f.id, errExec)
		}
	}
	if len(fixes) > 0 {
		log.Printf("[mkp] migrate v16: doi %d than loi HTML tho thanh tieu de trang loi", len(fixes))
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 16 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v16 stamp version: %w", errVersion)
	}
	return nil
}

// htmlTitleOf bóc <title> của một trang HTML. Bản rút gọn dùng riêng cho
// migrate, để store không phải import internal/logging.
func htmlTitleOf(body string) string {
	low := strings.ToLower(body)
	start := strings.Index(low, "<title>")
	if start < 0 {
		return ""
	}
	start += len("<title>")
	end := strings.Index(low[start:], "</title>")
	if end < 0 {
		return ""
	}
	title := strings.Join(strings.Fields(body[start:start+end]), " ")
	if len(title) > 120 {
		title = title[:120] + "…"
	}
	return title
}
