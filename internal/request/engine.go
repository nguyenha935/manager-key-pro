// Package request là máy trạng thái của một lượt gọi.
//
// MỘT request đi qua ĐÚNG MỘT luồng: nhận, chạy, chốt. Không có vòng kiểm tra
// thứ hai, không có bước tính lại, không có ai đi sửa con số đã chốt. Khi
// request kết thúc thì số liệu đã đủ chuẩn để ghi log ngay tại nhịp đó.
//
// Bản trước làm ngược: nó ghi log trước rồi đi vá sau. Đo trên dữ liệu thật của
// một ngày, 952 trên 1.720 request chốt tiền muộn hơn năm giây kể từ lúc đã
// hiện trên log, chậm nhất là năm phút, và 1.004 request bị ghi đè số liệu sau
// khi người vận hành đã nhìn thấy chúng.
//
// Chốt tiền xảy ra ở đúng MỘT hàm, settle, và ba đường đều có quyền gọi nó qua
// finalize: khung kết thúc của luồng, thân phản hồi đầy đủ, và lượt kết thúc
// máy chủ báo. Đường nào tới trước thì chốt, hai đường sau thấy đã chốt rồi và
// lui. Lượt đã trả chữ thì chờ bản ghi của máy chủ tối đa HostWait trước khi
// chốt, vì chỉ bản ghi ấy biết model nào đã thật sự phục vụ; xem finalize.
package request

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Hai loại request. Lượt đếm token không gọi model, nên nó không giữ chỗ,
// không tính tiền, và không sinh lượt gọi nào.
//
// Phân loại này phải làm ở CỬA chứ không sửa hậu quả về sau. Bản trước không
// phân biệt, nên 80 trên 86 lượt đếm bị kết luận là thất bại, và tệ hơn: bản
// ghi mức dùng của một request KHÁC bám vào hàng của lượt đếm, mang theo 66.703
// token vào cho một thân 22.559 byte. Tiền đó không phải của lượt đếm, nhưng nó
// bị ghi lên lượt đếm và biến mất khỏi request thật.
//
// Lượt embeddings là loại thứ ba. Máy chủ không có đường embeddings nào, nên
// lượt ấy không đi qua hook của máy chủ: cổng người dùng của plugin nhận nó,
// gọi nhà cung cấp, rồi chốt bằng FinishEmbed. Nó vẫn đi qua ĐÚNG cổng nhận và
// ĐÚNG hàm chốt của hai loại kia.
//
// Lượt Live là loại thứ tư, cùng lý do: máy chủ không có đường WebSocket
// BidiGenerateContent nào. Một phiên Live có nhiều lượt, và MỖI LƯỢT là một
// request: mở bằng AdmitDirect, chốt bằng FinishLive khi nhà cung cấp báo lượt
// xong, xem gói live.
//
// Lượt Decision là loại thứ năm: System One (Jev và các model quyết định) gọi
// bằng state và questions chứ không bằng messages, và máy chủ không có đường
// nào cho nó. Mở bằng AdmitDirect, chốt bằng FinishDecide, xem gói systemone.
const (
	KindChat   = "chat"
	KindCount  = "count"
	KindEmbed  = "embed"
	KindLive   = "live"
	KindDecide = "decide"
	KindRerank = "rerank"
)

// Chỗ đã chốt. Cột này để ĐO chứ không để quyết: tỷ lệ 'complete' cao lên
// nghĩa là có một định dạng khung mới mà lớp token chưa nhận ra khung kết thúc.
const (
	ByFinalFrame = "final_frame"
	ByBody       = "body"
	ByComplete   = "complete"
	ByPolicy     = "policy"
	ByBoot       = "boot"
	// ByStale là lượt chốt của vòng dọn request mà máy chủ không còn báo gì,
	// xem SettleStale.
	ByStale = "stale"
)

// Gate là cổng canh ở cửa vào: trạng thái chủ key, danh sách model, địa chỉ
// gọi, số lượt mỗi phút.
type Gate interface {
	Check(in GateInput) Decision
}

// GateInput là những gì cổng cần biết.
type GateInput struct {
	Key           keys.Key
	Kind          string
	Model         string
	ResolvedModel string
	ClientIP      string
	IsCount       bool
}

// Decision là câu trả lời của cổng.
type Decision struct {
	Allowed    bool
	Code       outcome.Code
	Message    string
	HTTPStatus int
	RetryAfter int
}

// ServedModels trả lời máy chủ có đang phục vụ model này không.
type ServedModels interface {
	// Serves trả (có phục vụ, có biết). Chưa biết thì CHO QUA: chặn ở đây biến
	// một lần đọc hỏng thành mất toàn bộ lưu lượng, mà máy chủ thì vẫn tự từ
	// chối được model nó không có.
	Serves(model string) (serves bool, known bool)
}

