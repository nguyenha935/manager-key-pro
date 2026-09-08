package store

import (
	"fmt"
	"log"
)

// v32 — MỘT CỬA KẾT TOÁN, THAY CHO NĂM LỚP VÁ.
//
// ── CÁI GÌ THAY CÁI GÌ ───────────────────────────────────────────────────────
//
// Trước bản này, tiền của một request đi qua HAI đường không biết nhau:
//
//	usage.handle     → billing.Charge         (số của host)
//	request.complete → chargeRecoveredRow     (số plugin tự đọc / tự đếm)
//
// Vì hai đường đó phải tự dò nhau, đã có năm lớp vá chồng lên: bảng
// charge_claims, ClaimForEstimate/ReleaseClaim, ReverseEstimatedCharge,
// EstimateAlreadyCharged, và cột usage_records.charged_units. Không lớp nào chữa
// được gốc — gốc là "hai đường".
//
// Bảng request_settlements là hình dạng thay thế: MỘT hàng cho mỗi request, mang
// số đã chốt kèm HẠNG của nguồn (estimated < body < host). Nguồn hạng cao hơn về
// sau thì THAY con số và chỉ dịch chuyển phần CHÊNH — không còn "thu rồi hoàn",
// nên không còn vế hoàn nào để chạy sai.
//
// ── VÌ SAO CẦN MỘT BẢNG RIÊNG, KHÔNG THÊM CỘT VÀO request_logs ───────────────
//
// request_logs.cost là số CỘNG DỒN theo thiết kế của AttachUsage
// (cost = cost + excluded.cost), vì một model execution có thể publish nhiều
// usage record. Cột cộng dồn không thể vừa là sổ cộng dồn vừa là mốc idempotent:
// đọc nó ra không biết "đã thu bao nhiêu lần" hay "nguồn nào đã chốt".
//
// Đo trên hệ thật vì sao mốc đó bắt buộc: 1.073 request mang CẢ HAI hàng usage
// (ref 'usage:%' và 'estimate:%'), tổng 835.998.984 micro. Mỗi hàng nhìn riêng
// đều hợp lệ, nên không có câu truy vấn nào trên usage_records phân biệt được
// "hai lượt gọi thật" với "hai đường cùng thu một lượt".
//
// ── HAI BẢNG, HAI VIỆC ──────────────────────────────────────────────────────
//
// request_settlements         : số CHỐT của một request (khoá: request_id)
// request_settlement_attempts : mốc từng LƯỢT GỌI đã kết toán (khoá: request_id+attempt_no)
//
// Bảng thứ hai tồn tại vì một request bị CPA retry có NHIỀU lượt upstream, mỗi
// lượt tiêu token thật và publish một usage record — tổng của chúng mới là tiền
// của request. Nhưng host cũng phát LẠI record cho lượt đã bỏ. Khoá
// (request_id, attempt_no) phân biệt "lượt thứ hai" với "phát lại lượt thứ nhất",
// việc mà cột cộng dồn không làm được.
//
// ── BẢNG CŨ KHÔNG BỊ XOÁ Ở ĐÂY ──────────────────────────────────────────────
//
// charge_claims và usage_records.charged_units vẫn còn sau migration này, và đó
// là chủ đích: 1.073 request đã có hàng đôi trong dữ liệu hiện tại, và quyết định
// xử lý chúng (hoàn / không hoàn) là của người vận hành, không phải của một
// migration. Migration chỉ dựng đường mới; dọn đường cũ là một bước riêng có
// backup.
func (d *DB) migrateV32() error {
	statements := []string{
		// request_id là KHOÁ CHÍNH — đó chính là vế phân xử "một request một hàng
		// chốt". Không phải index thường trên cột thường.
		`CREATE TABLE IF NOT EXISTS request_settlements (
			request_id          TEXT PRIMARY KEY,
			-- source_rank: 1=estimated, 2=body, 3=host. Số chứ không phải chuỗi, để
			-- phép so hạng ("nguồn này có cao hơn nguồn đã chốt không") là một phép
			-- so số trong SQL, không phải một bảng tra trong mã.
			source_rank         INTEGER NOT NULL,
			cost_micro          INTEGER NOT NULL DEFAULT 0,
			-- NĂM KHOẢN KHÔNG CHỒNG NHAU, đã qua cổng phân loại (billing.Shape).
			-- Lưu cả năm chứ không lưu lại 7 số thô: 7 số thô buộc mọi tầng đọc sau
			-- phải TỰ SUY quy ước cache một lần nữa, đúng cái lỗi mà cổng ra đời để
			-- xoá. Ở đây cache đã tách khỏi input, reasoning đã tách khỏi output.
			uncached_input      INTEGER NOT NULL DEFAULT 0,
			cache_read          INTEGER NOT NULL DEFAULT 0,
			cache_write         INTEGER NOT NULL DEFAULT 0,
			output_tokens       INTEGER NOT NULL DEFAULT 0,
			reasoning_tokens    INTEGER NOT NULL DEFAULT 0,
			-- unclassified: token CÓ THẬT mà không quy được về khoản nào. Cột riêng
			-- vì nó KHÔNG BAO GIỜ được tính tiền — gộp nó vào một khoản có giá là
			-- đoán, và đoán ở tầng tiền là trừ tiền thật của khách.
			unclassified        INTEGER NOT NULL DEFAULT 0,
			total_tokens        INTEGER NOT NULL DEFAULT 0,
			-- quality/convention: nhãn CHẤT LƯỢNG của bộ số, để trang chi tiết nói
			-- được "số này đo được" hay "số này chỉ phân loại được một phần".
			quality             TEXT NOT NULL DEFAULT '',
			convention          TEXT NOT NULL DEFAULT '',
			key_id              TEXT NOT NULL DEFAULT '',
			attempt_no          INTEGER NOT NULL DEFAULT 0,
			price_snapshot_json TEXT NOT NULL DEFAULT '',
			settled_at          INTEGER NOT NULL
		)`,
		// Dọn theo tuổi và tra theo key: hai đường đọc duy nhất ngoài khoá chính.
		`CREATE INDEX IF NOT EXISTS idx_request_settlements_time
			ON request_settlements(settled_at)`,
		`CREATE INDEX IF NOT EXISTS idx_request_settlements_key
			ON request_settlements(key_id, settled_at)`,
		// Mốc từng lượt gọi. Khoá GHÉP là vế chống phát lại; ON CONFLICT DO NOTHING
		// trên khoá này là chỗ duy nhất phân biệt lượt mới với bản phát lại.
		`CREATE TABLE IF NOT EXISTS request_settlement_attempts (
			request_id  TEXT NOT NULL,
			attempt_no  INTEGER NOT NULL,
			source_rank INTEGER NOT NULL,
			cost_micro  INTEGER NOT NULL DEFAULT 0,
			settled_at  INTEGER NOT NULL,
			PRIMARY KEY (request_id, attempt_no)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_request_settlement_attempts_time
			ON request_settlement_attempts(settled_at)`,
	}
	for _, statement := range statements {
		if _, errExec := d.sql.Exec(statement); errExec != nil {
			return fmt.Errorf("migrate v32 (%s): %w", statement, errExec)
		}
	}
	log.Printf("[mkp] migrate v32: bang request_settlements san sang")
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 32 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("migrate v32 stamp: %w", errStamp)
	}
	return nil
}
