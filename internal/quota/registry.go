package quota

import (
	"context"
	"sort"
	"strings"
)

// Prober dò hạn mức của MỘT credential.
//
// Trả về nhiều quan sát vì một credential có thể có nhiều bể: antigravity chia
// hạn mức theo từng model, codex có cửa sổ ngắn và cửa sổ tuần. Scope rỗng là
// bể của cả credential.
//
// Lỗi mạng và lỗi giải mã đều là error. "Nhà cung cấp trả lời nhưng không khai
// con số" KHÔNG phải lỗi: đó là NoReading, và phân biệt hai thứ này là điều
// kiện để trần không chặn oan.
type Prober interface {
	// Kind là tên nguồn ghi vào Observation.Source, ví dụ "probe:kiro".
	Kind() string
	// Cadence nói bể này đổi nhanh hay chậm, để chọn nhịp dò lại.
	Cadence() Cadence
	// Probe gọi API hạn mức. cred là JSON tệp xác thực máy chủ trả về, now là
	// mốc hiện tại theo milli giây.
	//
	// Mốc đi VÀO chứ không lấy từ time.Now() bên trong: nhiều nhà cung cấp chỉ
	// khai "còn bao nhiêu giây nữa thì làm mới", nên mốc tuyệt đối phải tính
	// ra, và một phép kiểm canh mốc ấy chỉ viết được khi mốc là tham số.
	Probe(ctx context.Context, h Host, cred Credential, now int64) ([]Observation, error)
	// NeedsOAuth nói đường dò này có đòi access token OAuth hay không.
	//
	// Nó có mặt trong giao diện, không phải một giao diện phụ tuỳ chọn, để mỗi
	// probe mới BUỘC phải quyết định. Số đo buộc phải có nó: cả 17 credential
	// mang tên nhà cung cấp claude trên máy này đều là claude:apikey trỏ vào
	// reseller, không một cái nào là Claude OAuth, nên một màn hình hỏi "nhà
	// cung cấp này dò được không" sẽ mời người vận hành bấm một đường không
	// bao giờ ra số. Câu hỏi đúng là "CREDENTIAL này dò được không".
	NeedsOAuth() bool
}

// Cadence là loại chu kỳ của một bể hạn mức. Cậu chốt nguyên tắc: nhanh cho
// đúng, chậm cho an toàn.
type Cadence string

const (
	// CadenceShort: cửa sổ tính bằng giờ (codex 5 giờ). Dò lại tại mốc reset,
	// và sớm hơn khi phép đếm tại chỗ cho thấy đã tiêu nhiều.
	CadenceShort Cadence = "short"
	// CadenceLong: cửa sổ tính bằng tuần hoặc tháng (kiro, github). Dò tại mốc
	// reset, giữa kỳ dựa vào phép đếm tại chỗ.
	CadenceLong Cadence = "long"
	// CadenceBalance: số dư tiền, không có chu kỳ. Nhịp chậm cố định.
	CadenceBalance Cadence = "balance"
)

// Credential là những gì một probe cần biết về một credential.
type Credential struct {
	// AuthID là định danh MKP dùng ở mọi nơi khác, khớp settlements.auth_id.
	AuthID string
	// AuthIndex là định danh máy chủ dùng cho host.auth.get.
	AuthIndex string
	Provider  string
	// BaseURL chỉ có với credential dạng api-key trỏ vào một endpoint tương
	// thích. Nó là nửa sau của khoá đăng ký.
	BaseURL string
	// JSON là trọn tệp xác thực, gồm access token. Chỉ probe đọc nó, và không
	// dòng nào được ghi nó ra nhật ký.
	JSON []byte
}

// Host là những gì gói này cần từ máy chủ. Một giao diện hẹp chứ không phải
// lời gọi trực tiếp, để phép kiểm dựng được máy chủ giả mà không cần ABI C.
type Host interface {
	// AuthJSON trả trọn tệp xác thực của một credential theo chỉ số máy chủ.
	AuthJSON(ctx context.Context, authIndex string) ([]byte, error)
	// HTTPDo gửi một lời gọi ra ngoài QUA máy chủ, để nó đi đúng chính sách
	// proxy và vào đúng nhật ký request của máy chủ.
	HTTPDo(ctx context.Context, req HTTPRequest) (HTTPResponse, error)
}

// HTTPRequest và HTTPResponse là khuôn dây của host.http.do, chép đúng tên
// trường máy chủ khai. Plugin không nhập gói SDK của máy chủ nên hình dạng này
// phải giữ khớp bằng tay, như hostAuthRow đã làm.
type HTTPRequest struct {
	Method  string              `json:"method"`
	URL     string              `json:"url"`
	Headers map[string][]string `json:"headers,omitempty"`
	Body    []byte              `json:"body,omitempty"`
}

// HTTPResponse: máy chủ trả pluginapi.HTTPResponse, một khuôn KHÔNG có thẻ
// json, nên tên trường trên dây là tên trường Go.
type HTTPResponse struct {
	StatusCode int                 `json:"StatusCode"`
	Headers    map[string][]string `json:"Headers"`
	Body       []byte              `json:"Body"`
}

