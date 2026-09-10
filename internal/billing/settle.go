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
// ── HÌNH DẠNG MỚI: MỘT HÀNG SETTLEMENT, KHÔNG THU RỒI HOÀN ──────────────────
//
// Settle() là cửa duy nhất, gọi được từ CẢ HAI hook, bao nhiêu lần cũng được.
// Nó không "thu thêm rồi hoàn": nó giữ MỘT hàng settlement cho mỗi request, ghi
// số đã chốt kèm HẠNG của nguồn. Nguồn hạng cao hơn về sau thì THAY con số —
// tính phần chênh và chỉ trừ/hoàn đúng phần chênh đó, trong một giao dịch.
//
// Đó là khác biệt cốt lõi với bản cũ: không có lúc nào ví khách bị trừ hai lần
// rồi chờ một vế hoàn chạy đúng để về lại. Không có vế hoàn nào để chạy sai.
type SettleSource int

const (
	// SourceEstimated: plugin tự đếm từ độ dài (~4 ký tự/token). Hạng thấp nhất.
	SourceEstimated SettleSource = 1
	// SourceBody: plugin đọc usage node THẬT từ thân phản hồi. Cao hơn tự đếm vì
	// đây là con số nhà cung cấp khai, không phải suy ra.
	SourceBody SettleSource = 2
	// SourceHost: số CPA đọc được và publish qua usage.handle. Hạng cao nhất —
	// host thấy khung upstream gốc, còn plugin chỉ thấy khung đã dịch.
	SourceHost SettleSource = 3
)