// Settings đọc cài đặt chung, mỗi request một lần.
type Settings interface {
	// LogMode là chế độ log toàn cục khi key không đặt riêng.
	LogMode() string
	// FullLogRetentionHours là số giờ giữ bản chụp nội dung, 0 khi chưa ai đặt.
	FullLogRetentionHours() int
	// TrustedIPHeader là tên tiêu đề mang địa chỉ người gọi thật. Rỗng nghĩa
	// KHÔNG tin tiêu đề nào, và đó là mặc định.
	TrustedIPHeader() string
}

// Combos trả lời một tên gọi có phải combo không, và trỏ tới những model nào. Combo của chính
// plugin và combo của plugin model-router cùng đi qua đây.
type Combos interface {
	// Targets trả các model đích theo thứ tự khai, rỗng khi tên không phải combo.
	Targets(model string) []string
	// Owns nói tên gọi là combo đang bật do CHÍNH plugin này chạy.
	Owns(model string) bool
}

// Engine giữ mọi thứ cần để chạy một request.
type Engine struct {
	DB       *store.DB
	Ledger   money.Ledger
	Gate     Gate
	Served   ServedModels
	Settings Settings
	// Combos có thể nil; khi ấy combo được đối xử như mọi tên chưa có giá.
	Combos Combos

	// Epoch là mốc plugin khởi động, tức mốc tiến trình máy chủ bắt đầu bộ đếm
	// mã request gốc. Phép ghép theo mã chỉ xét hàng mở từ mốc này; bằng 0 là
	// xét mọi hàng. Xem matchTrace.
	Epoch int64

	// HostWait là thời gian tối đa một lượt ĐÃ TRẢ CHỮ chờ bản ghi của máy chủ
	// trước khi chốt. Bằng 0 là chốt ngay tại nhịp khung cuối, như mọi phép
	// kiểm dựng Engine trực tiếp giả định. Xem finalize.
	HostWait time.Duration

	// flows giữ bộ gom số liệu của các request ĐANG chạy, theo mã request.
	// Hàng bị xoá ngay sau khi giao dịch chốt kết thúc.
	flows sync.Map
	// waiters giữ kênh báo "bản ghi thành công đã về" của request đang chờ
	// chốt, theo mã request.
	waiters sync.Map
	// pending đếm các lượt chốt đang chờ, để lúc tắt plugin chốt nốt chúng.
	pending sync.WaitGroup
	// closing bật khi plugin bắt đầu tắt, xem Flush. Từ lúc ấy máy chủ đang
	// dừng và huỷ mọi request còn chạy, nên một lượt "huỷ" là do chính hệ này.
	closing atomic.Bool
}

