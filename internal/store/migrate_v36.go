package store

import (
	"fmt"
	"log"
)

// migrateV36 nâng schema v35 -> v36 (2026-09-11).
//
// THÊM HAI CỘT, không sửa dữ liệu: recovered_cache_read_tokens và
// recovered_cache_creation_tokens — phần CACHE plugin đọc lại được từ thân phản
// hồi, mô phỏng đúng khuôn recovered_output_tokens của v22.
//
// VÌ SAO PHẢI CỘT RIÊNG, đo trên hệ thật: 1.761 hàng có request_logs.cache GẤP
// ĐÔI usage_records.cache của chính nó (9545ef45: cache_read 19.958 = 2×9.979,
// cache_creation 75.384 = 2×37.692). Gốc là một bất đối xứng giữa ba loại token
// khi usage của host về SAU lúc plugin đã cứu:
//
//	input  -> cứu ghi vào CỘT RIÊNG recovered_input_tokens; AttachUsage cộng host
//	          vào input_tokens nên không đụng phần cứu -> sạch.
//	output -> cứu ghi vào cột chung output_tokens KÈM marker recovered_output_tokens;
//	          AttachUsage `+host -recovered_output` -> sạch.
//	cache  -> cứu ghi THẲNG vào cột chung cache_read_tokens/cache_creation_tokens
//	          (SaveRecoveredInput) mà KHÔNG có marker; AttachUsage lại CỘNG DỒN số
//	          host (`cache_read = request_logs.cache_read + host`) -> GẤP ĐÔI.
//
// Total_tokens không sai (nó đã trừ recovered_input, mà recovered_input gộp cache
// theo quy ước subset) — chỉ hai CỘT THÀNH PHẦN cache gấp đôi. Mà chính hai cột đó
// là thứ recoveredShape nộp vào cửa kết toán, và là thứ Classify so `cache > input`
// để quyết định quy ước. Số gấp đôi ở đó vừa làm hiển thị sai vừa (từ bản sửa
// usageshape.go) làm cửa thu vượt.
//
// Marker này là vế trừ còn thiếu, cùng khuôn output: SaveRecoveredInput ghi cache
// vào cột chung (để hiển thị ngay khi host im lặng) VÀ vào marker; AttachUsage cộng
// số host rồi trừ marker đúng một lần.
//
// KHÔNG BACKFILL hàng cũ: settlement của chúng đã chốt, và theo luật vận hành hiện
// tại không re-charge hàng lịch sử. Cột mới mặc định 0 nên hàng cũ giữ nguyên con
// số đang có; chỉ request MỚI sau deploy đi qua đường sạch.
//
// CHI PHÍ BOOT: hai ALTER TABLE ADD COLUMN là O(1) (chỉ ghi lại lược đồ, không chép
// bảng). Đúng luật Q49b: không quét/UPDATE toàn bảng ở boot.
func (d *DB) migrateV36() error {
	hasRead, errRead := d.columnExists("request_logs", "recovered_cache_read_tokens")
	if errRead != nil {
		return fmt.Errorf("migrate v36 check recovered_cache_read_tokens: %w", errRead)
	}
	if !hasRead {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_logs ADD COLUMN recovered_cache_read_tokens INTEGER NOT NULL DEFAULT 0`,
		); errAdd != nil {
			return fmt.Errorf("migrate v36 add recovered_cache_read_tokens: %w", errAdd)
		}
		log.Printf("[mkp] migrate v36: them cot recovered_cache_read_tokens")
	}
	hasCreation, errCreation := d.columnExists("request_logs", "recovered_cache_creation_tokens")
	if errCreation != nil {
		return fmt.Errorf("migrate v36 check recovered_cache_creation_tokens: %w", errCreation)
	}
	if !hasCreation {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_logs ADD COLUMN recovered_cache_creation_tokens INTEGER NOT NULL DEFAULT 0`,
		); errAdd != nil {
			return fmt.Errorf("migrate v36 add recovered_cache_creation_tokens: %w", errAdd)
		}
		log.Printf("[mkp] migrate v36: them cot recovered_cache_creation_tokens")
	}
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 36 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("v36 stamp version: %w", errStamp)
	}
	return nil
}
