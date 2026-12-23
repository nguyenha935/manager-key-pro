package request

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// noChange là câu trả lời "không sửa gì" cho các hook chỉ đọc.
var noChange = []byte(`{}`)

// maxExcerpt là trần của bản chụp nội dung đem lưu.
const maxExcerpt = 32 * 1024

// Admit chạy ở hook request.intercept_before. Đây là cổng DUY NHẤT chặn được
// một request, nên mọi phép canh nằm ở đây, theo đúng thứ tự này:
//
//	key tồn tại và còn hiệu lực
//	chủ key còn hoạt động
//	model nằm trong danh sách cho phép của key
//	máy chủ có phục vụ model đó không
//	địa chỉ gọi
//	số lượt mỗi phút
//	lượt đếm token thì dừng ở đây, không giữ chỗ, chờ câu trả lời
//	giá của model
//	giữ chỗ hạn mức hoặc ví
//
// Thứ tự không tuỳ tiện: phép canh rẻ và chắc chắn đứng trước phép canh đắt,
// và phép giữ chỗ đứng cuối vì nó là phép duy nhất đụng vào tiền.
func (e *Engine) Admit(payload []byte) ([]byte, error) {
	var in InterceptPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return noChange, nil
	}
	if in.RequestID == "" {
		return noChange, nil
	}
	kq := e.admit(in)
	switch {
	case kq.refused != nil:
		return terminate(kq.refused.HTTPStatus, string(kq.refused.Code),
			kq.refused.Message, kq.refused.RetryAfter)
	case kq.scope != nil:
		return scopeResponse(*kq.scope)
	}
	return noChange, nil
}

// admitResult là kết quả của cổng nhận, trước khi dịch sang câu trả lời của
// một người gọi cụ thể. Ba lối ra loại trừ nhau: từ chối, nhận kèm phạm vi
// gói, hoặc không phải việc của plugin (cả hai con trỏ rỗng).
type admitResult struct {
	refused *Decision
	scope   *Scope
	// keyErr là lỗi đọc key. Máy chủ coi nó là "không phải việc của plugin",
	// nhưng đường embeddings không có máy chủ nào phía sau để lo thay.
	keyErr error
}

// AdmitDirect chạy cổng nhận cho một request KHÔNG đi qua máy chủ, tức lượt
// embeddings mà chính plugin phục vụ. Cùng chuỗi phép canh, cùng phép giữ
// chỗ, cùng hàng request như Admit; chỉ khác chỗ câu trả lời đi về.
//
// Admitted=false và Refusal=nil nghĩa là key không phải của plugin, hoặc đọc
// key lỗi (KeyErr). Người gọi phải từ chối cả hai: không có máy chủ nào phía
// sau để xác thực thay.
func (e *Engine) AdmitDirect(in InterceptPayload) Admission {
	kq := e.admit(in)
	out := Admission{Refusal: kq.refused, KeyErr: kq.keyErr}
	if kq.scope != nil {
		out.Admitted, out.Scope = true, *kq.scope
	}
	return out
}

// Admission là câu trả lời của AdmitDirect.
type Admission struct {
	Admitted bool
	Scope    Scope
	Refusal  *Decision
	KeyErr   error
}

