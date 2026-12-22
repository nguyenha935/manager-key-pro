package quota

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Target là một credential cần dò, cùng đủ thông tin để chọn probe.
type Target struct {
	AuthID    string
	AuthIndex string
	Provider  string
	BaseURL   string
}

// Report là kết quả một vòng làm mới, để phần nối dây nói ra một dòng duy nhất.
type Report struct {
	Xét      int
	ĐãDò     int
	CóSố     int
	KhôngSố  int
	Lỗi      int
	ChưaĐếnH int
	KhôngCó  int
}

func (r Report) String() string {
	return fmt.Sprintf("xét %d credential, dò %d, có số %d, nhà cung cấp im lặng %d, "+
		"lỗi %d, chưa tới hạn %d, chưa có probe %d",
		r.Xét, r.ĐãDò, r.CóSố, r.KhôngSố, r.Lỗi, r.ChưaĐếnH, r.KhôngCó)
}

// Refresh dò lại hạn mức cho những credential tới hạn.
//
// KHÔNG dò mọi credential mỗi vòng. Ba mươi chín credential kiro nhân một lời
// gọi mỗi vòng là ba mươi chín lời gọi mà không ai đang cần, nên cửa lọc nằm ở
// phần nối dây: nó chỉ đưa vào đây những credential mà người vận hành THẬT SỰ
// đã đặt trần theo phần trăm hạn mức.
//
// Một credential lỗi không được làm hỏng cả vòng: mỗi lỗi ghi một lần thử và
// đi tiếp. Lần thử ấy vào bảng, nên sàn ba mươi giây vẫn giữ qua khởi động lại.
// Refresh dò lại những credential tới hạn, nhiều nhất trần lần dò trong một
// lượt. trần bằng 0 là không giới hạn.
//
// TRẦN ĐẾM SỐ LẦN DÒ THẬT, KHÔNG ĐẾM SỐ CREDENTIAL ĐƯỢC XÉT. Bản trước để phần
// nối dây cắt danh sách trước khi gọi vào đây, và hậu quả đo được trên máy
// thật: credential chưa tới hạn bị bỏ qua mà không dịch mốc thử, nên lượt sau
// nó vẫn đứng đầu hàng và vẫn chiếm một suất. Tám suất mỗi lượt bị những
// credential không có việc gì làm chiếm hết, còn hai credential thật sự tới hạn
// thì xếp thứ 53 và 54 trên 54 và không bao giờ được với tới; ba credential
// đứng đầu hàng thì giữ mốc thử của gần hai ngày trước.
//
// Xét một credential là một lần đọc bảng, rẻ. Dò nó là một lời gọi ra ngoài,
// đắt. Cắt ở cái rẻ để bảo vệ cái đắt là cắt sai vế.
func Refresh(ctx context.Context, db *store.DB, h Host, targets []Target,
	now int64, trần int) Report {
	return refresh(ctx, db, h, targets, now, false, trần)
}

// RefreshNow là đường của người vận hành bấm nút dò: bỏ qua phép hỏi "còn tươi
// không" và bỏ qua phần giãn theo số lần thất bại, chỉ giữ sàn ba mươi giây.
func RefreshNow(ctx context.Context, db *store.DB, h Host, targets []Target, now int64) Report {
	return refresh(ctx, db, h, targets, now, true, 0)
}

