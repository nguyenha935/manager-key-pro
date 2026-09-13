package billing

import (
	"database/sql"
	"errors"
	"fmt"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// CỬA KẾT TOÁN DUY NHẤT.
//
// ── VÌ SAO CÓ FILE NÀY ───────────────────────────────────────────────────────
//
// Trước đây một request có HAI đường tiền không biết nhau:
//
//	usage.handle     → billing.Charge         (số của host)
//	request.complete → chargeRecoveredRow     (số plugin tự đọc / tự đếm)
//
// Hai đường đó sinh ra năm lớp vá chồng nhau — charge_claims, ClaimForEstimate,
// ReverseEstimatedCharge, EstimateAlreadyCharged, cột charged_units riêng — và
// KHÔNG lớp nào chữa được gốc, vì gốc là "hai đường".
//
// Bằng chứng đo trên hệ thật:
//   - 1.073 request mang CẢ HAI hàng usage, tổng 835.998.984 micro.
//   - 2 ngày gần nhất: đường 'body' có 59 hàng, 56 hàng thất thu (cost=0 mà có
//     token). Vế gác `row.UsageSource != "body"` chặn đúng nhóm cần thu.
//
// ── VÌ SAO KHÔNG ĐẶT CỬA Ở request.complete ─────────────────────────────────
//
// Đây là chỗ bản trước sai, và sai vì đứng trên giả định thay vì đọc CPA source.
// Sự thật nằm ở sdk/api/handlers/handlers_stream.go:152 — trong cùng một defer,
// host gọi lifecycle.complete() TRƯỚC rồi mới streamUsage.Publish(). Mà Publish
// chỉ XẾP HÀNG (sdk/cliproxy/usage/manager.go:338 — append vào queue rồi
// cond.Signal), một goroutine khác mới dispatch.
//
// Nên trên đường stream, request.complete LUÔN về trước usage.handle — không
// phải một cuộc đua ngẫu nhiên mà là thứ tự nằm trong mã nguồn host, với độ trễ
// hàng đợi đo được tới 32 giây. Đặt cửa tiền ở complete là bảo đảm nó luôn chạy
// TRƯỚC khi số đo về, rồi phải hoàn lại — chính là đường sinh ra 1.073 hàng đôi.
//
// ── HÌNH DẠNG MỚI: MỘT HÀNG SETTLEMENT, MỘT NGƯỜI GỌI ───────────────────────
//
// Settle() là cửa duy nhất và giờ chỉ MỘT người gọi (settleRecoveredRow, sau
// request.complete). Nó giữ MỘT hàng settlement cho mỗi request, ghi số đã chốt
// kèm HẠNG của nguồn (estimated/body — nhãn chất lượng). usage.handle thôi quyết
// tiền, nên số host KHÔNG còn vào cửa và không còn nguồn hạng cao nào về sau để
// THAY con số.
//
// Đó là khác biệt cốt lõi với bản cũ: không có lúc nào ví khách bị trừ hai lần
// rồi chờ một vế hoàn chạy đúng để về lại. Không có vế hoàn nào để chạy sai.
type SettleSource int

const (
	// SourceEstimated: plugin tự đếm từ độ dài (~4 ký tự/token). Hạng thấp nhất.
	SourceEstimated SettleSource = 1
	// SourceBody: plugin đọc usage node THẬT từ thân phản hồi. Cao hơn tự đếm vì
	// đây là con số nhà cung cấp khai, không phải suy ra. Hạng cao nhất còn lại: sau
	// khi usage.handle thôi quyết tiền, số host KHÔNG còn vào cửa này (nó xuống vai
	// bằng chứng ở handleUsage), nên hạng 'host' đã được gỡ khỏi thang.
	SourceBody SettleSource = 2
)

func (s SettleSource) String() string {
	switch s {
	case SourceEstimated:
		return "estimated"
	case SourceBody:
		return "body"
	default:
		return ""
	}
}

// SettleRequest là một lần kết toán: bộ số đã qua CỔNG PHÂN LOẠI, kèm hạng nguồn.
type SettleRequest struct {
	RequestID string
	Source    SettleSource
	Shape     Shape
	// Record mang danh tính (key, provider, model, credential) để tầng giá và
	// tầng hạn mức làm việc. Detail của nó KHÔNG được đọc để tính tiền — Shape là
	// nguồn duy nhất cho việc đó.
	Record UsageRecord
	// AttemptNo > 0 khi người gọi đã biết lượt gọi. Đường tự đọc/tự đếm luôn để 0
	// (con số thuộc CẢ request, không thuộc một lượt gọi).
	AttemptNo int
}

// SettlementResult nói lần kết toán này đã làm gì.
type SettlementResult struct {
	Applied    bool  // có thay đổi con số hay không
	CostMicro  int64 // tiền CHỐT của request sau lần này
	DeltaMicro int64 // phần chênh đã trừ thêm (>0) hoặc hoàn lại (<0)
	// PaymentSource: nguồn tiền lần dịch chuyển này lấy ra (key_quota/wallet/"").
	// Cửa tự dịch chuyển tiền (delta != 0) lập được; một lần chốt lại không đổi số
	// trả "" và người gọi đọc payment_source từ ledger để dán source lên usage_records.
	PaymentSource string
}

// Settle là CỬA KẾT TOÁN DUY NHẤT, và giờ chỉ có MỘT người gọi: settleRecoveredRow
// (đường tự đọc/tự đếm, sau request.complete). usage.handle thôi quyết tiền — nó
// xuống vai ghi bằng chứng per-attempt rồi dán số đã chốt xuống, nên số host KHÔNG
// còn vào cửa này.
//
// Vì mỗi request qua đây ĐÚNG MỘT LẦN (AttemptNo=0, một handleComplete), thang hạng
// nguồn và toàn bộ cơ chế supersede (refund/reconcile/merge/cộng-dồn-lượt) đã được
// gỡ: chúng chỉ chạy ở nhánh "nguồn hạng cao về sau", nhánh đó không còn tồn tại.
//
// GIỮ has/delta: hai handleComplete của cùng request (retry) có thể gọi Settle hai
// lần. delta = cost − prev.CostMicro nên lần thứ hai chỉ dịch chuyển phần CHÊNH,
// không trừ lại toàn bộ — đây là vế chống trừ đôi duy nhất còn cần.
func Settle(db *store.DB, req SettleRequest) (SettlementResult, error) {
	out := SettlementResult{}
	if req.RequestID == "" {
		return out, fmt.Errorf("settle: request_id is required")
	}
	if req.Source < SourceEstimated || req.Source > SourceBody {
		return out, fmt.Errorf("settle: hang nguon khong hop le: %d", req.Source)
	}
	// Phần KHÔNG PHÂN LOẠI ĐƯỢC không bao giờ vào tiền — cổng đã tách sẵn.
	if req.Shape.Billable() <= 0 {
		return out, nil
	}
	key, errKey := db.Keys().ByID(req.Record.APIKey)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			return out, nil
		}
		return out, fmt.Errorf("settle: doc key: %w", errKey)
	}

	price, multiplier, snapshotJSON, errPrice := resolveSettlePrice(db, req, key.ID)
	if errPrice != nil {
		return out, errPrice
	}
	cost := ComputeCostOfShape(req.Shape, price, multiplier)

	errTx := db.Tx(func(tx *sql.Tx) error {
		prev, has, errPrev := loadSettlement(tx, req.RequestID)
		if errPrev != nil {
			return errPrev
		}
		// delta = cost − số đã chốt trước (0 nếu lần đầu). Lần chốt lại của cùng
		// request chỉ dịch chuyển phần chênh; số ví đã trừ (money_moved_micro) mang
		// nguyên sang rồi pha 2 cộng phần chênh thực tế.
		delta := cost
		movedForRow := int64(0)
		if has {
			delta = cost - prev.CostMicro
			movedForRow = prev.MoneyMovedMicro
		}
		if errWrite := writeSettlement(tx, settlementRow{
			RequestID:       req.RequestID,
			Source:          req.Source,
			CostMicro:       cost,
			MoneyMovedMicro: movedForRow,
			Shape:           req.Shape,
			KeyID:           key.ID,
			AttemptNo:       req.AttemptNo,
			SnapshotJS:      snapshotJSON,
		}); errWrite != nil {
			return errWrite
		}
		out.Applied, out.CostMicro, out.DeltaMicro = true, cost, delta
		return nil
	})
	if errTx != nil {
		return SettlementResult{}, errTx
	}
	// DỊCH CHUYỂN TIỀN NGOÀI GIAO DỊCH GHI SỔ — hai pha, và ranh giới này là bắt buộc.
	//
	// db.Tx mở giao dịch trên chính kết nối của nó, còn consumePackages,
	// debitWallet và SettleHold đều nhận *store.DB rồi tự chạy SQL trên kết nối
	// KHÁC. Gọi chúng bên trong Tx là tự khoá mình: giao dịch đang giữ khoá ghi của
	// SQLite, câu SQL bên trong xin khoá đó qua một kết nối khác và đợi mãi. Pool
	// chỉ có 4 kết nối nên vài lượt như vậy là treo cả plugin.
	//
	// Thứ tự GHI SỔ TRƯỚC, chuyển tiền SAU là chủ đích. Nếu đổ vỡ giữa hai pha:
	//   - ghi sổ xong, chuyển tiền lỗi → hàng settlement nói đã chốt mà tiền chưa
	//     trừ. Thu THIẾU, và lần Settle sau của cùng request sẽ tính lại phần chênh
	//     trên số đã ghi.
	//   - đảo thứ tự thì thành: tiền đã trừ mà sổ chưa ghi → lần sau trừ LẦN NỮA.
	// Chọn chiều thu thiếu, không chọn chiều thu hai lần.
	if out.Applied && out.DeltaMicro != 0 {
		// Cửa TỰ dịch chuyển phần chênh. Ghi lại phần VÍ thực sự đã trừ vào
		// money_moved_micro (dùng cho hiển thị/đối soát), payment_source để dán đúng
		// cột source lên usage_records.
		walletMoved, paymentSource := applySettlementMoney(db, key, req, out.DeltaMicro, snapshotJSON)
		out.PaymentSource = paymentSource
		// money_moved_micro cộng dồn phần VÍ; payment_source ghi đè khi lần này có
		// nguồn (NULLIF chặn "" xoá nguồn đã lập ở lần chốt trước).
		if _, errUpd := db.SQL().Exec(
			`UPDATE request_settlements
			    SET money_moved_micro = money_moved_micro + ?,
			        payment_source = COALESCE(NULLIF(?, ''), payment_source)
			  WHERE request_id = ?`, walletMoved, paymentSource, req.RequestID); errUpd != nil {
			log.Printf("[mkp] settle: cap nhat money_moved/source %s: %v", req.RequestID, errUpd)
		}
	}
	return out, nil
}

