package request

import (
	"database/sql"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// CloseOrphans đóng những request còn treo từ lần chạy trước: lượt chat, lượt
// embeddings, lượt Live, và lượt đếm token.
//
// Embeddings và Live đi chung đường hoàn nguyên với chat vì chúng cũng giữ chỗ
// ở cổng nhận. Bản trước chỉ quét 'chat', nên một lượt embeddings mà tiến trình
// chết giữa chừng thì treo mãi kèm phần giữ chỗ không ai hoàn; lượt Live sống
// lâu hơn nhiều (một lượt kéo dài tới khi nhà cung cấp báo xong), nên lỗ ấy
// phải bịt trước khi có nó.
//
// Đây là NGOẠI LỆ DUY NHẤT của luật không có vòng dọn, và nó hẹp có chủ đích:
// chạy đúng một lần lúc khởi động, chỉ đụng những hàng mà tiến trình cũ chết
// giữa chừng để lại, và không bao giờ chạy lại. Bộ gom số liệu của chúng nằm
// trong bộ nhớ của tiến trình đã chết, nên phần đã phục vụ không dựng lại
// được: chúng được hoàn nguyên phần giữ chỗ và nói rõ lý do.
//
// KHÔNG thu chiều vào của lượt gọi đã xử lý như request hoàn nguyên thường:
// request bị cắt vì tiến trình dừng là lỗi của hệ thống (Cậu chốt ngày
// 2026-09-25). Cùng luật với lượt chốt trong lúc tắt, xem restartCut.
//
// Bản trước có hai vòng quét chạy suốt vòng đời tiến trình, một trong hai nằm
// trên đường đọc màn hình tổng quan và chạy ba giây một lần. Chúng tranh chấp
// với cửa chốt tiền và hoàn 766 trên 1.802 phần giữ chỗ ngay trước khi cửa
// chốt kịp trừ.
func (e *Engine) CloseOrphans() (int, error) {
	rows, err := e.DB.SQL().Query(`
		SELECT request_id, key_id, user_id, model_resolved
		  FROM requests WHERE finalized_at IS NULL AND kind IN ('chat', 'embed', 'live', 'decide')`)
	if err != nil {
		return 0, fmt.Errorf("tìm request còn treo: %w", err)
	}
	type orphan struct{ id, keyID, userID, model string }
	var pending []orphan
	for rows.Next() {
		var o orphan
		if err := rows.Scan(&o.id, &o.keyID, &o.userID, &o.model); err != nil {
			rows.Close()
			return 0, fmt.Errorf("đọc request còn treo: %w", err)
		}
		pending = append(pending, o)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("duyệt request còn treo: %w", err)
	}
	rows.Close()

	at := store.Now()
	// Lượt đếm còn treo không có phần giữ chỗ hay tiền nào để hoàn: chỉ đóng
	// dấu. Lượt đếm chờ câu trả lời trong bộ nhớ, xem count.go, nên tiến trình
	// dừng giữa chừng cũng để lại chúng.
	res, err := e.DB.SQL().Exec(`
		UPDATE requests
		   SET finalized_at = ?, finalized_by = ?, outcome = ?, error_code = ?, error_detail = ?
		 WHERE finalized_at IS NULL AND kind = 'count'`,
		at, ByBoot, string(outcome.Failed), string(outcome.CodePluginRestarted),
		"tiến trình dừng khi lượt đếm đang chạy")
	if err != nil {
		return 0, fmt.Errorf("đóng lượt đếm còn treo: %w", err)
	}
	counts, _ := res.RowsAffected()
	closed := int(counts)
	for _, o := range pending {
		overflow := false
		if key, errKey := keys.ByID(e.DB, o.keyID); errKey == nil {
			overflow = key.OverflowToWallet
		}
		err := e.DB.Tx(func(tx *sql.Tx) error {
			if _, errSettle := money.Settle(tx, e.Ledger, money.SettleInput{
				RequestID: o.id, AttemptKey: money.AttemptKeyServed,
				Kind: money.KindReleased, KeyID: o.keyID, UserID: o.userID,
				Model: o.model, Price: pricing.Resolved{}, Multiplier: 1,
				// Nói rõ là KHÔNG CÓ số liệu, thay vì để cột trống.
				//
				// Cột khai NOT NULL DEFAULT '' nên chuỗi rỗng lọt qua lặng lẽ:
				// đo được 49 dòng mang nguồn token rỗng, ngoài cả ba giá trị đã
				// khai, và bộ lọc theo nguồn token trên màn hình log không bao
				// giờ tìm ra chúng.
				TokenSource:      string(tokens.SourceNone),
				TokenNote:        "tiến trình dừng khi request đang chạy, không có số liệu nào để chốt",
				OverflowToWallet: overflow, SettledBy: ByBoot, At: at,
			}); errSettle != nil {
				return errSettle
			}
			return stampTx(tx, o.id, stampInput{
				Outcome: outcome.Failed, Code: outcome.CodePluginRestarted,
				Detail: "tiến trình dừng khi request đang chạy",
				By:     ByBoot, At: at,
			})
		})
		if err != nil {
			logf("đóng request còn treo %s: %v", o.id, err)
			continue
		}
		closed++
	}
	return closed, nil
}
