package request

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Các kiểu dưới đây khai đúng hình dạng máy chủ gửi sang. Plugin KHÔNG nhập bộ
// công cụ của máy chủ, nên tên trường phải khớp từng chữ, kể cả chữ hoa.

// InterceptPayload là thân của hai hook request.intercept_before và
// request.intercept_after, và cũng là của response.intercept_after.
type InterceptPayload struct {
	Kind           string              `json:"Kind"`
	RequestID      string              `json:"RequestID"`
	TraceID        string              `json:"TraceID"`
	SourceFormat   string              `json:"SourceFormat"`
	Model          string              `json:"Model"`
	RequestedModel string              `json:"RequestedModel"`
	Stream         bool                `json:"Stream"`
	Headers        map[string][]string `json:"Headers"`
	// RequestHeaders là header GỐC của client, và nó CHỈ có ở hook
	// response.intercept_after: máy chủ đặt hai tên khác nhau cho hai hook.
	// Khác biệt không chỉ là tên. Headers là header đã viết lại để gửi lên
	// nhà cung cấp, còn RequestHeaders là thứ client thật sự gửi tới, tức chỗ
	// duy nhất còn chuỗi key của người gọi.
	RequestHeaders map[string][]string `json:"RequestHeaders"`
	// ResponseHeaders là tiêu đề THÔ của nhà cung cấp, cùng nguồn mà bộ thu
	// hạn mức của chính máy chủ dùng.
	ResponseHeaders map[string][]string `json:"ResponseHeaders"`
	Body            []byte              `json:"Body"`
	// PreMeasured là kết quả đo thân do đường tự phục vụ (ví dụ multipart của
	// System One) tính sẵn để tránh quét lại tệp nhị phân lớn trên đường nóng.
	PreMeasured *tokens.BodySize `json:"-"`
	Metadata    map[string]any   `json:"Metadata"`
	StatusCode  int              `json:"StatusCode"`
}

// ChunkPayload là thân của response.intercept_stream_chunk.
//
// ChunkIndex nhỏ hơn 0 là lời gọi mở đầu, mang tiêu đề chứ không mang nội
// dung. SourceFormat là định dạng của CHÍNH KHUNG NÀY: khung tới đây đã được
// máy chủ dịch sang định dạng trình khách, nên nó không còn là hình dạng của
// nhà cung cấp nữa. Bản trước bỏ trắng trường này rồi tra quy ước bộ nhớ đệm
// theo tên nhà cung cấp, tức tra một bảng không còn đúng với thứ đang cầm.
type ChunkPayload struct {
	RequestID  string `json:"RequestID"`
	ChunkIndex int    `json:"ChunkIndex"`
	Body       []byte `json:"Body"`
	// ResponseHeaders là tiêu đề THÔ của nhà cung cấp. Máy chủ chỉ rót nó ở
	// khung mở đầu (ChunkIndex âm), và bản trước không khai trường này nên nó
	// bị bỏ đi ở mọi lượt: một nguồn hạn mức không tốn gì cả nằm ngay trên dây
	// mà không ai đọc.
	ResponseHeaders map[string][]string `json:"ResponseHeaders"`
	SourceFormat    string              `json:"SourceFormat"`
}

// CompletionPayload là thân của request.complete. Nó KHÔNG mang token.
type CompletionPayload struct {
	RequestID  string `json:"RequestID"`
	Outcome    string `json:"Outcome"`
	Error      string `json:"Error"`
	StatusCode int    `json:"StatusCode"`
}

// UsagePayload là một bản ghi mức dùng: một lượt gọi nhà cung cấp.
//
// Từ máy chủ v7.3.17 nó mang TraceID, tức mã của request HTTP gốc, và đó là
// phép ghép chính xác. Bản ghi không có TraceID thì vẫn phải ghép bằng key,
// credential và mốc thời gian. RequestedAt là lúc máy chủ MỞ lượt gọi đó, nên
// nó riêng cho từng lượt, khác với cặp key và credential vốn dùng chung giữa
// nhiều request song song.
type UsagePayload struct {
	Provider     string `json:"Provider"`
	Model        string `json:"Model"`
	Alias        string `json:"Alias"`
	APIKey       string `json:"APIKey"`
	AuthID       string `json:"AuthID"`
	ExecutorType string `json:"ExecutorType"`
	Failed       bool   `json:"Failed"`
	RequestedAt  string `json:"RequestedAt"`
	Latency      int64  `json:"Latency"`
	TTFT         int64  `json:"TTFT"`

	// TraceID lấy từ CÙNG nguồn với InterceptPayload.TraceID (mã request của
	// lớp nhật ký máy chủ). Ở v7.3.17 nó là bộ đếm đếm lại mỗi lần máy chủ khởi
	// động, nên chỉ trỏ đúng một hàng request trong một đời tiến trình; xem
	// matchTrace. RequestID của bản ghi thì KHÔNG dùng được: máy chủ sinh một
	// UUID mới cho mỗi bản ghi.
	TraceID string `json:"TraceID"`
	// ResponseModel là tên model chính nhà cung cấp khai trong phản hồi, rỗng
	// khi không khai. Chỉ lưu làm bằng chứng, không đem tra giá: tên nhà cung
	// cấp đặt không theo bảng giá của hệ này.
	ResponseModel string `json:"ResponseModel"`

	// SessionID và ParentSessionID là định danh PHIÊN của trình khách mà máy
	// chủ gửi kèm bản ghi. Là của phiên, không phải của request: mọi request
	// trong một phiên dùng chung, và hook nhận request không mang chúng, nên
	// chúng không tự ghép được. Chỉ lưu làm bằng chứng, xem attempt_links.
	SessionID       string `json:"SessionID"`
	ParentSessionID string `json:"ParentSessionID"`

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
}

