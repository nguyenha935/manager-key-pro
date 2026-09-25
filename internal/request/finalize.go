package request

import (
	"database/sql"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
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

	ratio := tokens.RatioFor(f.SourceFormat, f.ModelResolved)
	result := tokens.Reconcile(tokens.ReconcileInput{
		Usage:           f.Usage,
		ServedChars:     f.ServedChars,
		RequestChars:    f.RequestChars,
		RequestBytes:    f.RequestBytes,
		HasCacheControl: f.HasCacheControl,
		ImageTokens:     f.ImageTokens,
		SourceFormat:    f.SourceFormat,
		Provider:        f.Provider,
		// Tỷ lệ quy đổi ĐO ĐƯỢC từ dữ liệu của chính hệ, không còn là một hằng
		// 4,0 chung cho mọi model và mọi ngôn ngữ. Đọc từ bộ nhớ chứ không hỏi
		// cơ sở dữ liệu: đây là đường nóng của một request thật.
		Ratio: ratio,
	})
	verdict := outcome.Decide(outcome.Input{
		Host:          in.Host,
		HTTPStatus:    in.HTTPStatus,
		HostError:     in.HostError,
		PluginRefusal: f.SchedulerRefusal,
		RealOutput:    result.RealOutput,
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

	// HỆ SỐ GIÁ TÍNH LẠI Ở ĐÂY, không dùng con số của cổng vào.
	//
	// Ba phạm vi hệ số nhân chồng lên nhau: nhà cung cấp và credential là giá
	// vốn, key là hợp đồng với khách. Cổng vào chỉ biết được mã key, vì lúc ấy
	// máy chủ chưa chọn credential nào. Dùng lại con số của cổng vào là lặng lẽ
	// vứt hai tầng giá vốn đi.
	//
	// Đo trên production ngày 15/09: một hệ số nhà cung cấp đặt bằng 100 mà cả
	// 1.571 dòng chốt vẫn ghi hệ số 1, kể cả hai lượt đi qua đúng nhà cung cấp
	// đó sau khi hệ số đã đặt.
	//
	// Tính TRƯỚC khi mở giao dịch: hàm này đọc qua kết nối chung, và đọc bằng
	// một kết nối khác trong lúc giao dịch ghi đang giữ khoá là đúng cách chuốc
	// lấy SQLITE_BUSY.
	multiplier := pricing.EffectiveMultiplier(e.DB, f.Provider, f.SelectedAuthID, f.KeyID)
	// Ảnh chụp đơn giá phải mang chính hệ số vừa dùng để tính tiền, nếu không
	// hàng chốt không dựng lại được phép tính của chính nó.
	snapshot := pricing.Snapshot(f.Price, multiplier, pricing.TokenRatio{
		Input: ratio.Input, Output: ratio.Output, Source: ratio.Source,
	})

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
			TokenNote:        result.Note,
			ServedChars:      f.ServedChars,
			Price:            f.Price,
			Multiplier:       multiplier,
			RateSnapshot:     snapshot,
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

	// REQUEST VỪA CHỐT ĐI NHẬN LƯỢT GỌI CỦA CHÍNH NÓ.
	//
	// Chạy SAU giao dịch chứ không trong nó: phép đối chiếu đọc dòng đã chốt,
	// và đọc bằng một kết nối khác trong lúc giao dịch ghi còn giữ khoá là đúng
	// cách chuốc lấy SQLITE_BUSY.
	e.claimOrphanAttempt(f.RequestID, f.KeyID, f.SelectedAuthID, at)

	// Request vừa hoàn nguyên mà đã có lượt gọi nhà cung cấp xử lý: chốt chiều
	// vào của lượt ấy. Xem settleConsumed.
	if kind == money.KindReleased {
		e.consumeLinked(f.RequestID, in.By)
	}

	// DỌN GÓI ĐANG CHỜ XOÁ, cũng sau giao dịch và cùng một lý do.
	//
	// Lượt chốt vừa rồi có thể đã làm cạn dòng cuối của một gói admin đã xoá,
	// và đây là chỗ biết điều đó vừa xảy ra. Lỗi CHỈ vào log: đây là việc dọn
	// nhà, không được phép làm hỏng một lượt đã chốt xong. Vòng định kỳ trong
	// core là lưới đỡ, và nó cũng là thứ bắt ca dòng cạn trên đường usage —
	// đường ấy không đi qua đây.
	if err := plans.SweepPurgedForKey(e.DB, f.KeyID); err != nil {
		logf("quét gói chờ xoá của key %s: %v", f.KeyID, err)
	}

	f.Finalized = true
	e.forget(f.RequestID)
}