func (e *Engine) admit(in InterceptPayload) admitResult {
	key, found, err := e.keyOf(in)
	if err != nil {
		// Lỗi đọc tạm thời KHÔNG chặn: chặn ở đây biến một lần nghẽn cơ sở dữ
		// liệu thành mất toàn bộ lưu lượng.
		logf("không đọc được key ở cổng vào: %v", err)
		return admitResult{keyErr: err}
	}
	if !found {
		// Không phải request của plugin này. Máy chủ tự lo.
		return admitResult{}
	}

	at := store.Now()
	path := metaString(in.Metadata, metaRequestPath)
	kind := KindFromPath(path)

	// Tên model do khách gõ, nên có trần ngay tại đây, trước khi nó được ghi
	// hay được tra giá ở bất kỳ đâu. Không có trần thì một key đã tắt vẫn ghi
	// được 40 MB mỗi lần bị từ chối, và phép dựng tên gần giống của bảng giá
	// tốn bộ nhớ theo bình phương độ dài tên.
	tênQuáDài := len(in.Model) > maxModelName || len(in.RequestedModel) > maxModelName
	in.Model, in.RequestedModel = capAt(in.Model, maxModelName), capAt(in.RequestedModel, maxModelName)

	// Giải tên nguỵ trang TRƯỚC MỌI PHÉP CANH, và đây là vị trí bắt buộc chứ
	// không phải vị trí tiện. Danh sách cho phép của key khớp wildcard hậu tố
	// trên tên thô, nên một tên nguỵ trang lọt qua đây là một key khai
	// ["claude-*"] gọi được mọi model.
	requested, cloakedRequested := Uncloak(firstNonEmpty(in.RequestedModel, in.Model))
	served, cloakedServed := Uncloak(firstNonEmpty(in.Model, in.RequestedModel))
	cloaked := ""
	if cloakedServed {
		cloaked = firstNonEmpty(in.Model, in.RequestedModel)
	} else if cloakedRequested {
		cloaked = firstNonEmpty(in.RequestedModel, in.Model)
	}

	// Embeddings đo phần chữ của input chứ không đo cả thân: câu ngắn thì khung
	// JSON chiếm gần hết thân, xem tokens.MeasureEmbeddingInput.
	//
	// Lượt Live KHÔNG ĐO GÌ, và đó là chủ đích. Thân của nó chỉ là khung mở
	// lượt (setup, hoặc khung đầu tiên của lượt), không phải chiều vào của
	// lượt: Google tính lại cả ngữ cảnh của phiên ở mỗi lượt (đo được 548 rồi
	// 593 token) trong khi khung mở lượt hai chỉ vài chục ký tự, và âm thanh
	// trực tiếp tới thành nhiều khung. Đo khung ấy thì một lượt đứt trước khi
	// nhà cung cấp khai số bị ước lượng chiều vào từ độ dài của nó, tức một
	// con số bịa. Không đo thì không có gì để ước lượng.
	do := tokens.MeasureBody
	switch kind {
	case KindEmbed:
		do = tokens.MeasureEmbeddingInput
	case KindRerank:
		do = func(b []byte) tokens.BodySize {
			if sz, ok := tokens.MeasureRerankInput(b); ok {
				return sz
			}
			return tokens.MeasureBody(b)
		}
	case KindLive:
		do = func([]byte) tokens.BodySize { return tokens.BodySize{} }
	}
	var kichCo tokens.BodySize
	if in.PreMeasured != nil {
		kichCo = *in.PreMeasured
	} else {
		kichCo = do(in.Body)
	}
	f := &flow{
		RequestID:     in.RequestID,
		TraceID:       in.TraceID,
		KeyID:         key.ID,
		UserID:        key.UserID,
		Kind:          kind,
		SourceFormat:  in.SourceFormat,
		Stream:        in.Stream,
		Model:         requested,
		ModelResolved: served,
		ModelCloaked:  cloaked,
		LogMode:       e.logModeFor(key),
		StartedAt:     at,
		// Số ký tự của phần CHỮ, đã trừ tệp đính kèm dán base64. Xem
		// tokens.BodySize: đếm cả ảnh thì một cuộc trò chuyện có ảnh 436.372
		// ký tự bị ước lượng lệch +256%.
		RequestBytes: kichCo.Bytes,
		RequestChars: kichCo.Chars,
		// Cùng MỘT lượt quét cho cả ba số. Phép hỏi cũ dựng hai bản chép của
		// toàn bộ thân bằng string(body) để tìm chuỗi, trên thân thật gần 1 MB,
		// ở đường nóng của mỗi request.
		HasCacheControl:  kichCo.HasCacheControl,
		AttachmentChars:  kichCo.AttachmentChars,
		Images:           kichCo.Images,
		ImageTokens:      kichCo.ImageTokens,
		Multiplier:       1,
		OverflowToWallet: key.OverflowToWallet,
	}

	// Key hết hạn được đóng dấu ngay, để lần sau không phải tính lại. Chỉ ĐÓNG
	// DẤU thôi: quyết định chặn thuộc về chuỗi cổng ngay dưới, nơi thứ tự giữa
	// "hết hạn" và "bị tắt" được khai đúng một lần.
	if key.Expired(at) {
		if err := keys.SetStatus(e.DB, key.ID, keys.StatusExpired); err != nil {
			logf("đóng dấu key hết hạn %s: %v", key.ID, err)
		}
		key.Status = keys.StatusExpired
	}

	if tênQuáDài {
		return e.refuse(f, in, Decision{Code: outcome.CodeModelNotServed,
			Message: fmt.Sprintf("tên model dài quá %d ký tự", maxModelName), HTTPStatus: 400})
	}
	if pricing.Convoluted(requested) || (served != requested && pricing.Convoluted(served)) {
		return e.refuse(f, in, Decision{Code: outcome.CodeModelNotServed,
			Message: "tên model không hợp lệ", HTTPStatus: 400})
	}

	decision := e.Gate.Check(GateInput{
		Key: key, Kind: kind, Model: f.Model, ResolvedModel: f.ModelResolved,
		ClientIP: e.trustedClientIP(in.Headers), IsCount: kind == KindCount,
	})
	if !decision.Allowed {
		return e.refuse(f, in, decision)
	}

	// MỞ HÀNG LOG HỎNG THÌ CHẶN, không phục vụ chùa.
	//
	// Bản trước ghi nhật ký rồi cho qua. Hệ quả: request được phục vụ, không
	// giữ chỗ, không hàng trong requests, không chốt tiền — tức một lượt gọi
	// thật đi ra nhà cung cấp mà hệ này không biết gì cả. Nhánh ngay dưới đây
	// (không đọc được sổ hạn mức) chặn với 503 và có chú thích ghi rõ đó là
	// chiều an toàn có chủ đích; nhánh này thì không có chú thích nào, nên nó
	// là một chỗ sót chứ không phải một quyết định.
	if err := e.open(f, in, e.trustedClientIP(in.Headers), path); err != nil {
		logf("mở request %s: %v", in.RequestID, err)
		return e.refuse(f, in, Decision{Code: outcome.CodeAccountingUnavailable,
			Message: "Không mở được sổ cho request này", HTTPStatus: 503})
	}

	// Lượt đếm token dừng ở đây: nó không gọi model, nên không có gì để giữ
	// chỗ và không có gì để tính tiền. Hàng chưa đóng: kết quả đếm tới sau,
	// xem count.go.
	if kind == KindCount {
		e.register(f)
		return admitResult{}
	}

	// Giá phải biết TRƯỚC khi phục vụ. Không nguồn nào niêm yết thì lượt này
	// đi tiếp MIỄN PHÍ, và cả ba dấu vết đều được để lại: hàng trong bảng chưa
	// có giá, một lời xin đồng bộ, và xuất xứ 'unpriced-free' trên ảnh chụp đơn
	// giá của dòng chốt tiền.
	//
	// Lỗi ở đây chỉ còn là lỗi đọc cơ sở dữ liệu. Không đọc nổi bảng giá thì từ
	// chối, vì lúc đó ta không biết model này có giá hay không.
	resolved, errPrice := pricing.ResolveForBilling(e.DB, f.ModelResolved)
	if errPrice != nil {
		logf("giải giá %s: %v", f.ModelResolved, errPrice)
		return e.refuseOpened(f, Decision{Code: outcome.CodeAccountingUnavailable,
			Message: "Không đọc được bảng giá, tạm thời không phục vụ", HTTPStatus: 503})
	}
	if resolved.Origin == pricing.OriginUnpricedFree {
		if combo, target, ok := e.comboPrice(f.ModelResolved); ok {
			// Combo không có giá của riêng nó, và đó không phải một thiếu sót
			// để báo: giá của nó là giá đích đã phục vụ, biết lúc chốt.
			resolved = combo
			f.ComboTarget = target
		} else {
			if err := pricing.NoteUnpriced(e.DB, f.ModelResolved); err != nil {
				logf("ghi model chưa có giá: %v", err)
			}
			// Gặp model chưa có giá là một trong bốn sự kiện xin đồng bộ giá: có
			// thể nguồn công khai đã niêm yết mà bảng chưa hỏi lại.
			pricing.RequestSync(e.DB, "model "+f.ModelResolved+" chưa có giá")
		}
	}
	f.Price = resolved
	// Hệ số ở đây CHỈ CÓ tầng key, và đó là tất cả những gì biết được lúc này:
	// máy chủ chưa chọn credential nên chưa có nhà cung cấp nào để tra. Con số
	// này chỉ đi vào ảnh chụp của phần giữ chỗ.
	//
	// Tiền thật dùng hệ số tính lại lúc chốt, khi đã biết đủ ba phạm vi. Xem
	// finalize.
	f.Multiplier = pricing.EffectiveMultiplier(e.DB, "", "", key.ID)
	f.RateSnapshot = pricing.Snapshot(resolved, f.Multiplier, pricing.TokenRatio{})

	// Làm mới chu kỳ TRƯỚC khi hỏi gói nào còn dùng được.
	//
	// EligibleChain loại một dòng rolling ngay khi cycle_end <= now, và chú
	// thích của chính nó dặn người gọi phải chạy RenewDue trước. Đường quản trị
	// có làm, đường request thì không, nên một gói vừa đi qua ranh giới chu kỳ
	// bị coi là hết sạch cho tới khi tình cờ có người mở trang quản trị.
	//
	// Đo trên production ngày 14 và 15 tháng 9: một key có gói một tỷ credit,
	// dùng chưa tới sáu triệu, bị trả 429 hai mươi hai lần, và cả hai mươi hai
	// lần đều nằm trong vài phút ngay sau một ranh giới chu kỳ, không lần nào
	// giữa chu kỳ.
	//
	// Lỗi ở đây KHÔNG từ chối request. Nếu không làm mới được thì phép canh
	// ngay dưới vẫn chạy đúng như trước, và một lỗi đọc thật sự sẽ rơi vào
	// nhánh 503 của chính phép giữ chỗ.
	if err := e.Ledger.Quota.RenewDue(f.KeyID, at); err != nil {
		logf("làm mới chu kỳ gói của key %s: %v", f.KeyID, err)
	}

	// Hệ số hold đã nằm trong đơn giá đã giải, chụp một lần ở cửa vào cùng
	// mọi đơn giá khác. Người vận hành đổi hệ số giữa chừng vì thế không làm
	// đổi con số của một request đang chạy: phần hold và phần hoàn dùng chung
	// một ảnh chụp, nếu không thì mỗi lần đổi cài đặt lại để lại một khoản lệch.
	// CỔNG CỦA LỚP GÓI, chạy TRƯỚC phép giữ chỗ.
	//
	// Nó dựng ngoài giao dịch giữ chỗ vì nó chỉ ĐỌC, và vì nó hỏi cả danh mục
	// credential lẫn sổ chốt — hai thứ không thuộc giao dịch tiền. Kết quả đi
	// vào phép giữ chỗ dưới dạng một cổng: money vẫn là nơi duy nhất ghi sổ,
	// còn luật của lớp gói do tầng này trả lời.
	cổng := dựngCổngGói(e.DB, f.KeyID, f.Model, f.ModelResolved, at)

	var giữChỗ money.Hold
	holdErr := e.DB.Tx(func(tx *sql.Tx) error {
		out, err := money.PlaceHold(tx, e.Ledger, money.HoldInput{
			RequestID: f.RequestID, KeyID: f.KeyID, UserID: f.UserID,
			Model: f.ModelResolved, Requested: f.Model, Price: resolved, Multiplier: f.Multiplier,
			OverflowToWallet: f.OverflowToWallet,
			GroupAllowed: func(groupID string) bool {
				return !cổng.chặn(groupID)
			},
		})
		giữChỗ = out
		return err
	})
	switch {
	case holdErr == nil:
		f.HoldPlaced = true
		policy.NotePackageRPM(giữChỗ.GroupID, cổng.rpm[giữChỗ.GroupID])
	case errors.Is(holdErr, money.ErrQuotaExhausted):
		// Mã của lớp GÓI thắng mã hạn mức, và chỉ khi mọi nhóm đều bị lớp gói
		// chặn. Gói còn nguyên hạn mức mà không credential nào dùng được thì
		// trả "hết hạn mức" là chỉ sai chỗ: người vận hành sẽ đi nạp thêm hạn
		// mức cho một gói không thiếu hạn mức.
		if cổng.mã == outcome.CodeRateLimited {
			return e.refuseOpened(f, Decision{Code: cổng.mã,
				Message: "Gói của key đã vượt số lượt mỗi phút", HTTPStatus: 429})
		}
		if cổng.mã != "" {
			return e.refuseOpened(f, Decision{Code: cổng.mã,
				Message: "Gói của key không còn nguồn để phục vụ lượt này", HTTPStatus: 503})
		}
		return e.refuseOpened(f, Decision{Code: outcome.CodeQuotaExhausted,
			Message: "Hạn mức của key đã dùng hết", HTTPStatus: 429})
	case errors.Is(holdErr, money.ErrInsufficientBalance):
		return e.refuseOpened(f, Decision{Code: outcome.CodeInsufficientBalance,
			Message: "Số dư ví không đủ", HTTPStatus: 402})
	default:
		// Không đọc được sổ hạn mức thì từ chối, chứ không phục vụ mà không
		// tính tiền. Đây là chiều an toàn có chủ đích.
		logf("giữ chỗ %s: %v", f.RequestID, holdErr)
		return e.refuseOpened(f, Decision{Code: outcome.CodeAccountingUnavailable,
			Message: "Không kiểm được hạn mức, tạm thời không phục vụ", HTTPStatus: 503})
	}

	e.register(f)
	if err := keys.TouchLastUsed(e.DB, key.ID, at); err != nil {
		logf("ghi mốc dùng key: %v", err)
	}
	// Vé phạm vi đi kèm câu trả lời của cổng nhận, và đó là đường DUY NHẤT để
	// cổng chọn credential biết gói nào đang trả tiền cho lượt này.
	//
	// Nguồn ví thì GroupID rỗng, và vé vẫn được gửi: "cổng nhận đã quyết, và
	// không có gói nào" khác hẳn "không có vé", vì cái sau còn nghĩa là cổng
	// nhận chưa từng chạy cho request này.
	return admitResult{scope: &Scope{
		RequestID: f.RequestID,
		GroupID:   giữChỗ.GroupID,
		// Phạm vi credential của ĐÚNG nhóm đã trả tiền. Nguồn ví thì GroupID
		// rỗng và map không có khoá ấy, nên Refs rỗng và cổng chọn credential
		// không cắt gì — đúng nghĩa: ví không phải một gói, nó không ghim
		// credential nào.
		Refs: cổng.refs[giữChỗ.GroupID],
	}}
}