// applySettlementMoney dịch chuyển đúng phần CHÊNH mà hàng settlement vừa chốt.
//
// Đi qua chính máy tiền đang có (SettleHold → consumePackages → debitWallet), KHÔNG
// viết đường trừ tiền thứ hai. Toàn bộ bậc thang — hold nhiều cửa sổ, tràn gói,
// tràn ví, cờ billed, hàng usage_records — nằm trong đó; một bản thứ hai sẽ lệch
// bản gốc ngay lần sửa giá đầu tiên.
//
// delta > 0: trừ thêm. delta < 0: hoàn lại (nguồn hạng cao hơn báo số NHỎ hơn số
// đã chốt — ví dụ plugin tự đếm 232.957 token vào trong khi host đo 255.652/967,
// hoặc ngược lại đếm thừa).
//
// Trả về phần VÍ ròng đã dịch chuyển (dương = trừ ví, âm = hoàn ví); phần trừ từ
// GÓI không nằm trong con số này vì nó đo bằng token/credit của gói. Người gọi
// cộng nó vào money_moved_micro để lần host về sau hoàn đúng khoản ví đã lấy.
//
// ── delta LÀ MICRO-CREDIT; GÓI ĐO BẰNG TOKEN/REQUEST ────────────────────────
//
// Đây là chỗ Bậc 2 chữa. Bản trước đưa THẲNG delta (micro) làm actualSpend cho
// SettleHold và consumePackages, nên gói đo bằng TOKEN bị trừ số micro-cost thay
// vì số token thật (đo trên hệ thật: gói kpkg đo bằng request bị ghi 6000 thay vì
// 1). Đường host (billing.Charge) KHÔNG mắc lỗi này vì nó trừ theo out.UnitSpend
// = unitSpendFor(dimension, ...) — số TUYỆT ĐỐI theo đơn vị gói. Cửa kết toán phải
// soi đúng gương đó.
//
// Đường tự đọc/tự đếm nộp qua settleRecoveredRow ĐÚNG MỘT LẦN mỗi request
// (AttemptNo = 0, một handleComplete), nên nhánh này thường là lần chốt ĐẦU:
// delta == cost và req.Shape là hình dạng đầy đủ. Vì thế
// unitSpendFor(dimension, req.Shape, delta) ra đúng số token/request/credit tuyệt
// đối để settle hold, y hệt out.UnitSpend của Charge.
//
// Trả thêm NGUỒN THANH TOÁN (key_quota/wallet/"") để cửa dán đúng cột source lên
// usage_records — bảng admin chia cost theo nguồn đó. Nhánh hoàn thuần (delta<0)
// trả "" để một lần hoàn không ghi đè nguồn đã lập.
func applySettlementMoney(db *store.DB, key store.Key, req SettleRequest,
	delta int64, snapshotJSON string) (int64, string) {
	now := store.Now()
	if delta > 0 {
		held, hasHold, errHold := loadHold(db, req.RequestID)
		if errHold != nil {
			log.Printf("[mkp] settle: doc hold %s: %v", req.RequestID, errHold)
		}
		dimension := holdDimensions(db, held, key.ID, now).primary
		// ĐỔI PHẦN CHÊNH SANG ĐƠN VỊ GÓI trước khi chạm hold/gói. Trên đường này
		// delta == cost nên đây là số tuyệt đối theo đơn vị của gói phải trả.
		spend := unitSpendFor(dimension, req.Shape, delta)
		if spend <= 0 {
			return 0, ""
		}
		// Settle theo ĐÚNG đơn vị: settleHoldIn nhận primaryDimension nên hold nhiều
		// cửa sổ chỉ trừ cửa sổ cùng đơn vị, các cửa sổ khác được HOÀN chứ không bị
		// tính số sai thang (xem settlePerWindow).
		settled, errSettle := settleHoldIn(db, req.RequestID, key.ID, spend, dimension, now)
		if errSettle != nil {
			log.Printf("[mkp] settle: settle hold %s: %v", req.RequestID, errSettle)
		}
		// HOLD ĐÃ BỊ HOÀN TRƯỚC KHI CỬA KỊP CHỐT: TRỪ LẠI HẠN MỨC.
		//
		// Đây là vế mà đường host (Charge, charge.go:493) đã có từ lâu còn cửa kết
		// toán chưa soi gương. handleComplete ghi outcome terminal (Finalize) TRƯỚC
		// khi gọi settleRecoveredRow, nên giữa hai bước đó hàng đã thoả điều kiện
		// "đã kết thúc" mà hold vẫn 'open' — và ReleaseFinished chạy trên đường đọc
		// analytics, mỗi 3 giây, nên nó trúng cửa sổ ấy thường xuyên. Journal
		// 2026-09-12 đọc đúng thứ tự đó: "dong 1 hold cua request da ket thuc" luôn
		// đứng TRƯỚC dòng "khong phu" của cùng request 20–150ms.
		//
		// Hold hoàn rồi thì settleHoldIn thoát ngay ở chốt status != 'open' nên
		// Applied = 0; đường tràn bên dưới lại LOẠI chính nhóm của hold
		// (excludeGroupID), mà key một nhóm thì không còn ai trả — toàn bộ phần chi
		// thành 'khong phu'. Tiền vào sổ cái vẫn đúng, nhưng HẠN MỨC GÓI KHÔNG BỊ TRỪ:
		// đo 7/71 hàng cost_micro > 0 dùng miễn phí hạn mức.
		//
		// Không bịt bằng cách chặn vòng dọn: vòng dọn chạy TRƯỚC khi hàng
		// request_settlements tồn tại, nên không chốt nào ở đó nhìn thấy được nó.
		// Chỗ duy nhất biết đủ là chính cửa kết toán, sau khi settle trả Applied = 0.
		//
		// Phần trừ lại đo bằng ĐƠN VỊ CỦA TỪNG CỬA SỔ và cộng qua nhiều cửa sổ, nên nó
		// KHÔNG cùng thang với spend — trừ hai số đó cho nhau là đúng phép trộn đơn vị
		// Bậc 2 đã chữa. Soi gương settledInOwnUnits của Charge: trừ lại xong thì phần
		// còn lại là 0, không tràn thêm.
		rechargedInOwnUnits := false
		if settled.Applied == 0 && settled.HoldWasReleased {
			recharged, errRecharge := rechargeAfterRelease(db, held, req.RequestID, key.ID,
				req.Shape, delta, now)
			if errRecharge != nil {
				log.Printf("[mkp] settle: tru lai sau khi hold bi hoan %s: %v", req.RequestID, errRecharge)
			} else if len(recharged.Charged) > 0 {
				rechargedInOwnUnits = true
			}
		}
		// NGUỒN THANH TOÁN theo cùng gương chargeSource (charge.go:777): gói settle
		// hoặc tràn gói → key_quota; ví → wallet (ưu tiên khi cả hai đều động).
		source := ""
		if settled.Applied > 0 || rechargedInOwnUnits {
			source = SourceKeyQuota
		}
		remaining := spend - settled.Applied
		if rechargedInOwnUnits {
			remaining = 0
		}
		if remaining > 0 {
			// Tràn gói LOẠI nhóm vừa settle — giống Charge dùng holdGroupID — nếu không
			// phần tràn quay lại trừ chính gói vừa chốt một lần nữa.
			spill, uncovered, errSpill := consumePackages(db, key.ID, remaining,
				now, holdGroupID(db, held, hasHold))
			if errSpill != nil {
				log.Printf("[mkp] settle: tran goi %s: %v", req.RequestID, errSpill)
				return 0, source
			}
			if len(spill) > 0 {
				source = SourceKeyQuota
			}
			// CHỈ chiều credit mới tràn ví, và CHỈ khi key BẬT tràn ví: uncovered của
			// gói token/request đo bằng token/request, không quy ra micro để trừ ví
			// được — trừ ví bằng số token chính là phép trộn đơn vị Bậc 2 chữa. Key
			// tắt tràn ví thì phần không phủ là THẤT THU, KHÔNG được lén trừ ví (soi
			// đúng gương Charge, charge.go:496).
			if uncovered > 0 && dimension == store.DimensionCredit && key.OverflowToWallet {
				if errDebit := debitWallet(db, key, uncovered, req.RequestID,
					req.AttemptNo, SettlementRefID(req.RequestID)); errDebit != nil {
					log.Printf("[mkp] settle: tru vi %s: %v", req.RequestID, errDebit)
					return 0, source
				}
				return uncovered, SourceWallet
			}
			if uncovered > 0 {
				log.Printf("[mkp] settle %s: %d %s khong phu (goi can hoac tran vi tat)",
					req.RequestID, uncovered, dimension)
			}
		}
		return 0, source
	}
	// delta < 0: hoàn phần đã thu quá. Hoàn vào ví qua ReasonRefund — cùng kênh
	// debitWallet đã trừ, nên sổ ví đọc được cả hai chiều.
	refund := -delta
	if _, errAdjust := db.Users().AdjustBalance(key.UserID, refund, store.ReasonRefund,
		SettlementRefID(req.RequestID)+":refund", "system", key.ID); errAdjust != nil {
		log.Printf("[mkp] settle: hoan %s: %v", req.RequestID, errAdjust)
		return 0, ""
	}
	return -refund, ""
}

