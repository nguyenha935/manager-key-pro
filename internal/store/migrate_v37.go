package store

import (
	"fmt"
	"log"
)

// migrateV37 nâng schema v36 -> v37 (2026-09-12).
//
// THÊM MỘT CỘT: request_had_cache_control — request này có dùng prompt caching
// (Anthropic cache_control) hay không, đọc từ THÂN REQUEST ở intercept_before.
//
// VÌ SAO CẦN, đo trên hệ thật 2026-09-12: 14 hàng succeeded SAU deploy có
// request_logs.input_tokens = 0 VÀ request_settlements.uncached_input = 0 trong
// khi host khai đúng token vào (usage_records: 527416d2 in=795 billed=1) và thân
// phản hồi cũng khai "input_tokens":795. Vừa hiện "0 in" trên màn hình, vừa THU
// THIẾU phần input.
//
// Gốc: cửa gác request_bytes (store.InputTokensPlausible, ngưỡng 40 byte/token)
// ZERO-HOÁ số host khai vì 140.289 byte / 795 token = 176 > 40. Nhưng đây là
// request cache_control: Claude Code gửi TRỌN ~140KB (CLAUDE.md + tool schema) để
// CACHE, còn 795 chỉ là phần CHƯA cache. request_bytes đo cả phần đã cache nên nó
// KHÔNG còn là thước hợp lệ cho uncached input — tỉ lệ byte/token vô nghĩa.
//
// Cửa gác ra đời để bắt nhóm khai giả (hermesgate: 20 token cho 500.312 byte, tỉ
// lệ 25.315). Nhóm cache thật nằm ở 160–180, rơi vào đúng dải bị nghi giả và
// KHÔNG tách được bằng tỉ lệ. Tín hiệu tin cậy duy nhất là "request có
// cache_control hay không", và nó nằm ở THÂN REQUEST của CLIENT — nguồn upstream
// (nơi có thể khai giả) không chạm được, nên an toàn khỏi gian lận.
//
// KHÔNG BACKFILL hàng cũ: theo luật vận hành hiện tại không re-charge hàng lịch
// sử. Cột mới mặc định 0; chỉ request MỚI sau deploy đi qua đường sạch.
//
// CHI PHÍ BOOT: một ALTER TABLE ADD COLUMN là O(1) (chỉ ghi lại lược đồ, không
// chép bảng). Đúng luật Q49b: không quét/UPDATE toàn bảng ở boot.
func (d *DB) migrateV37() error {
	has, errCheck := d.columnExists("request_logs", "request_had_cache_control")
	if errCheck != nil {
		return fmt.Errorf("migrate v37 check request_had_cache_control: %w", errCheck)
	}
	if !has {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_logs ADD COLUMN request_had_cache_control INTEGER NOT NULL DEFAULT 0`,
		); errAdd != nil {
			return fmt.Errorf("migrate v37 add request_had_cache_control: %w", errAdd)
		}
		log.Printf("[mkp] migrate v37: them cot request_had_cache_control")
	}
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 37 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("v37 stamp version: %w", errStamp)
	}
	return nil
}