// open ghi hàng request. Ba con số đo được ở cửa vào luôn được ghi, kể cả khi
// không bật log chi tiết: chúng là SỐ ĐO chứ không phải nội dung, và thiếu
// chúng thì không còn gì để kiểm chéo lời khai của nhà cung cấp.
func (e *Engine) open(f *flow, in InterceptPayload, ip, path string) error {
	stream := 0
	if f.Stream {
		stream = 1
	}
	cacheCtl := 0
	if f.HasCacheControl {
		cacheCtl = 1
	}
	// HẠN XOÁ TÍNH TRƯỚC KHI MỞ GIAO DỊCH, và đây là chỗ bắt buộc.
	//
	// Thời gian giữ đọc từ bảng cài đặt qua hồ kết nối chung. Đọc nó BÊN TRONG
	// giao dịch là giữ khoá ghi trong lúc xin thêm một kết nối thứ hai. Hồ chỉ
	// có bốn kết nối, và khi ba kết nối kia đang bận chờ chính khoá ấy, mỗi
	// kết nối chờ tối đa busy_timeout 5 giây, thì giao dịch đang giữ khoá cũng
	// phải chờ theo. Go trả kết nối rảnh cho một người chờ chọn NGẪU NHIÊN, nên
	// nó có thể thua nhiều lượt liền.
	//
	// Đo ngày 14/10: một key bắn chùm 5–9 request trong 0,3 giây. Có 8 đợt
	// như vậy, mỗi đợt 3 thao tác hỏng sau mỗi 5 giây, đợt dài nhất 40 giây:
	// 14 request bị trả 503, 3 lượt đã phục vụ mà chốt tiền hỏng. Tái hiện
	// bằng 8 request × 5 vòng: 28/40 bị chặn khi đọc trong giao dịch, 0/40 khi
	// đọc trước.
	purge := f.StartedAt + int64(e.retentionHours())*3600_000
	return e.DB.Tx(func(tx *sql.Tx) error {
		// Bản chụp tên key và tên người dùng ghi NGAY vào hàng log. Đây là lần
		// duy nhất bảng sống được hỏi cho dòng log này; từ đây về sau dòng log
		// không cần key hay người dùng còn tồn tại.
		var keyName, keyLast4, userName string
		if err := tx.QueryRow(`
			SELECT k.name, k.last4, COALESCE(u.username, '')
			  FROM keys k LEFT JOIN users u ON u.id = k.user_id
			 WHERE k.id = ?`, f.KeyID).Scan(&keyName, &keyLast4, &userName); err != nil {
			return fmt.Errorf("chụp tên key cho request: %w", err)
		}
		if _, err := tx.Exec(`
			INSERT INTO requests (request_id, trace_id, key_id, user_id,
				key_name, key_last4, user_name, kind,
				source_format, stream, model_requested, model_resolved, model_cloaked,
				client_ip,
				request_path, request_bytes, request_chars, has_cache_control,
				log_mode, started_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			f.RequestID, in.TraceID, f.KeyID, f.UserID,
			keyName, keyLast4, userName, f.Kind,
			f.SourceFormat, stream, f.Model, f.ModelResolved, f.ModelCloaked, ip,
			path, f.RequestBytes, f.RequestChars, cacheCtl,
			f.LogMode, f.StartedAt); err != nil {
			return fmt.Errorf("ghi hàng request: %w", err)
		}
		if f.AttachmentChars > 0 {
			if _, err := tx.Exec(`
				INSERT INTO request_attachments (request_id, attachment_chars, images, image_tokens)
				VALUES (?,?,?,?)`,
				f.RequestID, f.AttachmentChars, f.Images, f.ImageTokens); err != nil {
				return fmt.Errorf("ghi số đo đính kèm: %w", err)
			}
		}
		// Bản chụp nội dung có hạn xoá ở MỌI chế độ log. Bản trước chỉ đặt hạn
		// cho chế độ đầy đủ, nên hàng của chế độ thường giữ nội dung khách hàng
		// vĩnh viễn, đúng ngược điều chế độ đó hứa.
		excerpt := ""
		if f.LogMode == "full" {
			excerpt = cap32(string(in.Body))
		}
		if _, err := tx.Exec(`
			INSERT INTO request_bodies (request_id, request_excerpt, purge_after)
			VALUES (?,?,?)`, f.RequestID, excerpt, purge); err != nil {
			return fmt.Errorf("ghi bản chụp nội dung: %w", err)
		}
		return nil
	})
}

// refuse từ chối một request CHƯA kịp mở hàng. Nó mở hàng rồi đóng luôn, vì
// một lần từ chối cũng là một sự kiện người vận hành cần nhìn thấy.
func (e *Engine) refuse(f *flow, in InterceptPayload, d Decision) admitResult {
	if err := e.open(f, in, e.trustedClientIP(in.Headers), metaString(in.Metadata, metaRequestPath)); err != nil {
		logf("mở request bị từ chối %s: %v", f.RequestID, err)
	}
	return e.refuseOpened(f, d)
}

// refuseOpened đóng một hàng đã mở với mã từ chối rồi chặn request lại.
func (e *Engine) refuseOpened(f *flow, d Decision) admitResult {
	if err := e.stamp(f, stampInput{
		Outcome: outcome.Failed, Code: d.Code, Detail: d.Message,
		HTTPStatus: d.HTTPStatus, By: ByPolicy, At: store.Now(),
	}); err != nil {
		logf("đóng dấu request bị từ chối %s: %v", f.RequestID, err)
	}
	if d.HTTPStatus == 0 {
		d.HTTPStatus = 403
	}
	return admitResult{refused: &d}
}

// stampInput là những gì cần để đóng dấu kết thúc một hàng request.
type stampInput struct {
	Outcome    outcome.Outcome
	Code       outcome.Code
	Detail     string
	HTTPStatus int
	By         string
	At         int64
	// Bốn trường credential đi CÙNG NHAU. Ghi lẻ một trường là cách hàng log
	// sinh ra mâu thuẫn nội bộ: nhà cung cấp của credential này, nhãn của
	// credential kia.
	AuthID       string
	AuthLabel    string
	AuthBaseURL  string
	AuthProvider string
	FirstChunk   int64
	// ModelResolved là tên model đã thật sự phục vụ, rỗng khi nó trùng tên đã
	// giải lúc nhận. Cùng hình dạng CASE WHEN như bốn cột credential.
	ModelResolved string
}

// stamp ghi kết quả cuối cùng lên hàng request.
//
// Vế `finalized_at IS NULL` là phép canh: một hàng đã chốt thì không đường nào
// được ghi đè lên nữa. Bản trước không có vế này, và đo được 1.004 request bị
// ghi đè sau khi đã hiện trên màn hình.
//
// Hình dạng CASE WHEN ? <> ” của bốn cột credential cũng là một phép canh:
// một lượt từ chối hay một lượt quét khởi động chốt hàng với mã rỗng, và nó
// KHÔNG được xoá trắng bản chụp mà đường Picked đã ghi.
func (e *Engine) stamp(f *flow, in stampInput) error {
	return e.DB.Tx(func(tx *sql.Tx) error {
		return stampTx(tx, f.RequestID, in)
	})
}

func stampTx(tx *sql.Tx, requestID string, in stampInput) error {
	_, err := tx.Exec(`
		UPDATE requests
		   SET finalized_at   = ?,
		       finalized_by   = ?,
		       outcome        = ?,
		       error_code     = ?,
		       error_detail   = ?,
		       http_status    = ?,
		       selected_auth_id = CASE WHEN ? <> '' THEN ? ELSE selected_auth_id END,
		       auth_label       = CASE WHEN ? <> '' THEN ? ELSE auth_label END,
		       auth_base_url    = CASE WHEN ? <> '' THEN ? ELSE auth_base_url END,
		       auth_provider    = CASE WHEN ? <> '' THEN ? ELSE auth_provider END,
		       model_resolved   = CASE WHEN ? <> '' THEN ? ELSE model_resolved END,
		       first_chunk_at = CASE WHEN ? > 0 THEN ? ELSE first_chunk_at END
		 WHERE request_id = ? AND finalized_at IS NULL`,
		in.At, in.By, string(in.Outcome), string(in.Code), cap2k(in.Detail), in.HTTPStatus,
		in.AuthID, in.AuthID,
		in.AuthLabel, in.AuthLabel,
		in.AuthBaseURL, in.AuthBaseURL,
		in.AuthProvider, in.AuthProvider,
		in.ModelResolved, in.ModelResolved,
		in.FirstChunk, in.FirstChunk, requestID)
	if err != nil {
		return fmt.Errorf("đóng dấu request %s: %w", requestID, err)
	}
	return nil
}

func (e *Engine) logModeFor(key keys.Key) string {
	if key.LogMode != "" {
		return key.LogMode
	}
	if e.Settings != nil {
		return e.Settings.LogMode()
	}
	return "normal"
}

// DefaultFullLogHours là số giờ giữ bản chụp nội dung khi chưa ai đặt.
const DefaultFullLogHours = 72

func (e *Engine) retentionHours() int {
	if e.Settings != nil {
		if h := e.Settings.FullLogRetentionHours(); h > 0 {
			return h
		}
	}
	return DefaultFullLogHours
}

// hasCacheControl nói thân request có dùng bộ nhớ đệm nhắc hay không.
//
// CỜ NÀY KHÔNG CÒN QUYẾT ĐỊNH MỘT ĐỒNG NÀO. Trước đây nó tha phép kiểm chéo độ
// dài thân và làm ước lượng token vào trả 0, cả hai dựa trên tiền đề "thân mang
// cả phần đã đệm mà nhà cung cấp không tính vào" — tiền đề sai từ lúc quy ước
// được sửa. Hai nhánh ấy đã bỏ.
//
// Nay nó chỉ dùng để GHI CHÚ khi thân xin đệm mà nhà cung cấp không khai token
// đệm nào, và cho một số đo của verify-prod. Vì thế phép nhận biết bằng phép
// tìm chuỗi là đủ: một chuỗi "cache_control" nằm trong nội dung người dùng gửi
// sẽ bật cờ oan, nhưng hậu quả chỉ là một dòng ghi chú sai, không phải một đồng
// tiền sai. Phân tích trọn thân JSON cho mỗi request chỉ để sửa chuyện đó thì
// đắt hơn giá trị nó mang lại: thân thật đã đo tới 800KB.
func cap32(s string) string { return capAt(s, maxExcerpt) }

// maxModelName là trần độ dài tên model, cùng con số bảng giá dùng cho tên một
// dòng giá.
const maxModelName = 200

func cap2k(s string) string { return capAt(s, 2048) }

// capAt cắt chuỗi theo số byte, không cắt giữa một ký tự nhiều byte.
func capAt(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// keyOf tìm key của một request ở cổng vào.
//
// Phải BĂM LẠI chuỗi khách gửi trong tiêu đề, không đọc siêu dữ liệu. Máy chủ
// KHÔNG chuyển siêu dữ liệu của bước xác thực sang hook này: nó chỉ giữ một
// băm của định danh trong trường nội bộ của nó. Bản đầu của hàm nhận request
// đọc siêu dữ liệu và vì thế không mở được hàng nào cho bất kỳ request nào;
// lỗi lộ ra ngay ở request thật đầu tiên sau khi triển khai, vì bảng request
// trống trong khi bảng lượt gọi đã có mười ba hàng.
//
// Vẫn ưu tiên siêu dữ liệu khi có, vì nó rẻ hơn một lần băm và một lần tra
// bảng, và các phép kiểm thử dựng thẳng siêu dữ liệu.
func (e *Engine) keyOf(in InterceptPayload) (keys.Key, bool, error) {
	if id := metaString(in.Metadata, metaKeyID); id != "" {
		key, err := keys.ByID(e.DB, id)
		switch {
		case err == nil:
			return key, true, nil
		case errors.Is(err, store.ErrNotFound):
			return keys.Key{}, false, nil
		default:
			return keys.Key{}, false, err
		}
	}

	plaintext := ExtractKey(in.Headers)
	if plaintext == "" {
		return keys.Key{}, false, nil
	}
	key, err := keys.ByHash(e.DB, crypto.HashKey(plaintext))
	switch {
	case err == nil:
		return key, true, nil
	case errors.Is(err, store.ErrNotFound):
		return keys.Key{}, false, nil
	default:
		return keys.Key{}, false, err
	}
}

// holdScale đọc hệ số hold, và rơi về mặc định khi chưa ai đặt.
//
// Không có cổng cài đặt thì dùng mặc định chứ KHÔNG dùng 0: 0 là một quyết
// định của người vận hành, còn thiếu cấu hình là một tai nạn, và hai chuyện ấy
// không được ra cùng một hành vi.
// trustedClientIP đọc địa chỉ người gọi theo đúng tiêu đề người vận hành khai.
//
// Chưa khai thì trả rỗng, tức không có bằng chứng, tức một key có danh sách IP
// sẽ chặn sạch. Đó là chiều an toàn: bản trước tin ba tiêu đề bất kỳ client nào
// cũng đặt được, nên danh sách IP trông như một cổng chặn mà thật ra không chặn
// được ai cố tình.
func (e *Engine) trustedClientIP(headers map[string][]string) string {
	if e.Settings == nil {
		return ""
	}
	return clientIP(headers, e.Settings.TrustedIPHeader())
}