// SettlementRefID là khoá chống-trùng của cửa kết toán trong sổ ví.
//
// Khác UsageRefID (khoá theo lượt gọi) và EstimateRefID (khoá của đường ước lượng
// cũ): hàng settlement là của CẢ REQUEST, nên khoá của nó cũng theo request.
func SettlementRefID(requestID string) string {
	return "settle:" + requestID
}

// resolveSettlePrice lấy giá của request. Ưu tiên ẢNH GIÁ đã chụp lúc nhận
// request (reservations.price_snapshot_json) để giá không đổi giữa đường: admin
// sửa bảng giá trong lúc một request đang chạy thì request đó vẫn tính theo giá
// nó đã được báo.
func resolveSettlePrice(db *store.DB, req SettleRequest, keyID string) (Price, float64, string, error) {
	held, hasHold, errHold := loadHold(db, req.RequestID)
	if errHold == nil && hasHold && held.PriceSnapshotJSON != "" {
		if snapshot, errSnap := unmarshalSnapshot(held.PriceSnapshotJSON); errSnap == nil {
			multiplier := snapshot.Multiplier
			if multiplier <= 0 {
				multiplier = pricing.EffectiveMultiplier(db, req.Record.Provider, req.Record.AuthID, keyID)
			}
			return priceFromSnapshot(snapshot), multiplier, held.PriceSnapshotJSON, nil
		}
	}
	resolved, errResolve := pricing.Resolve(db, req.Record.Model)
	if errResolve != nil && !errors.Is(errResolve, pricing.ErrUnpriced) {
		return Price{}, 1, "", fmt.Errorf("settle: giai gia: %w", errResolve)
	}
	multiplier := pricing.EffectiveMultiplier(db, req.Record.Provider, req.Record.AuthID, keyID)
	price := Price{
		Model: req.Record.Model, InputPerMtok: resolved.InputPerMtok,
		OutputPerMtok: resolved.OutputPerMtok, ReasoningPerMtok: resolved.ReasoningPerMtok,
		CacheReadPerMtok: resolved.CacheReadPerMtok, CacheWritePerMtok: resolved.CacheWritePerMtok,
		PerCallCredit: resolved.PerCallCredit, HoldMultiplier: resolved.HoldMultiplier,
	}
	return price, multiplier, marshalSnapshot(snapshotFromResolved(req.Record.Model, resolved, multiplier)), nil
}