// Khoá siêu dữ liệu máy chủ đặt. Chúng là toàn bộ cầu nối giữa một request và
// credential đã chọn.
const (
	metaKeyID          = "mkp.key_id"
	metaRequestPath    = "request_path"
	metaSelectedAuthID = "selected_auth_id"
)

func metaString(meta map[string]any, key string) string {
	if meta == nil {
		return ""
	}
	if v, ok := meta[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// KindFromPath phân loại một đường HTTP.
//
// Nhận cả hai cách viết vì hai giao thức viết khác nhau: một bên dùng
// count_tokens, bên kia dùng countTokens. Embeddings cũng vậy: /embeddings của
// OpenAI, embedContent và batchEmbedContents của Gemini. Live là đường
// WebSocket BidiGenerateContent của Gemini.
func KindFromPath(path string) string {
	lowered := strings.ToLower(path)
	pathOnly := lowered
	if i := strings.IndexByte(pathOnly, '?'); i >= 0 {
		pathOnly = pathOnly[:i]
	}
	switch {
	case strings.Contains(pathOnly, "count_tokens") || strings.Contains(pathOnly, "counttokens"):
		return KindCount
	case strings.HasSuffix(pathOnly, "/embeddings") || strings.Contains(pathOnly, "embedcontent"):
		return KindEmbed
	case strings.HasSuffix(pathOnly, "/rerank"):
		return KindRerank
	case strings.Contains(pathOnly, "bidigeneratecontent"):
		return KindLive
	case strings.HasSuffix(pathOnly, "/systemone"):
		return KindDecide
	}
	return KindChat
}

// clientIP đọc địa chỉ người gọi từ MỘT tiêu đề người vận hành đã khai là đáng
// tin.
//
// VÌ SAO PHẢI KHAI. Bản trước đọc lần lượt X-Forwarded-For, X-Real-Ip và
// Cf-Connecting-Ip rồi lấy giá trị đầu tiên client gửi. Bất kỳ ai cũng đặt được
// một trong ba tiêu đề đó thành một địa chỉ nằm trong danh sách cho phép, nên
// danh sách IP vừa dễ lách vừa dễ chặn oan.
//
// Plugin KHÔNG nhìn thấy địa chỉ kết nối trực tiếp: máy chủ tính nó nhưng chỉ
// đưa vào nhật ký của chính máy chủ, không gửi xuống hook nào. Nên phép kiểm
// "tiêu đề này có do proxy tin cậy đặt không" không thực hiện được ở đây, và
// điều duy nhất trung thực là bắt người vận hành tự khai: họ biết hệ của họ
// đứng sau cái gì.
//
// Tên tiêu đề rỗng nghĩa KHÔNG TIN GÌ CẢ, và đó là mặc định. Khi ấy một key có
// danh sách IP sẽ chặn sạch, vì không có bằng chứng thì một danh sách cho phép
// phải chặn chứ không được mở.
func clientIP(headers map[string][]string, trustedHeader string) string {
	name := strings.TrimSpace(trustedHeader)
	if name == "" {
		return ""
	}
	for k, v := range headers {
		if strings.EqualFold(k, name) && len(v) > 0 {
			// Giá trị CUỐI, không phải giá trị đầu: proxy tin cậy NỐI THÊM địa
			// chỉ thật vào sau những gì client gửi, nên giá trị đầu là giá trị
			// client tự đặt. Tiêu đề một giá trị như Cf-Connecting-Ip thì đầu
			// và cuối là một, nên chỗ này chỉ đổi khi người vận hành khai một
			// tiêu đề dạng chuỗi như X-Forwarded-For.
			phần := strings.Split(v[0], ",")
			return strings.TrimSpace(phần[len(phần)-1])
		}
	}
	return ""
}

// terminate dựng câu trả lời chặn request.
//
// ResponseBody phải là []byte chứ không phải chuỗi: Go mã hoá []byte thành
// base64, và đó chính là thứ máy chủ giải mã. Đưa chuỗi thường vào thì máy chủ
// báo dữ liệu base64 không hợp lệ, và cổng chặn im lặng mở toang.
func terminate(status int, code, message string, retryAfter int) ([]byte, error) {
	headers := map[string][]string{"Content-Type": {"application/json"}}
	if retryAfter > 0 {
		headers["Retry-After"] = []string{itoa(retryAfter)}
	}
	body, err := json.Marshal(map[string]any{
		"error": map[string]any{"type": code, "message": ngonngu.Khách(message)},
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"Terminate":       true,
		"StatusCode":      status,
		"ResponseHeaders": headers,
		"ResponseBody":    body,
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// usageAccumulator gom lời khai của nhà cung cấp qua nhiều khung.
type usageAccumulator = tokens.Usage

// priceSnapshot giữ đơn giá đã giải tại cửa vào.
type priceSnapshot = pricing.Resolved

// ExtractKey đọc chuỗi khách gửi từ các tiêu đề máy chủ chấp nhận.
//
// Bốn tên tiêu đề, vì bốn giao thức trình khách đặt khoá ở bốn chỗ khác nhau.
func ExtractKey(headers map[string][]string) string {
	if auth := headerValue(headers, "Authorization"); auth != "" {
		if v := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")); v != "" && v != auth {
			return v
		}
	}
	for _, name := range []string{"X-Goog-Api-Key", "X-Api-Key"} {
		if v := headerValue(headers, name); v != "" {
			return v
		}
	}
	return ""
}

// ClientGone nói lượt gọi hỏng vì KHÁCH đóng kết nối, không phải vì nhà cung cấp.
//
// Ba đường plugin tự phục vụ hỏi câu này trước khi chấm credential: lời gọi bị
// huỷ trông y như nhà cung cấp không trả lời (mã 0), và bản trước vì thế cho
// credential nghỉ 30 giây với MỌI khách mỗi khi một khách bỏ ngang. Hết hạn chờ
// của chính plugin thì khác: đó là nhà cung cấp chậm thật.
func ClientGone(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.Canceled)
}

// StatusClientGone và ClientGoneMessage là mã và câu ghi vào hàng request của
// một lượt khách bỏ ngang.
const (
	StatusClientGone  = 499
	ClientGoneMessage = "khách đóng kết nối trước khi có kết quả"
)

// KnownKey xác nhận tiêu đề mang một key của plugin, và chạy TRƯỚC khi thân
// request được đọc. Trả chuỗi key, hoặc lần từ chối.
//
// Chỉ dành cho các đường chính plugin phục vụ. Chúng nằm ở cổng công khai và
// thân có thể nén: một gói 3,5 KB bung thành 31 MB. Bản trước đọc, giải nén và
// phân tích thân rồi mới hỏi key, nên người không có key nào cũng làm cạn bộ
// nhớ của máy chủ được. Mọi phép canh khác vẫn ở cổng nhận.
//
// Lần từ chối đọc BỎ phần thân, tối đa maxBody byte, không giữ và không giải
// nén. Trả lời ngay khi khách còn đang gửi thì máy chủ cắt kết nối, và khách
// thấy đứt mạng (qua Cloudflare là 502) thay vì đọc được "key không hợp lệ".
func KnownKey(db *store.DB, r *http.Request, maxBody int64) (string, *Decision) {
	plaintext, refused := knownKey(db, r.Header)
	if refused != nil {
		_, _ = io.CopyN(io.Discard, r.Body, maxBody)
	}
	return plaintext, refused
}

func knownKey(db *store.DB, headers map[string][]string) (string, *Decision) {
	plaintext := ExtractKey(headers)
	if plaintext == "" {
		return "", &Decision{Code: "invalid_api_key", Message: "thiếu key", HTTPStatus: 401}
	}
	_, err := keys.ByHash(db, crypto.HashKey(plaintext))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "", &Decision{Code: "invalid_api_key", Message: "key không hợp lệ", HTTPStatus: 401}
	case err != nil:
		logf("tra key: %v", err)
		return "", &Decision{Code: outcome.CodeAccountingUnavailable,
			Message: "không đọc được key, tạm thời không phục vụ", HTTPStatus: 503}
	}
	return plaintext, nil
}

func headerValue(m map[string][]string, name string) string {
	for k, v := range m {
		if strings.EqualFold(k, name) && len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
	}
	return ""
}