// registered là bảng đăng ký. Khoá là cặp nhà cung cấp và host của base URL,
// KHÔNG chỉ tên nhà cung cấp.
//
// VÌ SAO LÀ CẶP. Chín credential dạng openai-compatibility trên máy thật trải
// trên BẢY base URL khác nhau, mỗi nơi một API số dư riêng. Khoá theo một tên
// "openai-compatibility" thì bảy nơi ấy phải chen nhau vào một probe; khoá
// theo cặp thì thêm một nơi là thêm một dòng.
//
// Nhà cung cấp máy chủ CHƯA hỗ trợ vẫn khai được: probe ngồi im cho tới khi có
// credential mang tên đó. Đó là cách để bản sau của máy chủ chỉ cần thêm một
// dòng, không phải sửa gói này.
var registered = map[string]Prober{}

// VÌ SAO KHÔNG CÓ PROBE NÀO CHO HỌ openai-compatibility.
//
// Hai lý do, và lý do thứ hai là lý do quyết định.
//
// Một, số đo ngày 2026-09-15 trên sáu reseller của máy này, thử bốn quy ước API
// số dư (dashboard/billing/subscription, api/user/self, v1/credits,
// v1/user/balance):
//
//	api.ai-box.vn            subscription 200, usage 200, total_usage 70,82
//	gorouter.app             403 tất cả
//	api.nexusmmo.store       404 tất cả
//	zendigikey.shop          404 tất cả
//	router.nguyenthanhha.com 404 tất cả
//	api.hermesgate.app       404 tất cả
//
// Năm trong sáu nơi không có API nào. Nơi duy nhất trả lời thì khai
// hard_limit_usd bằng 100.000.000, tức cách bảng điều khiển New-API viết "không
// giới hạn", nên có mức tiêu mà không có trần để chia: không ra phần trăm nào.
//
// Hai, và đây mới là lý do quyết định: khoá api của những credential ấy nằm
// trong config.yaml, không nằm trong tệp xác thực nào. `host.auth.list` KHÔNG
// liệt kê chúng (đo được: mọi hàng mang bit nguồn 2, tức chỉ từ config, đều
// không có auth_index), nên `host.auth.get` không có gì để trả. Đường duy nhất
// tới khoá ấy là đọc lại config.yaml, và internal/catalog/config_import.go đã
// chốt một tính chất có chủ ý: khoá api chỉ sống trong biến cục bộ của lần gọi,
// đi vào một phép băm, và KHÔNG BAO GIỜ được gán vào trường nào sống lâu hơn
// lần gọi. Mang khoá sang gói này là phá đúng tính chất ấy, để lấy một con số
// mà năm trong sáu nơi không có và nơi thứ sáu không quy ra được phần trăm.
//
// Nên hai mươi lăm credential khai trong config dùng NGUỒN BỊ ĐỘNG từ tiêu đề
// phản hồi, thứ không cần khoá nào cả, cộng với trần thủ công. Đó cũng là nơi
// 5.684 tiêu đề Anthropic-Ratelimit-Requests-* đang về.

// Register khai một probe. Provider so không phân biệt chữ hoa thường;
// baseHost rỗng là "mọi base URL của nhà cung cấp này".
func Register(provider, baseHost string, p Prober) {
	registered[key(provider, baseHost)] = p
}

// ProberFor tìm probe của một credential: khớp cặp trước, rồi mới khớp riêng
// tên nhà cung cấp. Cụ thể thắng chung, đúng như bảng giá đang làm.
func ProberFor(provider, baseURL string) (Prober, bool) {
	if p, ok := registered[key(provider, hostOf(baseURL))]; ok {
		return p, true
	}
	p, ok := registered[key(provider, "")]
	return p, ok
}

// Registered liệt kê mọi khoá đã khai, xếp cố định để giao diện và phép kiểm
// đọc được thứ tự như nhau giữa hai lần chạy.
func Registered() []string {
	out := make([]string, 0, len(registered))
	for k := range registered {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Probeable nói MỘT credential có dò được hay không, và nó hỏi cả loại của
// credential chứ không chỉ tên nhà cung cấp.
//
// Số đo buộc phải có hàm này: cả 17 credential mang tên nhà cung cấp "claude"
// trên máy này đều là claude:apikey trỏ vào reseller, không một cái nào là
// Claude OAuth, nên hỏi theo tên nhà cung cấp là đưa 17 credential vào một
// vòng dò mà lần nào cũng trả về "không đọc được token".
//
// kind là chuỗi máy chủ đặt: "oauth" cho credential đăng nhập, và những dạng
// khác như "claude:apikey" hay "openai-compatibility:<tên>" cho khoá api.
func Probeable(provider, baseURL, kind string) bool {
	p, ok := ProberFor(provider, baseURL)
	if !ok {
		return false
	}
	if !p.NeedsOAuth() {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(kind), "oauth")
}

// OAuthOnly liệt kê những khoá đã khai mà đường dò đòi access token OAuth.
// Giao diện giao nó với loại của credential: khoá nằm trong danh sách này mà
// credential không phải dạng oauth thì không có đường dò nào, và màn hình phải
// nói thế chứ không được mời bấm.
func OAuthOnly() []string {
	out := make([]string, 0, len(registered))
	for k, p := range registered {
		if p.NeedsOAuth() {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func key(provider, baseHost string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	baseHost = strings.ToLower(strings.TrimSpace(baseHost))
	if baseHost == "" {
		return provider
	}
	return provider + "|" + baseHost
}

// hostOf cắt lấy phần host của một base URL. Nó KHÔNG dùng net/url vì base URL
// trong cấu hình đã gặp đủ kiểu viết: có scheme, không scheme, có đuôi đường
// dẫn, có cổng.
func hostOf(baseURL string) string {
	s := strings.TrimSpace(baseURL)
	if s == "" {
		return ""
	}
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToLower(s)
}