type settlementRow struct {
	RequestID string
	Source    SettleSource
	CostMicro int64
	// MoneyMovedMicro là số VÍ đã trừ thật cho request này, micro-credit. Khác
	// cost_micro (số ĐÁNG giá) ở ca gói không phủ nổi + tràn ví tắt: cost_micro là
	// số đúng, MoneyMovedMicro là số ví thực chạm. Cột giữ để soát tiền.
	MoneyMovedMicro int64
	Shape           Shape
	KeyID           string
	AttemptNo       int
	SnapshotJS      string
}

func loadSettlement(tx *sql.Tx, requestID string) (settlementRow, bool, error) {
	var row settlementRow
	var source int
	errScan := tx.QueryRow(`
		SELECT source_rank, cost_micro, money_moved_micro, uncached_input, cache_read,
		       cache_write, output_tokens, reasoning_tokens, unclassified, total_tokens, key_id
		  FROM request_settlements WHERE request_id = ?`, requestID).
		Scan(&source, &row.CostMicro, &row.MoneyMovedMicro, &row.Shape.UncachedInput, &row.Shape.CacheRead,
			&row.Shape.CacheWrite, &row.Shape.Output, &row.Shape.Reasoning,
			&row.Shape.Unclassified, &row.Shape.Total, &row.KeyID)
	if errors.Is(errScan, sql.ErrNoRows) {
		return settlementRow{}, false, nil
	}
	if errScan != nil {
		return settlementRow{}, false, fmt.Errorf("settle: doc hang settlement: %w", errScan)
	}
	row.RequestID, row.Source = requestID, SettleSource(source)
	return row, true, nil
}

