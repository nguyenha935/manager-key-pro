// Package billing charges usage against a key's quota packages or the owner's
// wallet.
//
// Three facts about the CPA plugin ABI shape everything here, all verified
// against the host source rather than assumed:
//
//  1. pluginapi.UsageRecord carries NO request id. Correlation runs through
//     request_attempts, which intercept_after pre-registers with the credential
//     CPA selected; usage.handle claims one of those rows. A record that claims
//     nothing is stored as an orphan, never dropped, because it is real money.
//
//  2. One usage record is published PER ATTEMPT, and failed attempts are
//     published too — but PublishFailure always sends an empty Detail, so a
//     failed attempt carries zero tokens. "A failed request consumes no quota"
//     therefore needs no special case; it falls out of charging by tokens.
//
//  3. PublishAdditionalModel bypasses the reporter's once-guard, so one request
//     CAN produce several records with real tokens. Every charge is keyed by a
//     deterministic ref_id (usage:<request_id>:<attempt_no>) and guarded by a
//     unique index, so a replayed record cannot debit twice.
package billing

import (
	"errors"
	"fmt"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/logging"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"

	"time"
)

// UsageRecord mirrors the payload CPA sends to usage.handle.
//
// There is deliberately no RequestID field: the host does not send one. An
// earlier version declared one, which made the settle path dead code — every
// usage row landed with an empty client_request_id and no reservation was ever
// settled.
type UsageRecord struct {
	Provider  string `json:"Provider"`
	Model     string `json:"Model"`  // suffix-stripped by the host; not a join key
	Alias     string `json:"Alias"`  // what the client asked for
	APIKey    string `json:"APIKey"` // equals Principal (key.ID) from frontend_auth
	AuthID    string `json:"AuthID"` // "provider:kind:id"; empty when auth was nil
	AuthIndex string `json:"AuthIndex"`
	AuthType  string `json:"AuthType"`
	Source    string `json:"Source"`
	Failed    bool   `json:"Failed"`
	// RequestedAt là lúc CPA MỞ lượt gọi này. Host đặt nó khi tạo reporter cho
	// từng attempt (runtime/executor/helps/usage_helpers.go:71), nên đây là mốc
	// RIÊNG của một lượt gọi — khác hẳn (key, credential) vốn dùng chung giữa
	// nhiều request chạy song song. Plugin dùng nó để ghép usage ↔ attempt.
	//
	// JSON của host là chuỗi RFC3339 (time.Time), zero value nghĩa là host không
	// gửi — Claim khi đó quay về hàng đợi cũ.
	RequestedAt time.Time `json:"RequestedAt"`
	// Latency / TTFT are nanoseconds when CPA provides them.
	Latency int64 `json:"Latency"`
	TTFT    int64 `json:"TTFT"`

	Failure struct {
		StatusCode int    `json:"StatusCode"`
		Body       string `json:"Body"`
	} `json:"Failure"`

	Detail struct {
		InputTokens         int64 `json:"InputTokens"`
		OutputTokens        int64 `json:"OutputTokens"`
		ReasoningTokens     int64 `json:"ReasoningTokens"`
		CachedTokens        int64 `json:"CachedTokens"`
		CacheReadTokens     int64 `json:"CacheReadTokens"`
		CacheCreationTokens int64 `json:"CacheCreationTokens"`
		TotalTokens         int64 `json:"TotalTokens"`
	} `json:"Detail"`
	// ExecutorType là tên kiểu Go của executor CPA đã dùng ("OpenAICompatExecutor",
	// "ClaudeExecutor"…), host gửi ở pluginapi.UsageRecord.ExecutorType.
	//
	// ĐÂY LÀ TRƯỜNG QUYẾT ĐỊNH QUY ƯỚC CACHE, và bản trước bỏ trắng nó.
	//
	// Chỗ cũ khai `Semantics string` kèm chú thích "supplied by CPA". Câu đó SAI:
	// grep `Semantics` và `TokenBreakdown` trong toàn bộ sdk/pluginapi cho 0 kết
	// quả — CPA chưa bao giờ gửi trường ấy. Nên nhánh cache-tách-rời ở
	// ComputeCostScaled vĩnh viễn không chạy, và 100% usage của host bị tính theo
	// một quy ước duy nhất.
	//
	// Cái host THẬT SỰ gửi là Provider + ExecutorType — đúng hai tham số hàm
	// tokenAccountingSemanticsFor của CPA dùng (accounting.go:340). Xem ConventionFor.
	ExecutorType string `json:"ExecutorType"`
	// Semantics là đường VÀO cho người gọi ĐÃ BIẾT quy ước (đường tự đọc thân, nơi
	// quy ước do định dạng khung quyết định). Để trống thì quy ước suy từ
	// Provider + ExecutorType. KHÔNG BAO GIỜ suy từ tên model.
	Semantics string `json:"Semantics"`
}

// Shape đưa bộ số thô của một usage record qua CỔNG PHÂN LOẠI DUY NHẤT.
//
// Mọi tầng tính tiền phải gọi hàm này thay vì đọc rec.Detail.* trực tiếp — đó là
// điều làm quy ước cache chỉ được quyết định ĐÚNG MỘT LẦN cho cả plugin.
func (r UsageRecord) Shape() Shape {
	convention := Convention(r.Semantics)
	switch convention {
	case ConventionSubset, ConventionIndependent, ConventionSeparateReasoning, ConventionUnknown:
		// Người gọi đã nói rõ quy ước; tin họ.
	default:
		// Chưa nói thì suy từ chính hai đầu vào host gửi.
		convention = ConventionFor(r.Provider, r.ExecutorType)
	}
	return Classify(RawTokens{
		InputTokens:         r.Detail.InputTokens,
		OutputTokens:        r.Detail.OutputTokens,
		ReasoningTokens:     r.Detail.ReasoningTokens,
		CachedTokens:        r.Detail.CachedTokens,
		CacheReadTokens:     r.Detail.CacheReadTokens,
		CacheCreationTokens: r.Detail.CacheCreationTokens,
		TotalTokens:         r.Detail.TotalTokens,
	}, convention)
}