func refresh(ctx context.Context, db *store.DB, h Host, targets []Target,
	now int64, tay bool, trần int) Report {
	var rep Report
	if db == nil || h == nil {
		return rep
	}
	for _, t := range targets {
		if ctx.Err() != nil {
			// Plugin đang tắt: dừng ở đây để Close chỉ phải chờ lượt dò đang dở.
			break
		}
		if trần > 0 && rep.ĐãDò >= trần {
			// Hết trần của lượt này. Những credential còn lại giữ nguyên mốc
			// thử nên lượt sau chúng vẫn đứng trước, đúng ý của phép xếp.
			break
		}
		if strings.TrimSpace(t.AuthID) == "" {
			continue
		}
		rep.Xét++
		prober, ok := ProberFor(t.Provider, t.BaseURL)
		if !ok {
			rep.KhôngCó++
			continue
		}
		rows, errLoad := Load(db, t.AuthID)
		if errLoad != nil {
			log.Printf("[mkp] đọc hạn mức %s: %v", t.AuthID, errLoad)
			rep.Lỗi++
			continue
		}
		if !anyDue(rows, now, tay, tuổiĐọcLại(db, t.AuthID, prober.Cadence(), rows)) {
			rep.ChưaĐếnH++
			continue
		}
		rep.ĐãDò++
		if errOne := probeOne(ctx, db, h, prober, t, now, &rep); errOne == nil {
			// MỘT LẦN THÀNH CÔNG XOÁ DẤU THẤT BẠI.
			//
			// Dấu ấy là hàng phạm vi rỗng, và nó không phải một bể: nó chỉ ghi
			// rằng lần dò trước hỏng. Giữ nó lại sau khi đã dò được là để số
			// lần lỗi cũ tiếp tục giãn khoảng nghỉ của một credential đang
			// chạy tốt, và để màn hình vẽ một bể không có số nào.
			if errXoá := ClearFailureMark(db, t.AuthID); errXoá != nil {
				log.Printf("[mkp] xoá dấu dò hạn mức thất bại %s: %v", t.AuthID, errXoá)
			}
		} else {
			// Ghi lần thử THẤT BẠI: mốc tiến lên, con số cũ giữ nguyên. Đó là
			// cách một lần dò lỗi không khuếch đại thành một loạt lời gọi vào
			// nhà cung cấp đang trả 429.
			if errMark := MarkAttempt(db, t.AuthID, "", now, errOne.Error()); errMark != nil {
				log.Printf("[mkp] ghi lần dò hạn mức thất bại %s: %v", t.AuthID, errMark)
			}
			rep.Lỗi++
		}
	}
	return rep
}

func probeOne(ctx context.Context, db *store.DB, h Host, p Prober,
	t Target, now int64, rep *Report) error {
	cred, errCred := h.AuthJSON(ctx, credIndex(t))
	if errCred != nil {
		return errCred
	}
	obs, errProbe := p.Probe(ctx, h, Credential{
		AuthID: t.AuthID, AuthIndex: t.AuthIndex,
		Provider: t.Provider, BaseURL: t.BaseURL, JSON: cred,
	}, now)
	if errProbe != nil {
		return errProbe
	}
	for _, o := range obs {
		o.AuthID = t.AuthID
		o.ObservedAt = now
		if o.Source == "" {
			o.Source = p.Kind()
		}
		if _, ok := o.PercentUsed(); ok {
			rep.CóSố++
		} else {
			rep.KhôngSố++
		}
		if errSave := Save(db, o, now); errSave != nil {
			return errSave
		}
	}
	return nil
}

// credIndex chọn định danh để hỏi máy chủ tệp xác thực.
//
// Máy chủ nhận auth_index; credential chỉ có trong bộ nhớ không mang chỉ số
// nào, và khi đó định danh MKP ghi lại chính là thứ duy nhất nhận ra nó.
func credIndex(t Target) string {
	if s := strings.TrimSpace(t.AuthIndex); s != "" {
		return s
	}
	return strings.TrimSpace(t.AuthID)
}