func writeSettlement(tx *sql.Tx, row settlementRow) error {
	_, errExec := tx.Exec(`
		INSERT INTO request_settlements (request_id, source_rank, cost_micro, money_moved_micro,
			uncached_input, cache_read, cache_write, output_tokens, reasoning_tokens,
			unclassified, total_tokens, quality, convention, key_id, attempt_no,
			price_snapshot_json, settled_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(request_id) DO UPDATE SET
			source_rank = excluded.source_rank,
			cost_micro = excluded.cost_micro,
			money_moved_micro = excluded.money_moved_micro,
			uncached_input = excluded.uncached_input,
			cache_read = excluded.cache_read,
			cache_write = excluded.cache_write,
			output_tokens = excluded.output_tokens,
			reasoning_tokens = excluded.reasoning_tokens,
			unclassified = excluded.unclassified,
			total_tokens = excluded.total_tokens,
			quality = excluded.quality,
			convention = excluded.convention,
			attempt_no = excluded.attempt_no,
			price_snapshot_json = excluded.price_snapshot_json,
			settled_at = excluded.settled_at`,
		row.RequestID, int(row.Source), row.CostMicro, row.MoneyMovedMicro,
		row.Shape.UncachedInput, row.Shape.CacheRead, row.Shape.CacheWrite,
		row.Shape.Output, row.Shape.Reasoning, row.Shape.Unclassified, row.Shape.Total,
		string(row.Shape.Quality), string(row.Shape.Convention),
		row.KeyID, row.AttemptNo, row.SnapshotJS, store.Now())
	if errExec != nil {
		return fmt.Errorf("settle: ghi hang settlement: %w", errExec)
	}
	return nil
}

// SettledCost đọc tiền đã chốt của một request. Dùng cho hiển thị và cho vế
// kiểm tra idempotent ở tầng trên.
func SettledCost(db *store.DB, requestID string) (int64, SettleSource, bool, error) {
	var cost int64
	var rank int
	errScan := db.SQL().QueryRow(
		`SELECT cost_micro, source_rank FROM request_settlements WHERE request_id = ?`,
		requestID).Scan(&cost, &rank)
	if errors.Is(errScan, sql.ErrNoRows) {
		return 0, 0, false, nil
	}
	if errScan != nil {
		return 0, 0, false, errScan
	}
	return cost, SettleSource(rank), true, nil
}

func init() {
	// Giữ log import ổn định khi các nhánh gọi log bị sửa.
	_ = log.Printf
}