// ChargeResult reports what one usage record cost and where it was booked.
type ChargeResult struct {
	CostMicro int64     // price in micro-credit, for display
	UnitSpend int64     // spend in the paying package's dimension
	Charged   []Charged // one entry per package that contributed
	Source    string    // key_quota | wallet | "" when unbilled
	Billed    bool
	RequestID string // resolved by claiming an attempt; empty for an orphan
	AttemptNo int
	// WalletMicro là số VÍ đã trừ thật cho lượt này, quy về micro-credit. Đây là
	// con số cửa kết toán ghi vào money_moved_micro và hoàn lại khi bị nguồn hạng
	// cao thay thế — KHÔNG dùng CostMicro, vì Charge có thể thu được ít hơn (gói
	// cạn, key tắt tràn ví). Phần trừ từ GÓI không nằm ở đây: nó đo bằng đơn vị
	// token/request, không hoàn được qua kênh ví (xem Charged, và Bậc 3).
	WalletMicro int64
	// Uncovered là số đơn vị KHÔNG thu được đồng nào: gói cạn và key tắt tràn ví.
	// Cổng nhận request đáng ra đã chặn, nên đây là bằng chứng một request lọt lưới.
	Uncovered int64
}

// Charge applies one usage record to the key's packages or the owner's wallet.
//
// The order matters: claim the attempt first so the request id is known, then
// settle the hold placed at admission, then charge whatever the hold did not
// cover. Nothing is charged twice because ref_id is unique per attempt.
func Charge(db *store.DB, rec UsageRecord) (ChargeResult, error) {
	return charge(db, rec, chargeTarget{})
}

// chargeTarget nói request nào nhận lượt thu này, KHI NGƯỜI GỌI ĐÃ BIẾT.
//
// Đường của host không biết: pluginapi.UsageRecord không mang request_id, nên nó
// phải claim một attempt để tìm ra (xem chú thích đầu file). Đường TỰ ĐẾM thì
// biết — nó xuất phát từ chính hàng log — và với nó việc claim là SAI, không chỉ
// dư:
//
// Lúc đường tự đếm chạy, attempt của request đó ĐÃ bị claim (usage 0 token của
// host về trước và lấy nó), nên Claim rơi xuống hàng đợi theo key và bắt attempt
// của MỘT REQUEST KHÁC đang chạy trên cùng credential. Hậu quả đo được trên hệ
// thật 2026-09-02: 42 hàng có số tự đếm nằm trên attempt của request khác — hàng
// 83565 mang 289.332 token trong khi attempt của chính nó ghi 72.929, và hàng
// 83572 mang đúng cặp ngược lại; và 178 usage record thu 118.740.500 micro nằm ở
// ref 'usage:orphan:<ms>' không thuộc request nào, nên cờ billed của hàng đã thu
// tiền vẫn đọc ra 0 — đúng badge "chưa thu được" anh Hà bắt.
type chargeTarget struct {
	known     bool
	requestID string
	refID     string
}

// EstimateRefID là khoá chống-trùng của một lần thu trên số TỰ ĐẾM.
//
// Khác hẳn UsageRefID: hàng tự đếm gần như luôn ĐÃ có một usage record của host
// mang ref 'usage:<rid>:1' (0 token, billed 0 — host về nhưng không đọc được số),
// nên dùng chung khuôn đó thì ON CONFLICT(ref_id) DO NOTHING bỏ IM LẶNG hàng thu
// tiền thật và không có lỗi nào để đọc.
func EstimateRefID(requestID string) string {
	return "estimate:" + requestID
}

// ChargeEstimated thu tiền cho số PLUGIN TỰ ĐẾM của một request đã biết.
//
// Đi qua ĐÚNG bậc thang tiền của Charge — giá theo model, hệ số theo credential và
// theo key, settle hold, tràn gói, tràn ví, cờ billed — chỉ bỏ đúng một bước không
// thuộc về nó: đi tìm chủ. Không có đường tính tiền thứ hai.
func ChargeEstimated(db *store.DB, rec UsageRecord, requestID string) (ChargeResult, error) {
	if requestID == "" {
		return ChargeResult{}, fmt.Errorf("charge estimated: request_id is required")
	}
	return charge(db, rec, chargeTarget{
		known: true, requestID: requestID, refID: EstimateRefID(requestID),
	})
}

// chargeContext là phần TIỀN-CHƯA-CHẠM mà charge() và RecordUsageOnly dùng chung:
// chuẩn hoá, định giá, dựng hàng attempt và claim (hoặc ghi orphan). Nó KHÔNG dịch
// chuyển tiền và KHÔNG ghi usage_records — người gọi quyết hai việc đó. Tách ra để
// đường ghi-bằng-chứng không lặp lại logic Claim/orphan vốn là chỗ duy nhất tìm ra
// request_id cho một usage record của host.
type chargeContext struct {
	now                    int64
	rec                    UsageRecord // đã chuẩn hoá
	costRec                UsageRecord // bản dùng để tính tiền (input=0 khi Failed)
	key                    store.Key
	price                  Price
	multiplier             float64
	billable               bool
	priceSnapshotJSON      string
	origin                 string
	revision               string
	multiplierSnapshotJSON string
}