// anyDue nói credential này có tới hạn dò lại hay không.
//
// SÀN TÍNH TRÊN CẢ CREDENTIAL, KHÔNG TRÊN TỪNG HÀNG. Bản trước là một phép
// HOẶC trên từng hàng, và hậu quả đo được trên máy thật: một credential có hàng
// từ nguồn bị động đã quá mốc làm mới và chỉ tươi lại khi có request đi qua, nên
// hàng ấy luôn "tới hạn", nên credential luôn tới hạn, nên khoảng nghỉ của
// những lần thất bại không bao giờ áp được. Dò lỗi rồi lại dò lỗi, không nghỉ.
//
// Mốc thử lấy cái MUỘN NHẤT và số lần lỗi lấy cái NHIỀU NHẤT trong các hàng:
// một lần thử là một lần thử cho cả credential, vì cả credential chỉ có một
// lời gọi ra ngoài.
//
// tuổi là tuổi tối đa của một con số dò được. Mốc làm mới của nhà cung cấp chỉ nói bao giờ
// hạn mức VỀ ĐẦY, không nói con số còn đúng: bể tháng của kiro từng được đọc một lần ngay
// sau mốc ấy, lúc gần như chưa tiêu gì, rồi đứng nguyên cả tháng, nên trần phần trăm dựa
// vào nó không bao giờ chạm.
func anyDue(rows []Row, now int64, tay bool, tuổi time.Duration) bool {
	if len(rows) == 0 {
		// Chưa dò lần nào.
		return true
	}
	thửMuộnNhất := thửLầnCuối(rows)
	var lỗiNhiềuNhất int64
	for _, r := range rows {
		if r.FailCount > lỗiNhiềuNhất {
			lỗiNhiềuNhất = r.FailCount
		}
	}
	sàn := SànThửLại(lỗiNhiềuNhất)
	if tay {
		sàn = MinRetryMillis
	}
	if thửMuộnNhất > 0 && now-thửMuộnNhất < sàn {
		return false
	}
	if tay {
		return true
	}
	for _, r := range rows {
		if r.ObservedAt <= 0 || r.Observation.Stale(now) {
			return true
		}
	}
	// Số cũ phải là số quy ra được phần trăm, vì chỉ số ấy đem so với trần; tiêu đề phản hồi
	// vừa đọc lại nó thì không cần gọi ai.
	hạn := now - tuổi.Milliseconds()
	return thửMuộnNhất <= hạn && slices.ContainsFunc(rows, func(r Row) bool {
		_, cóSố := r.PercentUsed()
		return cóSố && !r.Unlimited && r.ObservedAt <= hạn
	})
}

// thửLầnCuối là mốc lần GỌI gần nhất vào nhà cung cấp. Nguồn bị động không dịch mốc này.
func thửLầnCuối(rows []Row) int64 {
	var out int64
	for _, r := range rows {
		out = max(out, r.AttemptedAt)
	}
	return out
}

// Tuổi tối đa của một con số dò được, xem tuổiĐọcLại.
const (
	tuổiNgắn = 30 * time.Minute
	tuổiDài  = 6 * time.Hour
)

// tuổiĐọcLại chọn tuổi tối đa cho số của một credential: nửa giờ khi bể ngắn hạn và
// credential đã phục vụ lượt nào từ lần đọc trước, sáu giờ cho mọi trường hợp còn lại.
//
// Credential nằm yên thì con số của nó gần như không đổi, nên hỏi dày chỉ làm phiền nhà
// cung cấp. Sáu giờ vẫn cần, vì tài khoản có khi được dùng ở nơi khác. Trần mỗi lượt và
// khoảng nghỉ sau thất bại áp như cũ.
func tuổiĐọcLại(db *store.DB, authID string, c Cadence, rows []Row) time.Duration {
	if c != CadenceShort {
		return tuổiDài
	}
	var dùng bool
	if err := db.SQL().QueryRow(`SELECT EXISTS (SELECT 1 FROM settlements WHERE auth_id = ? AND settled_at > ?)`,
		authID, thửLầnCuối(rows)).Scan(&dùng); err != nil {
		log.Printf("[mkp] đọc lượt dùng của %s: %v", authID, err)
	}
	if dùng {
		return tuổiNgắn
	}
	return tuổiDài
}
