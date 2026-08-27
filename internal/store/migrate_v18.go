package store

import (
	"fmt"
	"log"
)

// migrateV18 upgrades schema v17 -> v18 (2026-08-27).
//
// GỐC LỖI Q49: host CPA không gửi request_id trong usage.handle
// (cliproxyapi-src/sdk/pluginapi/types.go:1317 — UsageRecord không có field đó,
// coreusage.Record cũng không). Plugin phải ghép usage ↔ attempt theo
// (key_id, upstream_account) rồi lấy "oldest unclaimed". Khi nhiều request cùng
// key và cùng credential chạy song song — đo được 16 request chồng nhau trên một
// credential — usage của request B rơi vào attempt của request A.
//
// Đo trên DB thật trước khi sửa: 3.872 / 9.216 cặp usage ↔ attempt gán SAI;
// 670 triệu token (50%) và 4.018 credit (48%) nằm ở hàng request sai chủ. Tổng
// tiền thu KHỚP giữa usage_records và request_logs (8.225 credit) nên tiền không
// bị thu hai lần — chỉ là gán sai người gánh, làm bảng log đọc như "một request
// bị tính tiền hai lần".
//
// v18 CHỈ THÊM CỘT. Việc dọn dữ liệu cũ nằm ở janitor, không nằm ở đây.
//
// BÀI HỌC ĐẮT: lần deploy Q49 đầu tiên đặt cả việc dọn vào migrate. Nó quét
// 9.700 usage record, mỗi record một truy vấn tìm chủ và một transaction gán
// lại, trên DB 160MB đang bị CPA tranh chấp. Boot chạy quá 4 phút mà CPA CHƯA MỞ
// CỔNG NÀO — Cloudflare trả 502 cho toàn bộ hệ thống, không chỉ plugin. Phải lùi
// cả .so lẫn DB.
//
// Nguyên tắc từ đây: boot là đường CHẶN CỬA. Chỉ được làm việc tức thì (ALTER
// TABLE, UPDATE có index). Mọi việc quét toàn bảng phải chạy sau khi cổng đã mở,
// theo lô, và dừng được giữa chừng.
func (d *DB) migrateV18() error {
	if errCols := d.migrateV18Columns(); errCols != nil {
		return errCols
	}
	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 18 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v18 stamp version: %w", errVersion)
	}
	log.Printf("[mkp] migrate v18: da them cot moc thoi gian; don du lieu cu chay o janitor")
	return nil
}

// migrateV18Columns thêm cột mang mốc thời gian per-attempt. Additive: bản .so cũ
// đọc DB v18 vẫn chạy vì nó bỏ qua cột lạ.
func (d *DB) migrateV18Columns() error {
	stmts := []string{
		// Mốc CPA MỞ lượt gọi (UsageRecord.RequestedAt). Claim mới ghi vào đây,
		// nên lần dọn sau không cần suy ngược từ latency nữa.
		`ALTER TABLE request_attempts ADD COLUMN usage_requested_at INTEGER`,
		// Cùng mốc, lưu bên usage_records để một hàng đã dọn không bị dọn lại
		// bằng số liệu suy đoán.
		`ALTER TABLE usage_records ADD COLUMN ref_requested_at INTEGER`,
	}
	for _, stmt := range stmts {
		if _, errExec := d.sql.Exec(stmt); errExec != nil && !isDuplicateColumn(errExec) {
			return fmt.Errorf("migrate v18 add column: %w", errExec)
		}
	}
	return nil
}