// chargePrefix chạy phần money-free. done=true nghĩa là không còn gì để làm (key
// không tìm thấy → bỏ qua); khi đó out là kết quả người gọi trả nguyên.
func chargePrefix(db *store.DB, rec UsageRecord, target chargeTarget) (chargeContext, ChargeResult, bool, error) {
	out := ChargeResult{}
	now := store.Now()
	normalized, errNormalize := NormalizeAndValidateUsage(rec)
	if errNormalize != nil {
		return chargeContext{}, out, false, errNormalize
	}
	rec = normalized.Record
	// For an upstream-failed attempt, request input is evidence that CPA tried
	// the call, not evidence that the provider served a response. Keep the raw
	// input on the attempt for audit, but exclude it from the default debit. This
	// prevents a 499/5xx with an empty or tiny output from charging the entire
	// prompt. Generated output/reasoning remains billable when present.
	costRec := rec
	if rec.Failed {
		costRec.Detail.InputTokens = 0
		costRec.Detail.CachedTokens = 0
		costRec.Detail.CacheReadTokens = 0
		costRec.Detail.CacheCreationTokens = 0
		costRec.Detail.TotalTokens = rec.Detail.OutputTokens + rec.Detail.ReasoningTokens
	}

	key, errKey := db.Keys().ByID(rec.APIKey)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			log.Printf("[mkp] usage: key %s not found, skipping charge", rec.APIKey)
			return chargeContext{}, out, true, nil
		}
		return chargeContext{}, out, false, fmt.Errorf("lookup key for usage: %w", errKey)
	}

	// Price the call even when it will not be billed: the log shows what it was
	// worth, and a zero-token record still needs its attempt row filled in.
	// Resolution runs admin > synced base > built-in default; an unpriced model
	// costs 0 and is tallied so the pricing page can flag it — never a guessed
	// fallback rate.
	resolved, errResolve := pricing.Resolve(db, rec.Model)
	if errResolve != nil && !errors.Is(errResolve, pricing.ErrUnpriced) {
		return chargeContext{}, out, false, fmt.Errorf("resolve price: %w", errResolve)
	}
	// Legacy usage can arrive without a reservation snapshot. New requests are
	// stopped by PlaceHold before reaching upstream, so preserve legacy rows here.
	price := Price{
		Model: rec.Model, InputPerMtok: resolved.InputPerMtok,
		OutputPerMtok: resolved.OutputPerMtok, ReasoningPerMtok: resolved.ReasoningPerMtok,
		CacheReadPerMtok: resolved.CacheReadPerMtok, CacheWritePerMtok: resolved.CacheWritePerMtok,
		PerCallCredit: resolved.PerCallCredit, HoldMultiplier: resolved.HoldMultiplier,
	}
	// The money figure — and only the money figure — carries the operator's
	// provider markup and the customer's per-key factor. Token counts below stay
	// exactly as the upstream reported them.
	// rec.AuthID là credential CPA đã thực sự gọi ("claude:apikey:fd74e9378020"),
	// nên hệ số theo credential áp đúng lượt gọi đó chứ không áp cả nhà cung cấp.
	multiplier := pricing.EffectiveMultiplier(db, rec.Provider, rec.AuthID, key.ID)
	out.CostMicro = ComputeCostScaled(costRec, price, multiplier)
	// A failed input-only record proves an attempt was measured, but not that any
	// result was served. Preserve its token evidence on the attempt/log while
	// keeping customer billing at zero. Failed partial responses with generated
	// output remain billable for the evidenced portion.
	if !normalized.Billable {
		out.CostMicro = 0
	}
	priceSnapshotJSON := marshalSnapshot(snapshotFromResolved(rec.Model, resolved, multiplier))
	origin, revision := resolved.Origin, resolved.Revision
	multiplierSnapshotJSON := fmt.Sprintf("{\"provider\":%q,\"credential\":%q,\"key\":%q,\"multiplier\":%v}", rec.Provider, rec.AuthID, key.ID, multiplier)

	// RequestedAt là mốc CPA MỞ lượt gọi này (per-attempt), dùng làm khoá ghép
	// usage ↔ attempt vì host không gửi request_id. Convert sang ms; 0 = host
	// không gửi (khi đó Claim rơi về hàng đợi cũ, an toàn).
	var usageStartMs int64
	if !rec.RequestedAt.IsZero() {
		usageStartMs = rec.RequestedAt.UnixMilli()
	}
	usage := store.AttemptUsage{
		Provider:            rec.Provider,
		Model:               rec.Model,
		HTTPStatus:          rec.Failure.StatusCode,
		Outcome:             usageOutcome(rec),
		InputTokens:         rec.Detail.InputTokens,
		OutputTokens:        rec.Detail.OutputTokens,
		ReasoningTokens:     rec.Detail.ReasoningTokens,
		CachedTokens:        rec.Detail.CachedTokens,
		CacheReadTokens:     rec.Detail.CacheReadTokens,
		CacheCreationTokens: rec.Detail.CacheCreationTokens,
		TotalTokens:         rec.Detail.TotalTokens,
		Cost:                out.CostMicro,
		TTFTMs:              nsToMs(rec.TTFT),
		LatencyMs:           nsToMs(rec.Latency),
		EndedAt:             now,
		RequestedAt:         usageStartMs,
	}
	// Lỗi của LƯỢT GỌI này. CPA retry sang credential khác khi một lượt lỗi, nên
	// đây là nơi duy nhất đúng để ghi: mỗi attempt giữ lỗi của chính nó, và hàng
	// request chỉ mang kết quả cuối do request.complete ghi.
	switch {
	case rec.Failed:
		usage.ErrorType = "upstream"
		usage.ErrorCode = logging.ClassifyError("failed", rec.Failure.StatusCode, rec.Failure.Body)
		usage.ErrorMessage = logging.RedactSecrets(logging.ErrorSummary(rec.Failure.Body))
		// THÂN LỖI GỐC của upstream, lưu nguyên văn (đã lọc secret và chặn độ dài).
		//
		// ErrorMessage ở trên là câu ĐÃ TÓM TẮT: ErrorSummary bóc `error.message`
		// ra khỏi vỏ JSON, hoặc lấy <title> khi upstream trả cả trang HTML. Câu đó
		// tốt cho một ô bảng, nhưng nó ĐÃ MẤT phần còn lại — mã lỗi riêng của nhà
		// cung cấp, request-id của họ, trường retry-after, gợi ý xử lý.
		//
		// Cột upstream_body_excerpt tồn tại từ lâu cho đúng việc này nhưng CHƯA BAO
		// GIỜ được ghi: đo trên DB thật 0/14576 lượt gọi có giá trị. Nên bảng "Chuỗi
		// attempt" trong modal chi tiết — chỗ đáng ra đầy đủ nhất về một lượt gọi —
		// không có gì ngoài câu tóm tắt, đúng chỗ Cậu bắt.
		usage.UpstreamBodyExcerpt = logging.CappedBody(rec.Failure.Body)
	}
	// KHÔNG có nhánh "TotalTokens == 0 thì gán mã lỗi".
	//
	// Bản trước gán ErrorType="empty" + ErrorCode=no_tokens cho MỌI lượt gọi về
	// với 0 token, kể cả lượt không hề lỗi. Đó là gộp hai chuyện khác nhau vào
	// một mã:
	//   - upstream thật sự không sinh token nào;
	//   - đường usage của host KHÔNG ĐỌC ĐƯỢC số, dù upstream đã trả nội dung.
	//
	// Chuyện thứ hai có thật và đo được: 38/38 hàng gpt-5.6-sol có tool_calls
	// trong thân đều 0 token, và thân của chúng không chứa khung usage nào — CPA
	// đọc usage theo TỪNG DÒNG (ObserveOpenAIStream → jsonPayload,
	// usage_helpers.go:1152) trong khi khung SSE của gateway đó trải nhiều dòng,
	// nên khung usage bị bỏ im lặng. Cùng file, chính executor đó đã biết chuyện
	// nhiều dòng: nó gom frameData rồi Join("\n") — chỉ có đường đọc usage là
	// không.
	//
	// Cái mã này rồi leo lên hàng log: bậc 1 của resolveFailureCode đọc mã của
	// lượt cuối, và ClassifyFinal biến hàng thành 'failed'. Đo trên hệ thật
	// 2026-09-01: 170 hàng usage_missing, 155 hàng ghi 'failed' với lượt cuối tự
	// báo 'succeeded' và thân đủ nội dung. Client nhận đủ câu trả lời, admin thấy
	// badge đỏ.
	//
	// Một lượt gọi KHÔNG LỖI thì không có mã lỗi. Việc "hàng này thiếu số liệu"
	// là kết luận ở tầng request, và ClassifyFinal đã nói đúng bằng mã
	// usage_missing (bậc 7) — không cần một mã thứ hai ở tầng attempt bịa ra
	// rằng lượt gọi đã lỗi.

	// Claim the attempt intercept_after registered for this credential. This is
	// the only link back to a request id, since the record carries none.
	//
	// KHÔNG claim khi người gọi đã biết chủ: xem chú thích ở chargeTarget. Số của
	// đường tự đếm đi thẳng vào request của nó, và attempt của request đó không bị
	// ghi đè bằng con số suy ra — con số đó thuộc HÀNG REQUEST (cột recovered_*),
	// không thuộc một lượt gọi upstream mà host mới là nguồn duy nhất.
	requestID, attemptNo := target.requestID, 0
	if !target.known {
		claimedRID, claimedNo, claimed, errClaim := db.RequestAttempts().Claim(
			key.ID, rec.AuthID, usage, usageStartMs)
		if errClaim != nil {
			return chargeContext{}, out, false, fmt.Errorf("claim attempt: %w", errClaim)
		}
		if !claimed {
			// Nothing matched: keep the numbers as an orphan row so they stay
			// auditable, and do not settle a hold we cannot identify.
			if errOrphan := db.RequestAttempts().RecordOrphan(key.ID, rec.AuthID, usage, usageStartMs); errOrphan != nil {
				log.Printf("[mkp] record orphan usage: %v", errOrphan)
			}
		}
		requestID, attemptNo = claimedRID, claimedNo
	}
	out.RequestID, out.AttemptNo = requestID, attemptNo
	return chargeContext{
		now: now, rec: rec, costRec: costRec, key: key,
		price: price, multiplier: multiplier, billable: normalized.Billable,
		priceSnapshotJSON: priceSnapshotJSON, origin: origin, revision: revision,
		multiplierSnapshotJSON: multiplierSnapshotJSON,
	}, out, false, nil
}