// flow là bộ gom số liệu trong bộ nhớ của một request đang chạy.
//
// Nó tồn tại vì máy chủ không cho hook nào chặn phản hồi lại để tính xong: số
// liệu tới rải rác theo từng khung, và phải có chỗ cộng dồn để tới khung cuối
// là đã đủ.
type flow struct {
	mu sync.Mutex

	RequestID string
	// TraceID là mã request HTTP gốc máy chủ gán, xem lookupByTrace.
	TraceID       string
	KeyID         string
	UserID        string
	Kind          string
	SourceFormat  string
	Stream        bool
	Model         string
	ModelResolved string
	// ModelCloaked giữ tên nguỵ trang client gửi, rỗng khi tên vào đã là
	// tên thật. Nó chỉ để NHÌN, không bao giờ đem đi canh: mọi phép canh
	// chạy trên tên đã giải.
	ModelCloaked string
	LogMode      string
	StartedAt    int64

	RequestBytes    int64
	RequestChars    int64
	HasCacheControl bool
	// Phần đính kèm đã trừ khỏi hai số trên, và token ảnh ước lượng của nó.
	AttachmentChars int64
	Images          int64
	ImageTokens     int64

	// SchedulerRefusal giữ mã plugin đã từ chối bằng ở cổng chọn credential.
	// Cổng đó chạy SAU khi hàng request đã mở, và lượt kết thúc của máy chủ
	// tới sau nữa, nên đây là chỗ duy nhất nối được hai đầu ấy.
	SchedulerRefusal outcome.Code

	SelectedAuthID string
	Provider       string
	// AuthLabel và AuthBaseURL là bản chụp của credential ĐANG được thử, cất
	// lại để lúc chốt ghi được cả bốn cột từ một nguồn duy nhất.
	AuthLabel   string
	AuthBaseURL string

	// Usage gom lời khai của nhà cung cấp theo từng trường, lấy giá trị lớn
	// nhất. Lấy lớn nhất vì có nhà cung cấp khai cộng dồn và có nhà cung cấp
	// khai từng phần, và lớn nhất đúng cho cả hai.
	Usage       usageAccumulator
	ServedChars int64
	// MeasuredInput và MeasuredOutput là token plugin đo được mà không qua ký
	// tự (âm thanh của Live), xem tokens.ReconcileInput.
	MeasuredInput, MeasuredOutput int64
	Frames                        int

	FirstChunkAt int64
	// ContentSent nói ít nhất một khung CÓ NỘI DUNG đã được ghi cho khách, xem
	// clientGotError.
	ContentSent bool
	ResponseBuf []byte
	// Delivered nói người gọi đã nhận một kết quả không phải chữ, xem
	// tokens.ReconcileInput.Delivered: vector, tiếng của Live, và ảnh, tiếng mà
	// các đường media của CPA trả về.
	Delivered bool
	// UsageNote là ghi chú về lời khai mà chỉ đường gọi biết, nối vào ghi chú
	// của dòng chốt. Chỉ đường Live đặt nó: số token theo phương thức.
	UsageNote string

	// HoldPlaced nói request này có phần giữ chỗ cần đóng hay không.
	HoldPlaced bool
	// Finalized chặn hai đường cùng chốt. Khoá chính của bảng chốt tiền mới là
	// phép canh thật; cờ này chỉ để khỏi mở giao dịch một cách vô ích.
	Finalized bool
	// Closing nói một đường đã hẹn chốt và đang chờ bản ghi của máy chủ. Khung
	// và đường chốt tới sau đó bị bỏ như khi đã chốt: số liệu dùng để chốt là
	// số liệu lúc hẹn, đúng như khi chốt ngay.
	Closing bool

	RateSnapshot string
	Multiplier   float64
	Price        priceSnapshot
	// ComboTarget là đích combo đã dùng để giữ chỗ, rỗng khi tên gọi không
	// phải combo. Xem comboPrice.
	ComboTarget string
	// ComboTry là đích đang được thử, ComboPicked nói cổng chọn credential đã cho đích ấy đi. Chỉ
	// combo do chính plugin chạy mới có, xem ComboRun.
	ComboTry    string
	ComboPicked bool
	// comboServed là đích đang trả lời khách: nil khi request không phải combo do chính plugin chạy,
	// rỗng khi chưa đích nào trả lời. Nguyên tử vì đường đọc nó có thể đang giữ mu.
	comboServed atomic.Pointer[string]

	OverflowToWallet bool

	// retry là số liệu của lần chốt mà giao dịch ghi hỏng (SQLITE_BUSY). SettleStale
	// chốt lại bằng đúng số liệu ấy. Lần chốt thành công gỡ cả flow nên không ai
	// phải xoá nó.
	retry atomic.Pointer[finalInput]
	// countRetry là cùng thứ ấy cho lượt đếm token, vốn không đi qua settle.
	countRetry atomic.Pointer[countResult]

	// lastSeen là mốc mili giây lần cuối một hook của máy chủ tìm tới request
	// này, xem lookup. SettleStale đọc nó để biết máy chủ đã im với request ấy
	// bao lâu. Nguyên tử vì hook ghi nó mà không giữ khoá của flow.
	lastSeen atomic.Int64
}

// register đưa một request đang chạy vào bộ nhớ.
func (e *Engine) register(f *flow) {
	f.lastSeen.Store(store.Now())
	e.flows.Store(f.RequestID, f)
}

// lookup tìm request đang chạy. Không thấy nghĩa là request này không phải của
// plugin, hoặc đã chốt và dọn xong.
//
// Mọi hook của máy chủ tìm request qua đây hoặc qua lookupByTrace, nên hai hàm
// này là chỗ ghi mốc lastSeen.
func (e *Engine) lookup(requestID string) (*flow, bool) {
	v, ok := e.flows.Load(requestID)
	if !ok {
		return nil, false
	}
	f, ok := v.(*flow)
	if ok {
		f.lastSeen.Store(store.Now())
	}
	return f, ok
}

func (e *Engine) forget(requestID string) { e.flows.Delete(requestID) }

// lookupByTrace tìm request đang chạy theo mã request HTTP gốc.
//
// Combo của model-router là model do một plugin KHÁC phục vụ: máy chủ gọi hook
// "đã chọn credential" của request gốc TRƯỚC khi có credential nào, rồi plugin
// ấy chạy lại request cho model đích dưới một mã request MỚI. Credential thật vì
// thế tới đây kèm một mã plugin này không biết. Đo ngày 2026-09-25: mọi
// request combo đều không có credential, và dòng chốt combo tính hệ số 1 thay
// vì hệ số đã đặt. Lượt chạy lại mang CÙNG mã request gốc, đúng mã mà bản
// ghi mức dùng của nó mang.
//
// Mã gốc là bộ đếm đếm lại mỗi lần máy chủ khởi động, và bộ nhớ này cũng chết
// theo mỗi lần ấy, nên trong bộ nhớ không có hai request cùng mã.
func (e *Engine) lookupByTrace(traceID string) (*flow, bool) {
	if traceID == "" {
		return nil, false
	}
	var found *flow
	e.flows.Range(func(_, v any) bool {
		if f, ok := v.(*flow); ok && f.TraceID == traceID {
			found = f
			return false
		}
		return true
	})
	if found != nil {
		found.lastSeen.Store(store.Now())
	}
	return found, found != nil
}

