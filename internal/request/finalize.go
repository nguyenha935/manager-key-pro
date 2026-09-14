package request

import (
	"database/sql"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// finalInput là bằng chứng có được tại thời điểm chốt.
type finalInput struct {
	By         string
	Host       outcome.HostOutcome
	HTTPStatus int
	HostError  string
	Body       string
}

// finalize là hàm DUY NHẤT chốt một request, và là hàm duy nhất được phép gọi
// tới cửa tính tiền.
//
// Ba đường tới đây: khung kết thúc của luồng, thân phản hồi đầy đủ, và lượt kết
// thúc máy chủ báo. Đường nào tới trước thì chốt. Hai đường sau thấy cờ đã chốt
// và lui ngay; nếu vì tranh chấp mà cả hai cùng vào tới cửa tính tiền thì khoá
// chính của bảng chốt tiền chặn đường thứ hai lại.
//
// Mọi thứ nằm trong MỘT giao dịch: dòng chốt tiền, phần giữ chỗ, sổ hạn mức, sổ
// ví, và hàng trạng thái request. Nửa vời ở đây là sai số vĩnh viễn.
func (e *Engine) finalize(f *flow, in finalInput) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Finalized {
		return
	}

	result := tokens.Reconcile(tokens.ReconcileInput{
		Usage:           f.Usage,
		ServedChars:     f.ServedChars,
		RequestChars:    f.RequestChars,
		RequestBytes:    f.RequestBytes,
		HasCacheControl: f.HasCacheControl,
		SourceFormat:    f.SourceFormat,
	})
	verdict := outcome.Decide(outcome.Input{
		Host:       in.Host,
		HTTPStatus: in.HTTPStatus,
		HostError:  in.HostError,
		RealOutput: result.RealOutput,
	})

	// Ba loại dòng chốt, và chúng nói đúng ba chuyện khác nhau:
	//   served      đã phục vụ và thành công
	//   interrupted đã trả chữ cho người dùng rồi mới đứt, VẪN tính tiền
	//   released    chưa trả được chữ nào, hoàn nguyên phần giữ chỗ
	kind := money.KindReleased
	if result.RealOutput {
		kind = money.KindServed
		if verdict.Outcome != outcome.OK {
			kind = money.KindInterrupted
		}
	}

	at := store.Now()
	err := e.DB.Tx(func(tx *sql.Tx) error {
		if _, errSettle := money.Settle(tx, e.Ledger, money.SettleInput{
			RequestID:        f.RequestID,
			AttemptKey:       money.AttemptKeyServed,
			Kind:             kind,
			KeyID:            f.KeyID,
			UserID:           f.UserID,
			Model:            f.ModelResolved,
			AuthID:           f.SelectedAuthID,
			Provider:         f.Provider,
			Shape:            result.Shape,
			TokenSource:      string(result.Source),
			ServedChars:      f.ServedChars,
			Price:            f.Price,
			Multiplier:       f.Multiplier,
			RateSnapshot:     f.RateSnapshot,
			OverflowToWallet: f.OverflowToWallet,
			SettledBy:        in.By,
			At:               at,
		}); errSettle != nil {
			return errSettle
		}

		// finalized_at đặt ĐÚNG BẰNG settled_at: hai con số này lệch nhau là
		// dấu hiệu tiền chốt sau khi log đã hiện, thứ bản trước làm suốt.
		if errStamp := stampTx(tx, f.RequestID, stampInput{
			Outcome: verdict.Outcome, Code: verdict.Code, Detail: verdict.Detail,
			HTTPStatus: in.HTTPStatus, By: in.By, At: at,
			AuthID: f.SelectedAuthID, AuthLabel: f.AuthLabel,
			AuthBaseURL: f.AuthBaseURL, AuthProvider: f.Provider,
			FirstChunk: f.FirstChunkAt,
		}); errStamp != nil {
			return errStamp
		}

		if f.LogMode == "full" {
			body := in.Body
			if body == "" {
				body = string(f.ResponseBuf)
			}
			if body != "" {
				if _, errBody := tx.Exec(
					`UPDATE request_bodies SET response_excerpt = ? WHERE request_id = ?`,
					cap32(body), f.RequestID); errBody != nil {
					return fmt.Errorf("ghi bản chụp phản hồi: %w", errBody)
				}
			}
		}

		// Dọn bản chụp quá hạn, mỗi lần một ít. Rải đều theo lưu lượng thay vì
		// một vòng quét riêng: không có luồng nền nào, và chi phí mỗi request
		// có trần cứng.
		if _, errPurge := tx.Exec(`
			DELETE FROM request_bodies WHERE request_id IN (
				SELECT request_id FROM request_bodies WHERE purge_after < ? LIMIT 50)`,
			at); errPurge != nil {
			return fmt.Errorf("dọn bản chụp quá hạn: %w", errPurge)
		}
		return nil
	})
	if err != nil {
		// Không đánh dấu đã chốt: để đường sau còn thử lại. Hàng còn treo sẽ
		// được đóng lúc khởi động lần sau nếu không đường nào thành công.
		logf("chốt request %s: %v", f.RequestID, err)
		return
	}

	f.Finalized = true
	e.forget(f.RequestID)
}