// charge dịch chuyển tiền cho một usage record: chạy phần chung rồi settle hold,
// tràn gói, tràn ví và ghi usage_records với cost/source/billed thật.
func charge(db *store.DB, rec UsageRecord, target chargeTarget) (ChargeResult, error) {
	ctx, out, done, errPrefix := chargePrefix(db, rec, target)
	if errPrefix != nil || done {
		return out, errPrefix
	}
	now := ctx.now
	rec = ctx.rec
	costRec := ctx.costRec
	key := ctx.key
	priceSnapshotJSON := ctx.priceSnapshotJSON
	origin, revision := ctx.origin, ctx.revision
	multiplierSnapshotJSON := ctx.multiplierSnapshotJSON
	price := ctx.price
	requestID, attemptNo := out.RequestID, out.AttemptNo

	// Rule: charge by tokens, not by hook invocations. A failed attempt always
	// arrives with an empty Detail, so this is also what makes failures free.
	if !ctx.billable {
		if errRecord := recordUsage(db, key, rec, recordInput{
			cost: out.CostMicro, source: "", billed: 0,
			requestID: requestID, attemptNo: attemptNo,
			refID: target.refID, notAttempt: target.known,
		}); errRecord != nil {
			log.Printf("[mkp] record zero-token usage: %v", errRecord)
		}
		return out, nil
	}

	// Which package holds this request's reservation, and what did it hold?
	held, hasHold, errHold := loadHold(db, requestID)
	if errHold != nil {
		return out, errHold
	}
	if hasHold && held.PriceSnapshotJSON != "" {
		if snapshot, errSnapshot := unmarshalSnapshot(held.PriceSnapshotJSON); errSnapshot == nil {
			price = priceFromSnapshot(snapshot)
			priceSnapshotJSON = held.PriceSnapshotJSON
			origin, revision = snapshot.Origin, snapshot.Revision
			multiplier := snapshot.Multiplier
			if multiplier <= 0 {
				multiplier = pricing.EffectiveMultiplier(db, rec.Provider, rec.AuthID, key.ID)
				snapshot.Multiplier = multiplier
				updated := marshalSnapshot(snapshot)
				if _, errUpdate := db.SQL().Exec(`UPDATE reservations SET price_snapshot_json = ? WHERE reservation_id = ? AND price_snapshot_json = ?`, updated, requestID, held.PriceSnapshotJSON); errUpdate == nil {
					priceSnapshotJSON = updated
				}
			}
			out.CostMicro = ComputeCostScaled(costRec, price, multiplier)
		}
	}

	// Spend is expressed per window dimension now: the AND-gated group debits
	// every member window in its own unit. UnitSpend keeps the primary
	// (credit) figure for reporting.
	dimensions := holdDimensions(db, held, key.ID, now)
	out.UnitSpend = unitSpendFor(dimensions.primary, rec.Shape(), out.CostMicro)

	if hasHold && held.Source == SourceWallet {
		return chargeWallet(db, key, rec, held, out, now, target)
	}

	// Settle the hold against the window(s) that reserved it. A multi-window
	// hold settles every member in its own dimension; SettleWindows converts
	// the usage record into each dimension's units.
	settledUnits := int64(0)
	// settledInOwnUnits: hold nhiều cửa sổ đã settle TRỌN VẸN, mỗi cửa sổ trong
	// đơn vị của chính nó. Applied của nó KHÔNG cùng thang với out.UnitSpend
	// (micro-credit), nên không được trừ hai số đó cho nhau.
	// Hold nhiều cửa sổ được settle theo đơn vị của TỪNG cửa sổ, nên out.UnitSpend
	// (micro-credit) không bao giờ so được với settledUnits. Đặt cờ theo HÌNH DẠNG
	// của hold, không theo việc lần này có settle được hay không — lần hai của
	// cùng một request cũng phải giữ nguyên kết luận đó.
	settledInOwnUnits := hasHold && dimensions.multi
	// holdWasReleased: hold của lượt này đã bị HOÀN trước khi usage tới. Xảy ra
	// khi client ngắt giữa đường hoặc janitor dọn hold treo quá 15 phút. Token
	// thì upstream đã tiêu thật, nên hạn mức đang THIẾU và phải trừ lại.
	//
	// Hold đã 'settled' KHÔNG vào đây: nó đã trừ xong, trừ lại là tính hai lần.
	holdWasReleased := false
	if hasHold {
		if dimensions.multi {
			settled, errSettle := SettleWindows(db, requestID, key.ID, rec, out.CostMicro, now)
			if errSettle != nil {
				return out, errSettle
			}
			out.Charged = append(out.Charged, settled.Charged...)
			settledUnits = settled.Applied
			holdWasReleased = settled.HoldWasReleased
		} else {
			settled, errSettle := settleHoldIn(db, requestID, key.ID, out.UnitSpend,
				dimensions.primary, now)
			if errSettle != nil {
				return out, errSettle
			}
			out.Charged = append(out.Charged, settled.Charged...)
			settledUnits = settled.Applied
			holdWasReleased = settled.HoldWasReleased
		}
	}

	// Hold đã hoàn mà token vẫn tiêu: trừ lại theo ĐÚNG đơn vị của từng cửa sổ,
	// giống hệt đường settle bình thường. Không dùng out.UnitSpend (micro-credit)
	// cho cửa sổ đo bằng request/token — đó chính là phép trộn đơn vị đã gây lỗi
	// vòng trước.
	if holdWasReleased {
		recharged, errRecharge := rechargeAfterRelease(db, held, requestID, key.ID, rec.Shape(), out.CostMicro, now)
		if errRecharge != nil {
			log.Printf("[mkp] tru lai sau khi hold bi hoan: %v", errRecharge)
		} else if len(recharged.Charged) > 0 {
			out.Charged = append(out.Charged, recharged.Charged...)
			settledUnits = recharged.Applied
			settledInOwnUnits = true
		}
	}

	// Hold đã 'settled' từ trước: lượt gọi này đã được ghi nhận đủ. Không spill
	// thêm, nếu không mỗi lần usage record về lại là một lần trừ nữa.
	holdAlreadyAccounted := false
	if hasHold {
		if current, ok, errCurrent := loadHold(db, requestID); errCurrent == nil && ok {
			holdAlreadyAccounted = current.Status == "settled" && settledUnits == 0 && !holdWasReleased
		}
	}

	// Chỉ trừ khi hai số CÙNG đơn vị: nhánh một cửa sổ có UnitSpend và Applied
	// cùng dimension. Nhánh nhiều cửa sổ đã xong, remaining phải là 0.
	remaining := int64(0)
	if !settledInOwnUnits && !holdAlreadyAccounted {
		remaining = out.UnitSpend - settledUnits
	}
	// Phần trừ NGOÀI settle, theo dõi riêng: settledUnits đã gồm mọi thứ settle trừ,
	// nên chỉ nhánh spill dưới đây là phần cần cộng thêm vào charged_units.
	var spilledOutsideSettle []Charged
	if remaining > 0 {
		// One request is served by ONE package. The settle above already drained
		// the paying package's lines as far as they go, so anything left over must
		// skip that package rather than be taken from it a second time through the
		// generic chain walk — which is what the un-excluded ConsumePackages did,
		// double-charging the lines that had just been settled.
		spill, uncovered, errSpill := consumePackages(db, key.ID, remaining, now,
			holdGroupID(db, held, hasHold))
		if errSpill != nil {
			return out, errSpill
		}
		out.Charged = append(out.Charged, spill...)
		spilledOutsideSettle = append(spilledOutsideSettle, spill...)

		if uncovered > 0 {
			// Packages could not cover it all. Overflow to the wallet when the key
			// opted in; otherwise the excess is unbilled and logged loudly — the
			// admission gate is what should have stopped this request.
			if key.OverflowToWallet {
				if errWallet := debitWallet(db, key, uncovered, requestID, attemptNo,
					target.refID); errWallet != nil {
					log.Printf("[mkp] overflow wallet debit: %v", errWallet)
				} else {
					out.Source = SourceWallet
					// Tràn ví đo bằng micro-credit (out.UnitSpend là credit khi
					// dimension chính là credit; nhánh này chỉ chạy cho phần cost chưa
					// được gói phủ), nên uncovered CHÍNH LÀ số micro đã trừ ví.
					out.WalletMicro += uncovered
				}
			} else {
				out.Uncovered += uncovered
				log.Printf("[mkp] key %s: %d units unbilled (packages exhausted, overflow off)",
					key.ID, uncovered)
			}
		}
	}

	// Hold đã settle = quota ĐÃ bị trừ (PlaceHold trừ ngay lúc nhận request).
	// Không có nó thì mọi request "vừa đủ hold" bị ghi là chưa tính tiền, và mọi
	// thống kê lọc billed=1 đứng im — đúng lỗi trang tổng quan đã gặp.
	settledFromQuota := settledUnits > 0 && (!hasHold || held.Source != SourceWallet)
	if holdWasReleased && len(out.Charged) > 0 {
		settledFromQuota = true
	}
	// Hold đã 'settled' ở lượt TRƯỚC: quota đã bị trừ rồi, nên usage record của
	// lượt này vẫn là "đã thu" — settledUnits=0 chỉ nói "lần này không trừ thêm".
	// Không có dòng này thì request nhiều lượt (retry) có lượt sau mang token mà
	// bảng log dán nhãn "chưa thu được" dù tiền đã tính đủ.
	if holdAlreadyAccounted && hasHold && held.Source != SourceWallet {
		settledFromQuota = true
	}
	out.Source = chargeSource(out, settledFromQuota)
	out.Billed = settledFromQuota || len(out.Charged) > 0 || out.Source == SourceWallet
	billed := 0
	if out.Billed {
		billed = 1
	}
	// Gói nào trả: ưu tiên gói đã ghi nhận trong Charged, nếu không thì gói mà
	// reservation gán cho. Bỏ trống làm usage_records mất đường quy về gói.
	packageID := ""
	if len(out.Charged) > 0 {
		packageID = out.Charged[0].PackageID
	} else if hasHold {
		packageID = held.PackageID
		if packageID == "" {
			if rows, errRows := loadReservationPackages(db, requestID); errRows == nil && len(rows) > 0 {
				packageID = rows[0].keyPackageID
			}
		}
	}
	// SỐ ĐƠN VỊ ĐÃ TRỪ.
	//
	// KHÔNG cộng settledUnits với out.Charged: settle trả về Applied vốn ĐÃ GỒM mọi
	// entry nó đẩy vào Charged (xem settlePerWindow và settleSinglePackage — mỗi lần
	// append vào Charged đều kèm một `out.Applied += ...`). Cộng hai số đó là đếm
	// cùng một lần trừ hai lượt.
	//
	// Đo trên hệ thật 2026-09-06 sau khi cột này lên: gói kpkg_bvirh4n4l2grbw73 đo
	// bằng REQUEST, nên mỗi request phải trừ đúng 1 đơn vị — mà 456 request ghi 2 và
	// 16 request ghi 4. Chính phép cộng này, không phải một lần trừ thật thứ hai:
	// used_amount của gói không hề tăng theo con số đó.
	//
	// settledUnits là tổng cuối cùng theo đơn vị của gói. Phần spill NGOÀI settle
	// (nhánh remaining > 0 ở dưới) mới là phần settle chưa biết, nên chỉ phần đó
	// được cộng thêm.
	chargedUnits := settledUnits
	for _, entry := range spilledOutsideSettle {
		chargedUnits += entry.Amount
	}
	if errRecord := recordUsage(db, key, rec, recordInput{
		cost: out.CostMicro, source: out.Source, billed: billed,
		requestID: requestID, attemptNo: attemptNo, packageID: packageID,
		refID: target.refID, notAttempt: target.known, chargedUnits: chargedUnits,
		priceSnapshot: priceSnapshotJSON, origin: origin, revision: revision, multiplierSnapshot: multiplierSnapshotJSON,
	}); errRecord != nil {
		log.Printf("[mkp] record usage: %v", errRecord)
	}
	return out, nil
}