func (s SettleSource) String() string {
	switch s {
	case SourceEstimated:
		return "estimated"
	case SourceBody:
		return "body"
	case SourceHost:
		return "host"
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
	// AttemptNo > 0 khi người gọi đã biết lượt gọi (đường host sau khi claim).
	AttemptNo int
	// MoneyMoved: người gọi ĐÃ tự dịch chuyển tiền cho con số này (đường host, qua
	// billing.Charge — settle hold, tràn gói, trừ ví). Cửa chỉ PHÂN XỬ, không trừ
	// thêm. Thiếu vế này là thu HAI LẦN. Đường tự đọc/tự đếm KHÔNG đặt cờ này: cửa
	// tự dịch chuyển tiền qua applySettlementMoney.
	MoneyMoved bool
	// MoneyMovedMicro là số VÍ người gọi đã trừ thật cho con số này, quy về
	// micro-credit. Nó KHÔNG phải cost: Charge có thể thu 0 (gói cạn, key tắt tràn
	// ví), thu một phần, hay thu đủ ví. Cửa ghi nó vào money_moved_micro của hàng;
	// khi nguồn hạng cao THAY hàng này, refundSupersededCharge hoàn ĐÚNG số ví đã
	// trừ — không hoàn theo cost_micro như bản trước (hoàn cả phần chưa từng thu).
	//
	// Chỉ đếm phần VÍ. Phần GÓI (đơn vị token/credit) không hoàn qua kênh ví: khi
	// nguồn hạng cao THAY số, reconcileSupersededPackages đối soát gói THẲNG trên
	// reservation_packages + Shape đã lưu, đưa used_amount ước lượng về số host.
	MoneyMovedMicro int64
}

// SettlementResult nói lần kết toán này đã làm gì.
type SettlementResult struct {
	Applied bool // có thay đổi con số hay không
	// Superseded: bị bỏ qua vì đã có nguồn hạng cao hơn hoặc bằng chốt trước.
	Superseded bool
	CostMicro  int64 // tiền CHỐT của request sau lần này
	DeltaMicro int64 // phần chênh đã trừ thêm (>0) hoặc hoàn lại (<0)
}

// Settle là CỬA DUY NHẤT. Idempotent theo (request_id, hạng nguồn).
//
// LUẬT: nguồn hạng CAO HƠN thay số của nguồn hạng thấp hơn; hạng BẰNG hoặc THẤP
// HƠN bị bỏ qua. Không có ngoại lệ theo provider, theo thời gian, hay theo thứ
// tự hook về.
//
// Vì sao "bằng hạng cũng bỏ qua": một request retry có nhiều lượt gọi upstream,
// mỗi lượt publish một usage record. Bản cũ để mỗi lượt thu riêng, nên tiền của
// request là tổng các lượt — đúng khi các lượt PHỤC VỤ khác nhau, nhưng CPA cũng
// publish lại record cho lượt đã bị bỏ. Hàng settlement giữ số CỘNG DỒN theo hạng
// (xem addWithinRank) nên retry thật vẫn được cộng, còn phát lại thì không.
func Settle(db *store.DB, req SettleRequest) (SettlementResult, error) {
	out := SettlementResult{}
	if req.RequestID == "" {
		return out, fmt.Errorf("settle: request_id is required")
	}
	if req.Source < SourceEstimated || req.Source > SourceHost {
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

	// refundable là số VÍ mà nguồn hạng THẤP HƠN đã thu và giờ bị thay thế. Đọc
	// trong giao dịch, dùng ở ngoài. Chỉ nhánh THAY SỐ trên đường host đặt nó; nhánh
	// cộng dồn cùng hạng để nguyên 0 vì tiền của các lượt cùng hạng đều là tiền thu
	// đúng. Là money_moved_micro của hàng cũ (ví đã trừ THẬT), KHÔNG phải cost_micro
	// (số đáng giá) — bản trước hoàn theo cost, hoàn cả phần chưa từng thu.
	var refundable, prevCost int64
	var prevShape Shape
	var superseding bool
	errTx := db.Tx(func(tx *sql.Tx) error {
		prev, has, errPrev := loadSettlement(tx, req.RequestID)
		if errPrev != nil {
			return errPrev
		}
		if has {
			// Nguồn hạng thấp hơn về muộn: bỏ qua. Đây là vế thay cho toàn bộ
			// ReverseEstimatedCharge — không cần hoàn vì không hề thu.
			if req.Source < prev.Source {
				out.Superseded = true
				return nil
			}
			if req.Source == prev.Source {
				// Cùng hạng: cộng dồn (retry thật), nhưng chặn phát lại bằng khoá
				// lượt gọi. Xem addWithinRank.
				applied, errAdd := addWithinRank(tx, req, prev, cost)
				if errAdd != nil {
					return errAdd
				}
				if !applied {
					out.Superseded = true
					return nil
				}
				out.Applied, out.CostMicro = true, prev.CostMicro+cost
				out.DeltaMicro = cost
				return nil
			}
		}
		// Hạng cao hơn (hoặc lần đầu): con số này THAY con số cũ. Chỉ dịch chuyển
		// phần CHÊNH — không trừ lại toàn bộ rồi hoàn toàn bộ.
		//
		// prev.MoneyMovedMicro là VÍ nguồn hạng thấp đã trừ thật. Trên đường host nó
		// phải được HOÀN, vì Charge đã trừ trọn số host một cách độc lập rồi. Lần đầu
		// thì prev là zero value nên refundable = 0.
		refundable = prev.MoneyMovedMicro
		// Số ĐÃ CHỐT của nguồn hạng thấp, giữ lại để đối soát GÓI ngoài giao dịch:
		// gói đã bị trừ theo Shape/cost ước lượng này, giờ phải chỉnh về số host.
		// superseding = has: lần đầu (không có hàng cũ) thì không có gì để đối soát.
		prevShape, prevCost, superseding = prev.Shape, prev.CostMicro, has
		// GHÉP-GIỮ-CHIỀU (P1-7): nguồn hạng cao THAY số, nhưng chiều nào nó báo 0 mà
		// nguồn cũ đã đo >0 thì GIỮ số cũ. Một khung host chỉ có output (input=0) không
		// được XOÁ chiều input mà body đã đọc — writeSettlement thay TRỌN cột shape nên
		// nếu không ghép, con số body tốt hơn biến mất. Chỉ ghép khi có hàng cũ (has);
		// lần đầu không có gì để giữ. Cost TÁI TÍNH từ shape đã ghép để cột tiền khớp
		// đúng hình dạng thật — cost tính ở trên (chỉ từ req.Shape) không còn đúng nữa.
		if has {
			req.Shape = mergePreservingDimensions(req.Shape, prev.Shape)
			cost = ComputeCostOfShape(req.Shape, price, multiplier)
		}
		delta := cost - prev.CostMicro
		// money_moved_micro của hàng mới:
		//   - đường host: Charge đã trừ ví trọn số này (req.MoneyMovedMicro). Ghi thẳng.
		//   - đường tự đọc/tự đếm: cửa mới là nơi trừ tiền, và nó chỉ trừ phần CHÊNH
		//     (applySettlementMoney ở pha 2). Mang prev sang, rồi pha 2 cộng phần ví
		//     thực tế đã dịch chuyển — "UPDATE sau pha 2".
		movedForRow := prev.MoneyMovedMicro
		if req.MoneyMoved {
			movedForRow = req.MoneyMovedMicro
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
	//     trừ. Thu THIẾU, và lần Settle sau của cùng request (hạng cao hơn) sẽ tính
	//     lại phần chênh trên số đã ghi.
	//   - đảo thứ tự thì thành: tiền đã trừ mà sổ chưa ghi → lần sau trừ LẦN NỮA.
	// Chọn chiều thu thiếu, không chọn chiều thu hai lần.
	if out.Applied {
		if req.MoneyMoved {
			// NGƯỜI GỌI ĐÃ TRỪ TIỀN CHO CON SỐ NÀY. Cửa chỉ còn một việc về tiền: HOÀN
			// lại khoản VÍ mà nguồn hạng thấp đã thu, vì con số vừa chốt THAY nó.
			//
			// Thiếu vế phân biệt này là thu HAI LẦN trên đường host: handleUsage gọi
			// billing.Charge (đã settle hold, tràn gói, trừ ví, ghi usage_records) rồi
			// gọi Settle — nếu Settle lại chạy tiếp cả bậc thang đó cho cùng con số thì
			// mỗi request qua đường host bị trừ đúng hai lần.
			//
			// refundable là money_moved_micro của hàng cũ (VÍ đã trừ THẬT), không phải
			// cost_micro — nên hold đã bị đường ước lượng settle trước (thu ròng ví = 0)
			// KHÔNG bị hoàn khống. Đây là chỗ thay cho ReverseEstimatedCharge.
			if refundable > 0 {
				refundSupersededCharge(db, key, req.RequestID, refundable)
			}
			// ĐỐI SOÁT GÓI: refundable ở trên chỉ chạm VÍ. Nếu nguồn hạng thấp đã
			// trừ GÓI (đường tự đọc settle hold rồi đánh dấu reservation settled),
			// gói đang mắc ở số ước lượng — đưa nó về số host qua reservation_packages
			// + Shape đã lưu của hàng cũ. superseding sai ở lần chốt đầu: không có
			// hàng cũ nào để đối soát.
			if superseding {
				reconcileSupersededPackages(db, key, req, prevShape, prevCost, cost)
			}
		} else if out.DeltaMicro != 0 {
			// Đường tự đọc/tự đếm: cửa TỰ dịch chuyển phần chênh. Ghi lại phần VÍ thực
			// sự đã trừ vào money_moved_micro để lần host về sau hoàn đúng khoản đó.
			walletMoved := applySettlementMoney(db, key, req, out.DeltaMicro, snapshotJSON)
			if walletMoved != 0 {
				if _, errUpd := db.SQL().Exec(
					`UPDATE request_settlements SET money_moved_micro = money_moved_micro + ?
					   WHERE request_id = ?`, walletMoved, req.RequestID); errUpd != nil {
					log.Printf("[mkp] settle: cap nhat money_moved_micro %s: %v", req.RequestID, errUpd)
				}
			}
		}
	}
	return out, nil
}

// refundSupersededCharge hoàn khoản mà một nguồn hạng THẤP HƠN đã thu.
//
// Hoàn vào ví qua ReasonRefund — cùng kênh debitWallet đã trừ, nên sổ ví đọc được
// cả hai chiều của cùng một request. ref_id mang hậu tố ':superseded' để dòng sổ
// nói đúng lý do: không phải khách trả lại, mà số suy ra bị số đo thay thế.
func refundSupersededCharge(db *store.DB, key store.Key, requestID string, amount int64) {
	if amount <= 0 {
		return
	}
	if _, errAdjust := db.Users().AdjustBalance(key.UserID, amount, store.ReasonRefund,
		SettlementRefID(requestID)+":superseded", "system", key.ID); errAdjust != nil {
		log.Printf("[mkp] settle: hoan phan bi thay the %s: %v", requestID, errAdjust)
	}
}

// reconcileSupersededPackages đối soát GÓI mà nguồn hạng THẤP (đường tự đọc) đã
// trừ theo số ƯỚC LƯỢNG, về số của nguồn hạng cao vừa thay (host).
//
// Vì sao cần: đường tự đọc settle hold ở số ước lượng rồi đánh dấu reservation
// 'settled'. Host về sau qua billing.Charge thấy hold đã settled nên KHÔNG trừ gói
// đồng nào (MoneyMovedMicro = 0), và refundSupersededCharge chỉ chạm VÍ. Gói vì
// thế mắc kẹt ở số ước lượng, không bao giờ chỉnh về số host.
//
// Cửa đối soát bằng phần CHÊNH host − ước_lượng, tính trên chính các hàng
// reservation_packages đã giữ chỗ và Shape đã lưu của hàng cũ — cùng đơn vị mà
// settleHoldIn đã trừ, nên Consume/Refund đưa used_amount về đúng số host. Không
// thêm cột, không migration: reservation_packages đã là nguồn sự thật của việc
// "gói nào đã trả cho hold này".
//
// Chỉ đối soát cửa sổ CÙNG đơn vị chính, vì đường tự đọc (settleHoldIn nhận
// primaryDimension) cũng chỉ trừ cửa sổ đó, các cửa sổ khác được HOÀN chứ không
// tính. Đối soát đúng những cửa sổ đã bị trừ.
//
// GIỚI HẠN ĐÃ BIẾT: chỉ đối soát gói NẰM TRONG reservation. Nếu đường tự đọc tràn
// sang gói NGOÀI reservation (consumePackages khi hold không phủ), phần tràn đó
// không được đối soát — chọn chiều lệch nhỏ thay vì viết lại toàn bộ đường spill.
func reconcileSupersededPackages(db *store.DB, key store.Key, req SettleRequest,
	prevShape Shape, prevCost, newCost int64) {
	now := store.Now()
	rows, errRows := loadReservationPackages(db, req.RequestID)
	if errRows != nil {
		log.Printf("[mkp] settle: doc reservation_packages de doi soat %s: %v", req.RequestID, errRows)
		return
	}
	if len(rows) == 0 {
		// Hold nguồn ví hoặc gói không giới hạn: không có gói đo đơn vị để đối soát.
		return
	}
	held, _, errHold := loadHold(db, req.RequestID)
	if errHold != nil {
		log.Printf("[mkp] settle: doc hold de doi soat %s: %v", req.RequestID, errHold)
		return
	}
	primary := holdDimensions(db, held, key.ID, now).primary
	changed := false
	for _, row := range rows {
		if primary != "" && row.dimension != primary {
			continue
		}
		delta := unitSpendFor(row.dimension, req.Shape, newCost) -
			unitSpendFor(row.dimension, prevShape, prevCost)
		switch {
		case delta > 0:
			taken, errConsume := db.KeyPackages().Consume(row.keyPackageID, delta)
			if errConsume != nil {
				log.Printf("[mkp] settle: doi soat tru them %s: %v", row.keyPackageID, errConsume)
				continue
			}
			if short := delta - taken; short > 0 {
				// Gói gần cạn: phần chênh dương không phủ hết. Chọn thu thiếu, KHÔNG
				// quy đơn vị gói ra micro để trừ ví (phép trộn đơn vị Bậc 2 đã chữa).
				log.Printf("[mkp] settle %s: doi soat con thieu %d %s (goi can)",
					req.RequestID, short, row.dimension)
			}
			changed = true
		case delta < 0:
			if errRefund := db.KeyPackages().Refund(row.keyPackageID, -delta); errRefund != nil {
				log.Printf("[mkp] settle: doi soat hoan %s: %v", row.keyPackageID, errRefund)
				continue
			}
			changed = true
		}
	}
	if changed {
		if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
			log.Printf("[mkp] settle: mark states sau doi soat %s: %v", req.RequestID, errMark)
		}
	}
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
// (AttemptNo = 0, một handleComplete), nên nhánh này luôn là lần chốt ĐẦU:
// delta == cost và req.Shape là hình dạng đầy đủ. Nguồn hạng cao (host) về sau đi
// nhánh MoneyMoved=true (hoàn qua refundSupersededCharge), KHÔNG vào đây. Vì thế
// unitSpendFor(dimension, req.Shape, delta) ra đúng số token/request/credit tuyệt
// đối để settle hold, y hệt out.UnitSpend của Charge.
func applySettlementMoney(db *store.DB, key store.Key, req SettleRequest,
	delta int64, snapshotJSON string) int64 {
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
			return 0
		}
		// Settle theo ĐÚNG đơn vị: settleHoldIn nhận primaryDimension nên hold nhiều
		// cửa sổ chỉ trừ cửa sổ cùng đơn vị, các cửa sổ khác được HOÀN chứ không bị
		// tính số sai thang (xem settlePerWindow).
		settled, errSettle := settleHoldIn(db, req.RequestID, key.ID, spend, dimension, now)
		if errSettle != nil {
			log.Printf("[mkp] settle: settle hold %s: %v", req.RequestID, errSettle)
		}
		remaining := spend - settled.Applied
		if remaining > 0 {
			// Tràn gói LOẠI nhóm vừa settle — giống Charge dùng holdGroupID — nếu không
			// phần tràn quay lại trừ chính gói vừa chốt một lần nữa.
			spill, uncovered, errSpill := consumePackages(db, key.ID, remaining,
				now, holdGroupID(db, held, hasHold))
			if errSpill != nil {
				log.Printf("[mkp] settle: tran goi %s: %v", req.RequestID, errSpill)
				return 0
			}
			_ = spill
			// CHỈ chiều credit mới tràn ví, và CHỈ khi key BẬT tràn ví: uncovered của
			// gói token/request đo bằng token/request, không quy ra micro để trừ ví
			// được — trừ ví bằng số token chính là phép trộn đơn vị Bậc 2 chữa. Key
			// tắt tràn ví thì phần không phủ là THẤT THU, KHÔNG được lén trừ ví (soi
			// đúng gương Charge, charge.go:496).
			if uncovered > 0 && dimension == store.DimensionCredit && key.OverflowToWallet {
				if errDebit := debitWallet(db, key, uncovered, req.RequestID,
					req.AttemptNo, SettlementRefID(req.RequestID)); errDebit != nil {
					log.Printf("[mkp] settle: tru vi %s: %v", req.RequestID, errDebit)
					return 0
				}
				return uncovered
			}
			if uncovered > 0 {
				log.Printf("[mkp] settle %s: %d %s khong phu (goi can hoac tran vi tat)",
					req.RequestID, uncovered, dimension)
			}
		}
		return 0
	}
	// delta < 0: hoàn phần đã thu quá. Hoàn vào ví qua ReasonRefund — cùng kênh
	// debitWallet đã trừ, nên sổ ví đọc được cả hai chiều.
	refund := -delta
	if _, errAdjust := db.Users().AdjustBalance(key.UserID, refund, store.ReasonRefund,
		SettlementRefID(req.RequestID)+":refund", "system", key.ID); errAdjust != nil {
		log.Printf("[mkp] settle: hoan %s: %v", req.RequestID, errAdjust)
		return 0
	}
	return -refund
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
	// MoneyMovedMicro là số VÍ đã trừ thật cho request này (net hoàn), micro-credit.
	// Khác cost_micro (số ĐÁNG giá): là số phải HOÀN khi bị nguồn hạng cao thay thế.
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

// addWithinRank cộng thêm một lượt gọi CÙNG HẠNG vào hàng settlement.
//
// Cần vế này vì một request bị CPA retry có NHIỀU lượt upstream, mỗi lượt tiêu
// token thật và mỗi lượt publish một usage record — tổng của chúng mới là tiền
// của request. Nhưng host cũng phát lại record cho lượt đã bỏ, nên phải phân biệt
// "lượt thứ hai" với "phát lại lượt thứ nhất".
//
// Khoá là (request_id, attempt_no): mỗi lượt gọi ghi đúng một lần. attempt_no = 0
// nghĩa là người gọi không biết lượt nào (đường tự đọc thân) — nhóm đó không bao
// giờ cộng dồn, vì nó nói về CẢ request chứ không về một lượt.
func addWithinRank(tx *sql.Tx, req SettleRequest, prev settlementRow, cost int64) (bool, error) {
	if req.AttemptNo <= 0 {
		return false, nil
	}
	res, errExec := tx.Exec(`
		INSERT INTO request_settlement_attempts (request_id, attempt_no, source_rank, cost_micro, settled_at)
		VALUES (?,?,?,?,?)
		ON CONFLICT(request_id, attempt_no) DO NOTHING`,
		req.RequestID, req.AttemptNo, int(req.Source), cost, store.Now())
	if errExec != nil {
		return false, fmt.Errorf("settle: ghi luot goi: %w", errExec)
	}
	affected, errRows := res.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("settle: dem luot goi: %w", errRows)
	}
	if affected == 0 {
		// Lượt này đã kết toán rồi — đây là phát lại.
		return false, nil
	}
	merged := prev
	merged.CostMicro += cost
	merged.Shape = mergeShapes(prev.Shape, req.Shape)
	merged.AttemptNo = req.AttemptNo
	merged.SnapshotJS = ""
	if errWrite := writeSettlement(tx, merged); errWrite != nil {
		return false, errWrite
	}
	return true, nil
}

// mergeShapes cộng hai bộ số của hai lượt gọi thuộc cùng một request.
//
// Chất lượng lấy mức THẤP NHẤT: một lượt không phân loại được làm cả tổng của
// request không còn "complete". Không làm tròn lên — nhãn phải nói đúng chỗ yếu
// nhất của dữ liệu.
func mergeShapes(a, b Shape) Shape {
	out := Shape{
		UncachedInput: a.UncachedInput + b.UncachedInput,
		CacheRead:     a.CacheRead + b.CacheRead,
		CacheWrite:    a.CacheWrite + b.CacheWrite,
		Output:        a.Output + b.Output,
		Reasoning:     a.Reasoning + b.Reasoning,
		Unclassified:  a.Unclassified + b.Unclassified,
		Total:         a.Total + b.Total,
		Convention:    a.Convention,
	}
	switch {
	case a.Quality == ShapeUnclassified || b.Quality == ShapeUnclassified:
		out.Quality = ShapeUnclassified
	case a.Quality == ShapeInconsistent || b.Quality == ShapeInconsistent:
		out.Quality = ShapeInconsistent
	default:
		out.Quality = ShapeComplete
	}
	if a.Convention != b.Convention {
		// Hai lượt đi hai nhà cung cấp khác quy ước: tổng vẫn đúng (các khoản đã
		// được chuẩn hoá), nhưng không còn MỘT quy ước nào mô tả hàng này.
		out.Convention = ConventionUnknown
	}
	return out
}

// mergePreservingDimensions ghép shape của nguồn hạng CAO (next) đè lên nguồn cũ
// (prev), nhưng GIỮ chiều nào next báo 0 mà prev đã đo >0.
//
// Khác mergeShapes (cộng dồn cùng hạng): đây là phép THAY theo hạng, không cộng.
// Chiều nào next có số thì THAY hẳn (rank là thứ tự độc quyền); chỉ chiều next bỏ
// trống (=0) mới lấy lại số prev. Đóng đúng P1-7: khung host chỉ có output không
// xoá được chiều input body đã đọc, nhưng host báo input khác 0 thì vẫn thay trọn.
//
// Chỉ chiều CÓ GIÁ mới giữ. Unclassified lấy thẳng của next: next báo 0 nghĩa là
// "phân loại hết", một tín hiệu thật, không phải chiều bỏ trống. Total tái tính từ
// các chiều đã ghép để đẳng thức tổng luôn khớp. Chất lượng lấy mức THẤP hơn khi
// có ghép — hàng lai không còn "complete" trọn vẹn của một nguồn.
func mergePreservingDimensions(next, prev Shape) Shape {
	keep := func(n, p int64) int64 {
		if n != 0 {
			return n
		}
		return p
	}
	out := Shape{
		UncachedInput: keep(next.UncachedInput, prev.UncachedInput),
		CacheRead:     keep(next.CacheRead, prev.CacheRead),
		CacheWrite:    keep(next.CacheWrite, prev.CacheWrite),
		Output:        keep(next.Output, prev.Output),
		Reasoning:     keep(next.Reasoning, prev.Reasoning),
		Unclassified:  next.Unclassified,
		Convention:    next.Convention,
		Quality:       next.Quality,
	}
	out.Total = out.Billable() + out.Unclassified
	borrowed := out.UncachedInput != next.UncachedInput || out.CacheRead != next.CacheRead ||
		out.CacheWrite != next.CacheWrite || out.Output != next.Output ||
		out.Reasoning != next.Reasoning
	if borrowed {
		// Có mượn chiều của prev: hàng là bộ số lai của hai nguồn. Nhãn chất lượng nói
		// đúng chỗ yếu nhất, và quy ước không còn là MỘT nếu hai nguồn khác quy ước.
		switch {
		case next.Quality == ShapeUnclassified || prev.Quality == ShapeUnclassified:
			out.Quality = ShapeUnclassified
		case next.Quality == ShapeInconsistent || prev.Quality == ShapeInconsistent:
			out.Quality = ShapeInconsistent
		}
		if next.Convention != prev.Convention {
			out.Convention = ConventionUnknown
		}
	}
	return out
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
