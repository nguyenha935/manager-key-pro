package store

import (
	"path/filepath"
	"testing"
)

// Đua thứ tự hook trên CHIỀU CACHE: plugin cứu cache từ thân phản hồi TRƯỚC, usage
// của host mang ĐÚNG lượng cache đó về SAU. Không có marker trừ thì AttachUsage
// cộng dồn số host lên số cứu -> cache GẤP ĐÔI.
//
// Đo trên DB thật: 1.761 hàng có request_logs.cache gấp đôi usage_records.cache của
// chính nó (9545ef45: cache_read 19.958 = 2×9.979, cache_creation 75.384 = 2×37.692).
// Gốc là bất đối xứng giữa ba loại token: input có CỘT RIÊNG, output có MARKER
// recovered_output_tokens + vế trừ ở AttachUsage, còn cache ghi thẳng vào cột chung
// mà KHÔNG marker. Test này giữ chỗ bịt: thêm recovered_cache_*_tokens làm marker và
// trừ đúng một lần, y khuôn output.
func TestLateHostUsageSupersedesRecoveredCache(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "dupcache.db"))
	seedKeyForLog(t, db, "k_dc", "u_dc")

	const reqID = "req-dup-cache"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES (?, 'k_dc', 'standard', 'succeeded', 1)`, reqID); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}

	// Plugin cứu cache từ thân (hình dạng Anthropic: cache tách rời input).
	// Con số đúng hàng 9545ef45 đo được trên hệ thật.
	if _, errSave := db.RequestLogs().SaveRecoveredInput(RecoveredInput{
		RequestID: reqID, CacheSeparate: true,
		InputTokens: 47, CacheReadTokens: 9979, CacheCreationTokens: 37692,
	}); errSave != nil {
		t.Fatalf("save recovered: %v", errSave)
	}
	var crBefore, ccBefore, mcr, mcc int64
	if errRow := db.SQL().QueryRow(`SELECT cache_read_tokens, cache_creation_tokens,
		    COALESCE(recovered_cache_read_tokens,0), COALESCE(recovered_cache_creation_tokens,0)
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&crBefore, &ccBefore, &mcr, &mcc); errRow != nil {
		t.Fatalf("read after recover: %v", errRow)
	}
	// Sau cứu: cột chung = marker = đúng phần cứu (chưa có số host).
	if crBefore != 9979 || ccBefore != 37692 || mcr != 9979 || mcc != 37692 {
		t.Fatalf("chuẩn bị sai: cache_read=%d cache_creation=%d marker=(%d,%d)",
			crBefore, ccBefore, mcr, mcc)
	}

	// Usage của host về SAU, mang ĐÚNG lượng cache đó qua đường khác.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID,
		TotalTokens: 47678, InputTokens: 47, OutputTokens: 0,
		CacheReadTokens: 9979, CacheCreationTokens: 37692,
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}

	var cr, cc, mcrAfter, mccAfter int64
	if errRow := db.SQL().QueryRow(`SELECT cache_read_tokens, cache_creation_tokens,
		    COALESCE(recovered_cache_read_tokens,0), COALESCE(recovered_cache_creation_tokens,0)
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&cr, &cc, &mcrAfter, &mccAfter); errRow != nil {
		t.Fatalf("read final: %v", errRow)
	}
	// SỐ host thắng, phần cứu bị trừ ĐÚNG MỘT LẦN -> cache KHÔNG gấp đôi.
	if cr != 9979 {
		t.Errorf("cache_read_tokens = %d, muốn 9979 (bản cũ ra 19958 = gấp đôi)", cr)
	}
	if cc != 37692 {
		t.Errorf("cache_creation_tokens = %d, muốn 37692 (bản cũ ra 75384 = gấp đôi)", cc)
	}
	// Marker phải về 0 sau lần trừ đầu, để host publish model thứ hai
	// (PublishAdditionalModel) cộng dồn hợp lệ mà không bị trừ oan.
	if mcrAfter != 0 || mccAfter != 0 {
		t.Errorf("marker cache phải về 0 khi host đã khai, còn (%d,%d)", mcrAfter, mccAfter)
	}
}

// REQUEST CÓ CACHE_CONTROL: cửa gác request_bytes phải THA số input host khai.
//
// Đo trên hệ thật 2026-09-12: Claude Code gửi trọn ~140KB (CLAUDE.md + tool schema)
// để CACHE, host chỉ khai phần CHƯA cache (795 token). request_bytes gồm cả phần đã
// cache nên 140.289/795 = 176 > ngưỡng 40 — cửa gác hostInputSQL zero-hoá 795 token
// THẬT, làm cột In hiện 0 và thu thiếu input. Cờ request_had_cache_control tắt cửa
// gác cho hàng này. 14 hàng succeeded sau deploy rơi đúng ca này.
func TestCacheControlRowKeepsHostInput(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "cachectl.db"))
	seedKeyForLog(t, db, "k_cc2", "u_cc2")

	const reqID = "req-cache-control"
	// Mở hàng với request_had_cache_control = 1 và request_bytes lớn (thân đã cache).
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, request_bytes, request_had_cache_control, created_at)
		VALUES (?, 'k_cc2', 'standard', 'succeeded', 140289, 1, 1)`, reqID); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}

	// Host khai phần chưa cache: 795 in / 8 out. Tỉ lệ 140289/795 = 176 > 40.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, TotalTokens: 803, InputTokens: 795, OutputTokens: 8,
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}

	var in, out, total int64
	if errRow := db.SQL().QueryRow(`SELECT input_tokens, output_tokens, total_tokens
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&in, &out, &total); errRow != nil {
		t.Fatalf("read final: %v", errRow)
	}
	// Cửa gác bị tha -> giữ đúng 795 token host khai, không zero-hoá.
	if in != 795 {
		t.Errorf("input_tokens = %d, muốn 795 — cửa gác request_bytes zero-hoá số host"+
			" của request cache_control (cột In hiện 0 trên dashboard)", in)
	}
	if out != 8 {
		t.Errorf("output_tokens = %d, muốn 8", out)
	}
	if total != 803 {
		t.Errorf("total_tokens = %d, muốn 803", total)
	}
}

// ĐỐI CHỨNG: KHÔNG có cache_control thì cửa gác vẫn zero-hoá số trượt thước như cũ.
// Cùng bộ số 795/140289 nhưng request_had_cache_control = 0 (nhóm hermesgate khai
// láo không có prompt caching) -> input bị loại, chỉ giữ phần ra.
func TestNoCacheControlStillZeroesImplausibleInput(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "nocachectl.db"))
	seedKeyForLog(t, db, "k_ncc", "u_ncc")

	const reqID = "req-no-cache-control"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, request_bytes, request_had_cache_control, created_at)
		VALUES (?, 'k_ncc', 'standard', 'succeeded', 140289, 0, 1)`, reqID); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, TotalTokens: 803, InputTokens: 795, OutputTokens: 8,
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}
	var in, out, total int64
	if errRow := db.SQL().QueryRow(`SELECT input_tokens, output_tokens, total_tokens
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&in, &out, &total); errRow != nil {
		t.Fatalf("read final: %v", errRow)
	}
	// Không cache_control -> cửa gác chạy: input trượt thước bị loại, chỉ giữ ra.
	if in != 0 {
		t.Errorf("input_tokens = %d, muốn 0 — không cache_control mà cửa gác không loại"+
			" số trượt thước (nhóm hermesgate lọt lưới)", in)
	}
	if out != 8 {
		t.Errorf("output_tokens = %d, muốn 8", out)
	}
	if total != 8 {
		t.Errorf("total_tokens = %d, muốn 8 (chỉ phần ra sau khi loại input)", total)
	}
}

// Host KHÔNG khai cache (hoặc khai bị thước request_bytes loại): GIỮ nguyên số cứu,
// không trừ. Cùng chiều với output — vế trừ chỉ chạy khi host thật sự có số.
func TestRecoveredCacheKeptWhenHostSilent(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "keepcache.db"))
	seedKeyForLog(t, db, "k_kc", "u_kc")

	const reqID = "req-keep-cache"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES (?, 'k_kc', 'standard', 'succeeded', 1)`, reqID); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	if _, errSave := db.RequestLogs().SaveRecoveredInput(RecoveredInput{
		RequestID: reqID, CacheSeparate: true,
		InputTokens: 10, CacheReadTokens: 5000, CacheCreationTokens: 2000,
	}); errSave != nil {
		t.Fatalf("save recovered: %v", errSave)
	}
	// Host chỉ khai input/output, KHÔNG cache.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, TotalTokens: 60, InputTokens: 10, OutputTokens: 50,
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}
	var cr, cc, mcr, mcc int64
	if errRow := db.SQL().QueryRow(`SELECT cache_read_tokens, cache_creation_tokens,
		    COALESCE(recovered_cache_read_tokens,0), COALESCE(recovered_cache_creation_tokens,0)
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&cr, &cc, &mcr, &mcc); errRow != nil {
		t.Fatalf("read final: %v", errRow)
	}
	// Host im lặng về cache -> giữ số cứu, marker còn nguyên chờ lần host khai thật.
	if cr != 5000 || cc != 2000 {
		t.Errorf("cache cứu bị mất khi host im lặng: read=%d creation=%d, muốn 5000/2000", cr, cc)
	}
	if mcr != 5000 || mcc != 2000 {
		t.Errorf("marker phải giữ khi host chưa khai cache, còn (%d,%d)", mcr, mcc)
	}
}