// RecordUsageOnly ghi MỘT hàng bằng chứng per-attempt mà KHÔNG chuyển tiền.
//
// Đây là vai mới của usage.handle sau khi request.complete thành cửa chốt tiền duy
// nhất: host về mang số token thật của từng lượt gọi, plugin ghi lại đúng số đó để
// đối chiếu và để trang thống kê có hàng per-attempt, nhưng cost/source/billed để
// TRỐNG — cửa kết toán ở complete mới dán vào (PasteUsageSettlement). Không settle
// hold, không trừ gói, không trừ ví.
//
// Dùng chung chargePrefix với charge() nên logic Claim/orphan — chỗ duy nhất tìm ra
// request_id cho một record không mang id — không bị lặp. ChargeResult.CostMicro trả
// về là GIÁ host-would-be, CHỈ để handleUsage đối chiếu với số đã chốt, KHÔNG ghi
// vào hàng.
func RecordUsageOnly(db *store.DB, rec UsageRecord) (ChargeResult, error) {
	ctx, out, done, errPrefix := chargePrefix(db, rec, chargeTarget{})
	if errPrefix != nil || done {
		return out, errPrefix
	}
	if errRecord := recordUsage(db, ctx.key, ctx.rec, recordInput{
		cost: 0, source: "", billed: 0,
		requestID: out.RequestID, attemptNo: out.AttemptNo,
		priceSnapshot: ctx.priceSnapshotJSON, origin: ctx.origin, revision: ctx.revision,
		multiplierSnapshot: ctx.multiplierSnapshotJSON,
	}); errRecord != nil {
		log.Printf("[mkp] record usage-only: %v", errRecord)
	}
	return out, nil
}

