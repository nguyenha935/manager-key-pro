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
// v18 làm năm việc, theo đúng thứ tự đó:
//  1. thêm cột mang mốc thời gian per-attempt (Claim mới ghi vào đây);
//  2. gán lại usage record về đúng attempt theo mốc bắt đầu;
//  3. dẫn xuất lại total_tokens của từng lượt từ các cột thành phần;
//  4. đồng bộ outcome của từng attempt theo token/status của chính nó;
//  5. tổng hợp lại token/tiền/trạng thái của từng request TỪ các attempt của nó.
//
// Thứ tự là bắt buộc: bước 3 đọc cột mà bước 2 vừa dồn, bước 4 đọc total mà
// bước 3 vừa dẫn xuất, bước 5 đọc outcome mà bước 4 vừa sửa.
func (d *DB) migrateV18() error {
	if errCols := d.migrateV18Columns(); errCols != nil {
		return errCols
	}
	moved, errFix := d.BackfillUsageAttribution()
	if errFix != nil {
		return fmt.Errorf("migrate v18 backfill attribution: %w", errFix)
	}
	if moved > 0 {
		log.Printf("[mkp] migrate v18: gan lai %d usage record ve dung request", moved)
	}
	// total_tokens phải được DẪN XUẤT lại từ các cột thành phần, không phải dồn
	// tay: CPA gửi total riêng nên nó và in/out/cache là hai nguồn số độc lập.
	// Dồn một bên mà quên bên kia là chỗ sinh ra "nhãn nói không có token mà cột
	// In/Out vẫn có số" (đo được 569 hàng).
	derived, errDer := d.DeriveAttemptTotals()
	if errDer != nil {
		return fmt.Errorf("migrate v18 derive totals: %w", errDer)
	}
	if derived > 0 {
		log.Printf("[mkp] migrate v18: dan xuat lai total_tokens cho %d luot goi", derived)
	}
	// Dồn token xong thì cột outcome của từng attempt phải đi theo: attempt vừa
	// nhận token không còn là 'failed', attempt vừa mất token không còn là
	// 'succeeded'. Bỏ bước này thì bảng log đọc mâu thuẫn với chính số liệu
	// của nó (đo được 826 attempt failed mang 210 triệu token).
	att, errAtt := d.ReconcileAttemptOutcomes()
	if errAtt != nil {
		return fmt.Errorf("migrate v18 reconcile attempts: %w", errAtt)
	}
	if att > 0 {
		log.Printf("[mkp] migrate v18: dong bo trang thai %d luot goi theo token thuc", att)
	}
	rows, errAgg := d.ReaggregateRequestLogs()
	if errAgg != nil {
		return fmt.Errorf("migrate v18 reaggregate: %w", errAgg)
	}
	if rows > 0 {
		log.Printf("[mkp] migrate v18: tong hop lai %d hang request tu attempt", rows)
	}
	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 18 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v18 stamp version: %w", errVersion)
	}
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
