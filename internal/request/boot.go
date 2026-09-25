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

// CloseOrphans đóng những request còn treo từ lần chạy trước.
//
// Đây là NGOẠI LỆ DUY NHẤT của luật không có vòng dọn, và nó hẹp có chủ đích:
// chạy đúng một lần lúc khởi động, chỉ đụng những hàng mà tiến trình cũ chết
// giữa chừng để lại, và không bao giờ chạy lại. Bộ gom số liệu của chúng nằm
// trong bộ nhớ của tiến trình đã chết, nên phần đã phục vụ không dựng lại
// được: chúng được hoàn nguyên phần giữ chỗ và nói rõ lý do, rồi chiều vào của
// lượt gọi đã xử lý (nếu có) được chốt riêng, xem consumeLinked.
//
// Bản trước có hai vòng quét chạy suốt vòng đời tiến trình, một trong hai nằm
// trên đường đọc màn hình tổng quan và chạy ba giây một lần. Chúng tranh chấp
// với cửa chốt tiền và hoàn 766 trên 1.802 phần giữ chỗ ngay trước khi cửa
// chốt kịp trừ.
func (e *Engine) CloseOrphans() (int, error) {
	rows, err := e.DB.SQL().Query(`
		SELECT request_id, key_id, user_id, model_resolved
		  FROM requests WHERE finalized_at IS NULL AND kind = 'chat'`)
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
	closed := 0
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
		// Bộ gom số liệu đã chết cùng tiến trình cũ, nhưng lượt gọi mà máy chủ
		// đã báo thì nằm trong cơ sở dữ liệu: nếu nhà cung cấp đã xử lý nó thì
		// chiều vào vẫn được chốt. Đo lúc thêm: 6 trên 214 request đóng lúc
		// khởi động có lượt gọi thành công mà host khai token.
		e.consumeLinked(o.id, ByBoot)
	}
	return closed, nil
}