// holdGroupID names the package that paid for this request, so the spill path can
// skip it. Empty when there was no key-quota hold, which lets the spill use the
// whole chain — there is nothing to double-charge.
func holdGroupID(db *store.DB, held heldReservation, hasHold bool) string {
	if !hasHold || held.PackageID == "" {
		return ""
	}
	return groupIDOf(db, held.PackageID)
}

// chargeWallet handles the case where admission reserved from the wallet: the
// hold is in micro-credit, so the settle compares against cost, not units.
func chargeWallet(db *store.DB, key store.Key, rec UsageRecord, held heldReservation,
	out ChargeResult, now int64, target chargeTarget) (ChargeResult, error) {
	settled, errSettle := SettleHold(db, out.RequestID, key.ID, out.CostMicro, now)
	if errSettle != nil {
		return out, errSettle
	}
	if extra := out.CostMicro - settled.Applied; extra > 0 {
		if errDebit := debitWallet(db, key, extra, out.RequestID, out.AttemptNo,
			target.refID); errDebit != nil {
			log.Printf("[mkp] wallet extra debit: %v", errDebit)
		}
	}
	out.Source = SourceWallet
	out.Billed = true
	// Ví đo bằng micro-credit và cả request này trừ từ ví: số tiền ròng đã dịch
	// chuyển là out.CostMicro (hold đặt lúc nhận + phần trừ thêm, hoặc trừ hoàn khi
	// hold thừa).
	out.WalletMicro = out.CostMicro
	// Ví đo bằng micro-credit, nên "đơn vị đã trừ" ở đây CHÍNH LÀ số tiền: hold đã
	// dùng cộng phần trừ thêm. Cùng thang, không phải phép đổi đơn vị.
	if errRecord := recordUsage(db, key, rec, recordInput{
		cost: out.CostMicro, source: SourceWallet, billed: 1,
		requestID: out.RequestID, attemptNo: out.AttemptNo,
		refID: target.refID, notAttempt: target.known, chargedUnits: out.CostMicro,
	}); errRecord != nil {
		log.Printf("[mkp] record wallet usage: %v", errRecord)
	}
	return out, nil
}