// NoteSchedulerRefusal gắn mã từ chối vào ĐÚNG request, theo mã request.
//
// Dùng được từ khi cổng nhận gửi vé phạm vi sang cổng chọn credential: vé mang
// mã request, nên không còn phải ghép theo key và model. Trả về true khi gắn
// được, để nơi gọi biết mà lùi về phép ghép cũ chứ không phải đoán.
func (e *Engine) NoteSchedulerRefusal(requestID string, code outcome.Code) bool {
	if requestID == "" || code == "" {
		return false
	}
	f, ok := e.lookup(requestID)
	if !ok {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Finalized || f.SchedulerRefusal != "" {
		return false
	}
	f.SchedulerRefusal = code
	return true
}

// NoteSchedulerRefusalByKey gắn mã từ chối khi KHÔNG có mã request.
//
// ĐÂY LÀ ĐƯỜNG LÙI, không còn là đường chính. Đường chính là
// NoteSchedulerRefusal, dùng mã request lấy từ vé phạm vi mà cổng nhận ký.
// Đường này còn lại cho những lượt chọn credential không mang vé: request
// không đi qua cổng nhận của plugin, hoặc không ký được vé.
//
// Phép ghép: trong số request ĐANG chạy của chính key ấy, lấy cái khớp model,
// chưa chốt, và chưa mang mã từ chối nào. Nhiều cái cùng khớp thì lấy cái MỚI
// NHẤT, vì hook chọn credential nổ ngay sau khi hàng request vừa mở.
//
// VÌ SAO PHÉP GHÉP NÀY ĐÚNG DÙ CÓ VẺ MƠ HỒ. Mỗi request có lượt chọn
// credential RIÊNG của nó, nên N request bị từ chối thì có N lời gọi tới đây,
// và mỗi lời gọi gắn mã cho đúng một hàng. Hai request cùng key cùng model thì
// mã có thể hoán chỗ giữa chúng, nhưng cả hai đều bị từ chối vì cùng một lý do
// nên hai hàng vẫn mang đúng mã. Số hàng mang mã và mã trên từng hàng đều
// đúng; chỉ thứ tự ghép giữa hai hàng giống nhau là không xác định.
//
// Trả về true khi gắn được, để nơi gọi biết mà không phải đoán.
func (e *Engine) NoteSchedulerRefusalByKey(keyID, model string, code outcome.Code) bool {
	if keyID == "" || code == "" {
		return false
	}
	var chọn *flow
	e.flows.Range(func(_, v any) bool {
		f, ok := v.(*flow)
		if !ok || f.KeyID != keyID {
			return true
		}
		// Tên model so trên tên ĐÃ GIẢI nguỵ trang, cùng quy ước với mọi phép
		// canh khác. Model rỗng ở một trong hai phía thì bỏ vế này: thà ghép
		// theo key còn hơn không ghép được gì.
		if model != "" && f.Model != "" && f.Model != model && f.ModelResolved != model {
			return true
		}
		f.mu.Lock()
		dùngĐược := !f.Finalized && f.SchedulerRefusal == ""
		f.mu.Unlock()
		if !dùngĐược {
			return true
		}
		if chọn == nil || f.StartedAt >= chọn.StartedAt {
			chọn = f
		}
		return true
	})
	if chọn == nil {
		return false
	}
	chọn.mu.Lock()
	defer chọn.mu.Unlock()
	if chọn.Finalized || chọn.SchedulerRefusal != "" {
		return false
	}
	chọn.SchedulerRefusal = code
	return true
}

// InFlight đếm số request đang chạy trong bộ nhớ, cho màn hình tổng quan.
func (e *Engine) InFlight() int {
	n := 0
	e.flows.Range(func(any, any) bool { n++; return true })
	return n
}

// Hai chế độ log có giữ nội dung. Chế độ còn lại, và mọi giá trị khác, chỉ ghi số liệu.
const (
	logFull      = "full"
	logErrorOnly = "error_only"
)

// giữNộiDung nói lượt này có chụp nội dung hỏi đáp hay không. Chế độ chỉ khi lỗi cũng phải
// chụp ngay từ lúc nhận, vì lúc ấy chưa ai biết lượt có hỏng không; tới lúc chốt mà lượt
// thành công thì bản chụp bị xoá trong cùng giao dịch.
func (f *flow) giữNộiDung() bool { return f.LogMode == logFull || f.LogMode == logErrorOnly }