// debitWallet takes micro-credit from the owner using a deterministic ref_id, so
// a replayed usage record cannot debit twice.
//
// refID rỗng thì suy ra từ (requestID, attemptNo). Đường tự đếm truyền khoá riêng
// của nó (EstimateRefID) để dòng sổ ví nói đúng lượt thu nào đã trừ — không đội
// khoá của một lượt gọi upstream mà nó không thuộc về.
func debitWallet(db *store.DB, key store.Key, amount int64, requestID string,
	attemptNo int, refID string) error {
	if amount <= 0 {
		return nil
	}
	user, errUser := db.Users().ByID(key.UserID)
	if errUser != nil {
		return fmt.Errorf("load user for wallet: %w", errUser)
	}
	if !user.CanSpend(amount) {
		return fmt.Errorf("insufficient wallet for %s: need %d, have %d",
			user.ID, amount, user.Balance)
	}
	if refID == "" {
		refID = UsageRefID(requestID, attemptNo)
	}
	if _, errAdjust := db.Users().AdjustBalance(user.ID, -amount, store.ReasonUsage,
		refID, "system", key.ID); errAdjust != nil {
		return fmt.Errorf("debit wallet: %w", errAdjust)
	}
	return nil
}

// UsageRefID builds the deterministic reference that makes a charge idempotent.
// Records that cannot be correlated fall back to a per-attempt-less id, which is
// still stable for a given request.
func UsageRefID(requestID string, attemptNo int) string {
	if requestID == "" {
		return fmt.Sprintf("usage:orphan:%d", store.Now())
	}
	return fmt.Sprintf("usage:%s:%d", requestID, attemptNo)
}

// holdDimensions reports which unit(s) a spend is measured in. With a
// multi-window reservation there is no single dimension: every window debits in
// its own, and primary stays credit for the wallet/reporting path.
func holdDimensions(db *store.DB, held heldReservation, keyID string, now int64) struct {
	primary string
	multi   bool
} {
	res := struct {
		primary string
		multi   bool
	}{primary: store.DimensionCredit}
	rows, errRows := loadReservationPackages(db, held.RequestID)
	if errRows == nil && len(rows) > 1 {
		res.multi = true
		return res
	}
	if held.PackageID != "" {
		if pkg, errPkg := db.KeyPackages().ByID(held.PackageID); errPkg == nil {
			res.primary = pkg.Dimension
			return res
		}
	}
	if groups, errGroups := db.PackageGroups().EligibleGroups(keyID, now); errGroups == nil && len(groups) > 0 {
		res.primary = groups[0].Members[0].Dimension
	}
	return res
}

// SettleWindows settles a multi-window hold: each window's spend is the usage
// record converted into that window's dimension.
func SettleWindows(db *store.DB, requestID, keyID string, rec UsageRecord, costMicro int64, now int64) (SettleOutcome, error) {
	out := SettleOutcome{}
	if requestID == "" {
		return out, nil
	}
	// Cùng chốt mà settleHoldIn đã có: hold không còn 'open' thì KHÔNG được
	// settle. Thiếu chốt này, một hold vừa bị Release (request.complete tới
	// trước usage.handle) vẫn bị đánh dấu settled và bị trừ/hoàn lần nữa —
	// đúng cái làm 59 reservation trên DB thật vừa 'released' vừa settled=1.
	held, hasHold, errHold := loadHold(db, requestID)
	if errHold != nil {
		return out, errHold
	}
	if !hasHold || held.Status != "open" {
		out.HoldWasReleased = hasHold && held.Status == "released"
		return out, nil
	}
	rows, errRows := loadReservationPackages(db, requestID)
	if errRows != nil {
		return out, errRows
	}
	shape := rec.Shape()
	for _, row := range rows {
		spend := unitSpendFor(row.dimension, shape, costMicro)
		if spend >= row.amount {
			out.Applied += row.amount
			extra := spend - row.amount
			if extra > 0 {
				taken, errConsume := db.KeyPackages().Consume(row.keyPackageID, extra)
				if errConsume != nil {
					log.Printf("[mkp] settle windows extra %s: %v", row.keyPackageID, errConsume)
				} else if taken > 0 {
					out.Charged = append(out.Charged, Charged{PackageID: row.keyPackageID, Amount: taken})
					out.Applied += taken
				}
			}
		} else {
			refund := row.amount - spend
			out.Applied += spend
			if errRefund := db.KeyPackages().Refund(row.keyPackageID, refund); errRefund != nil {
				log.Printf("[mkp] settle windows refund %s: %v", row.keyPackageID, errRefund)
			}
		}
		if _, errExec := db.SQL().Exec(
			`UPDATE reservation_packages SET settled = 1 WHERE reservation_id = ? AND key_package_id = ?`,
			requestID, row.keyPackageID); errExec != nil {
			log.Printf("[mkp] settle windows mark: %v", errExec)
		}
	}
	// Mark the reservation itself settled, guarded like SettleHold.
	if _, errExec := db.SQL().Exec(
		`UPDATE reservations SET status = 'settled' WHERE reservation_id = ? AND status = 'open'`,
		requestID); errExec != nil {
		return out, fmt.Errorf("mark reservation settled: %w", errExec)
	}
	if errMark := db.KeyPackages().MarkStates(keyID, now); errMark != nil {
		log.Printf("[mkp] settle windows mark states: %v", errMark)
	}
	out.Settled = true
	return out, nil
}

// unitSpendFor converts a usage record into the given dimension.
func unitSpendFor(dimension string, shape Shape, costMicro int64) int64 {
	switch dimension {
	case store.DimensionToken:
		// Shape.Total, KHÔNG rec.Detail.TotalTokens: đường tự đọc/ước lượng dựng
		// UsageRecord với Detail rỗng và chỉ mang Shape đã phân loại. Đọc Detail ở đó
		// ra 0 token — gói token bị tính 0. Shape là con số duy nhất mọi tầng sau
		// cổng phân loại được phép đọc (xem ComputeCostOfShape).
		return shape.Total
	case store.DimensionRequest:
		// Một request là một đơn vị khi nó đã phục vụ; Billable() > 0 chính là bằng
		// chứng đó. Trả 0 cho shape rỗng để phép trừ CHÊNH (đơn vị mới trừ đơn vị cũ)
		// ra đúng 1 ở lần chốt đầu và 0 khi cùng request chốt lại (retry) cùng đơn vị.
		if shape.Billable() > 0 {
			return 1
		}
		return 0
	default:
		return costMicro
	}
}

// chargeSource nói tiền ra từ đâu. settledFromQuota là trường hợp hold của hạn
// mức key đã settle: không có entry nào trong Charged (hold vừa đủ) nhưng quota
// vẫn bị trừ, nên nguồn vẫn là key_quota — bỏ sót nó làm cột source rỗng và
// mọi báo cáo theo nguồn đều lệch.
func chargeSource(out ChargeResult, settledFromQuota bool) string {
	if out.Source != "" {
		return out.Source
	}
	if len(out.Charged) > 0 || settledFromQuota {
		return SourceKeyQuota
	}
	return ""
}

func usageOutcome(rec UsageRecord) string {
	if rec.Failed {
		return "failed"
	}
	return "succeeded"
}

func nsToMs(ns int64) int64 {
	if ns <= 0 {
		return 0
	}
	return ns / 1_000_000
}

// recordInput bundles the accounting fields of one usage row.
type recordInput struct {
	cost      int64
	source    string
	billed    int
	requestID string
	attemptNo int
	packageID string
	// notAttempt: hàng usage này KHÔNG thuộc một lượt gọi upstream nào, nên nó ghi
	// attempt_no = 0 thay vì bị attemptOrOne nâng lên 1.
	//
	// VÌ SAO PHẢI PHÂN BIỆT: attempt_no là SỐ THỨ TỰ của một lượt gọi upstream thật,
	// và một hàng usage của đường tự đếm chưa từng có lượt gọi nào — nó sinh ra từ
	// chính hàng log. Cho nó đội attempt_no = 1 là khai rằng nó thuộc lượt gọi thứ
	// nhất, nên mọi chỗ đọc theo CẶP (request_id, attempt_no) sẽ trộn con số suy ra
	// với con số host đo được: bảng lượt gọi ở trang user hiện hai hàng cùng số 1,
	// và một vòng tổng hợp bất kỳ viết về sau sẽ cộng cả hai vào một lượt.
	//
	// Hai vòng dọn từng đọc theo cặp này (RebuildAttemptTotalsFromUsage rồi
	// ReaggregateRequestLogs) đã bị XOÁ cùng janitor, nên hôm nay vế này là vế
	// PHÒNG. Nó vẫn phải ở lại: nó không phải một vòng sửa dữ liệu, nó là việc ghi
	// đúng ngay từ đầu — đúng cái mà chỗ này đang đòi.
	//
	// attempt_no = 0 an toàn vì nó chưa từng thuộc về một lượt gọi có chủ: Register
	// đánh số từ 1, và 263/263 hàng attempt_no=0 trên hệ thật đều là hàng orphan
	// (request_id NULL), nên không cặp nào khớp.
	notAttempt bool
	// refID ghi đè khoá chống-trùng khi lời gọi có một khoá riêng. Rỗng thì dùng
	// UsageRefID(requestID, attemptNo) như cũ.
	//
	// Cần cho đường TỰ ĐẾM: hàng đó đã có một usage record của host (0 token,
	// billed 0) mang đúng ref 'usage:<rid>:<no>', nên ON CONFLICT DO NOTHING sẽ
	// bỏ IM LẶNG hàng thu tiền thật. Đo trên hệ thật 2026-09-02: 178 hàng thu
	// 118.740.500 micro nằm ở ref 'usage:orphan:<ms>' không thuộc request nào,
	// nên cờ billed của chính hàng đó đọc ra 0 — badge "chưa thu được" trên một
	// request đã thu đủ tiền.
	refID string
	// chargedUnits là SỐ ĐƠN VỊ đã thật sự trừ vào gói cho hàng usage này — đơn vị
	// của gói trả tiền (credit, token, hay request), không phải micro-credit.
	//
	// VÌ SAO PHẢI GHI, KHÔNG SUY LẠI: cost và số đơn vị là hai thang khác nhau. Với
	// gói dimension='request' một lượt gọi trừ đúng 1 đơn vị bất kể tiền là 394.000
	// hay 1.302.435 micro. Và consumePackages có thể chỉ phủ được MỘT PHẦN (gói hết
	// chỗ giữa đường), nên con số thật đã lấy chỉ có chính lúc lấy mới biết.
	//
	// Vế hoàn ngược (bước còn lại của việc sửa thu-hai-lần) phải hoàn về ĐÚNG số đã
	// lấy. Suy lại từ dimension là dựng một con số rồi hoàn theo nó.
	chargedUnits       int64
	priceSnapshot      string
	origin             string
	revision           string
	multiplierSnapshot string
}

func recordUsage(db *store.DB, key store.Key, rec UsageRecord, in recordInput) error {
	status := "ok"
	if rec.Failed {
		status = "failed"
	}
	refID := in.refID
	if refID == "" {
		refID = UsageRefID(in.requestID, in.attemptNo)
	}
	attemptNo := attemptOrOne(in.attemptNo)
	if in.notAttempt {
		attemptNo = 0
	}
	_, errExec := db.SQL().Exec(`
		INSERT INTO usage_records (
			key_id, user_id, provider, model, requested_name, upstream_account,
			input_tokens, output_tokens, reasoning_tokens, cached_tokens,
			cache_read_tokens, cache_creation_tokens,
			cost, source, billed, client_request_id, request_id, ref_id,
			key_package_id, attempt_no, status, failure_status_code,
			ttft_ms, latency_ms, created_at, price_snapshot_json, pricing_origin,
			pricing_revision, multiplier_snapshot_json, charged_units
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(ref_id) DO NOTHING`,
		key.ID, key.UserID, rec.Provider, rec.Model, rec.Alias, rec.AuthID,
		rec.Detail.InputTokens, rec.Detail.OutputTokens, rec.Detail.ReasoningTokens,
		rec.Detail.CachedTokens, rec.Detail.CacheReadTokens, rec.Detail.CacheCreationTokens,
		in.cost, nullIfEmpty(in.source), in.billed,
		nullIfEmpty(in.requestID), nullIfEmpty(in.requestID), refID,
		nullIfEmpty(in.packageID), attemptNo, status,
		nullInt64(int64(rec.Failure.StatusCode)),
		nullInt64(nsToMs(rec.TTFT)), nullInt64(nsToMs(rec.Latency)), store.Now(),
		nullIfEmpty(in.priceSnapshot), nullIfEmpty(in.origin), nullIfEmpty(in.revision),
		nullIfEmpty(in.multiplierSnapshot), in.chargedUnits)
	if errExec != nil {
		return fmt.Errorf("insert usage_records: %w", errExec)
	}
	return nil
}

func attemptOrOne(n int) int {
	if n <= 0 {
		return 1
	}
	return n
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt64(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}
