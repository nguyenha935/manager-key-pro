package extraprov

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// HỒ SƠ NHÀ CUNG CẤP. Đây là chỗ DUY NHẤT nói một nhà cung cấp ở địa chỉ nào,
// nhận khoá kiểu gì và phục vụ loại API nào. Lưu nguồn, mượn khoá, gọi thật,
// gọi thử, lấy danh sách model và cây mượn khoá trên trang quản trị đều đọc từ
// đây, để không nơi nào tự đoán địa chỉ hay kiểu gửi khoá nữa.
//
// Formats là loại API mà KHUÔN của nhà ấy có, kèm dialect của đường đó. Một
// khoá ở địa chỉ chính chủ thì Formats là chắc chắn (Known); khoá cùng khuôn
// nhưng nằm sau một địa chỉ khác (proxy, cổng trung gian) thì chỉ biết khuôn,
// không biết nhà ấy mở loại API nào.
type Profile struct {
	ID      string            `json:"id"`
	Label   string            `json:"label"`
	BaseURL string            `json:"base_url,omitempty"`
	Hosts   []string          `json:"hosts,omitempty"`
	Auth    string            `json:"auth"`
	Formats map[string]string `json:"formats"`
	// BaseHint là chữ gợi ý cho ô Base URL khi nhà ấy không có địa chỉ chung
	// (tự host, hay địa chỉ theo tài khoản).
	BaseHint string `json:"base_hint,omitempty"`
	// BaseTemplates là khuôn địa chỉ theo loại API của nhà định danh bằng
	// Account ID ({account_id}): form hỏi Account ID thay cho Base URL, như
	// 9router, LiteLLM, new-api và one-api cùng làm với Cloudflare.
	BaseTemplates map[string]string `json:"base_templates,omitempty"`
	// NoList: nhà không có đường liệt kê model (theo tài liệu chính chủ), nên
	// không hỏi; Builtin là danh sách có sẵn theo loại API, dùng cả khi đường
	// liệt kê không trả được gì. ListNote giải thích cho người vận hành.
	NoList   bool                `json:"-"`
	Builtin  map[string][]string `json:"-"`
	ListNote string              `json:"list_note,omitempty"`
	// Hidden: hồ sơ chỉ để nhận ra khuôn của credential CPA, không hiện trong ô
	// chọn nhà cung cấp (chưa có gì chứng minh nhà ấy dùng được ở đây).
	Hidden bool `json:"-"`
	// KeyAddress nói khoá của nhà này gắn với một thứ riêng của nó, nên mỗi
	// khoá mang địa chỉ riêng: "account" là Account ID bắt buộc theo từng khoá
	// (Cloudflare: token thuộc một tài khoản), "url" là địa chỉ riêng tuỳ chọn
	// (nhà không có địa chỉ chung: tài nguyên Foundry, máy chủ tự host). Nhà có
	// địa chỉ chung cố định thì rỗng.
	KeyAddress string `json:"key_address,omitempty"`
}

// Kiểu địa chỉ riêng của khoá.
const (
	KeyAddressAccount = "account"
	KeyAddressURL     = "url"
)

// CloudflareAccountTemplate là khuôn gốc chung của mọi đường Workers AI.
const CloudflareAccountTemplate = "https://api.cloudflare.com/client/v4/accounts/{account_id}/ai"

// accountBaseRe là địa chỉ Workers AI đã điền Account ID (32 ký tự hex).
var accountBaseRe = regexp.MustCompile(`^https://api\.cloudflare\.com/client/v4/accounts/([0-9a-fA-F]{32})/ai(/v1)?$`)

// IsAccountTemplate nói địa chỉ là khuôn còn chỗ trống {account_id}: nguồn mà
// Account ID nằm ở từng khoá.
func IsAccountTemplate(base string) bool {
	return strings.Contains(base, "{account_id}")
}

// checkAccountBase từ chối địa chỉ của nhà định danh bằng Account ID mà chưa
// có Account ID hợp lệ, hoặc sai gốc của loại API (Decision gọi ".../ai",
// Embeddings gọi ".../ai/v1"). Không có bước này thì nguồn lưu được nhưng mọi
// lượt gọi và lấy danh sách đều hỏng.
func checkAccountBase(kind, base string) error {
	p, ok := ProfileForBase(base)
	if !ok || len(p.BaseTemplates) == 0 {
		return nil
	}
	// Khuôn còn chỗ trống chỉ hợp lệ khi mọi khoá mang Account ID riêng; bước
	// kiểm khoá của SaveSource lo phần ấy.
	if IsAccountTemplate(base) {
		root := strings.TrimSuffix(strings.TrimSuffix(base, "/v1"), "/")
		if root != CloudflareAccountTemplate {
			return fmt.Errorf("%w: khuôn địa chỉ %s phải là %s", ErrInvalid, p.Label, CloudflareAccountTemplate)
		}
		return nil
	}
	if !accountBaseRe.MatchString(base) {
		return fmt.Errorf("%w: địa chỉ %s phải có Account ID 32 ký tự (dạng %s)", ErrInvalid, p.Label, p.BaseTemplates[kind])
	}
	if tpl := p.BaseTemplates[kind]; tpl != "" && strings.HasSuffix(tpl, "/v1") != strings.HasSuffix(base, "/v1") {
		return fmt.Errorf("%w: %s cho loại API này phải dùng gốc dạng %s", ErrInvalid, p.Label, tpl)
	}
	return nil
}

// Kiểu gửi khoá.
const (
	AuthBearer = "bearer"
	AuthGoogle = "x-goog-api-key"
	AuthXAPI   = "x-api-key"
)

// Mã hồ sơ.
const (
	ProfileGemini     = "gemini"
	ProfileCohere     = "cohere"
	ProfileVoyage     = "voyage"
	ProfileJina       = "jina"
	ProfileOpenAI     = "openai"
	ProfileTypeSafe   = "typesafe"
	ProfileAnthropic  = "anthropic"
	ProfileXAI        = "xai"
	ProfileCompat     = "openai-compatible"
	ProfileTEI        = "tei"
	ProfileScaleDown  = "scaledown"
	ProfileFoundry    = "foundry"
	ProfileCloudflare = "cloudflare"
)

// GeminiBaseURL là địa chỉ mặc định của Gemini API, cũng là mặc định của CPA
// khi khối gemini-api-key để trống base-url (gemini_executor.go của CPA 8.1.2).
const GeminiBaseURL = "https://generativelanguage.googleapis.com"

var profiles = []Profile{
	{ID: ProfileGemini, Label: "Google Gemini", BaseURL: GeminiBaseURL,
		Hosts: []string{"generativelanguage.googleapis.com"}, Auth: AuthGoogle,
		Formats: map[string]string{KindEmbed: "gemini", KindLive: "gemini", KindSystemOne: ""}},
	{ID: ProfileCohere, Label: "Cohere", BaseURL: "https://api.cohere.com",
		Hosts: []string{"api.cohere.com", "api.cohere.ai"}, Auth: AuthBearer,
		// Embeddings đi đường tương thích OpenAI của Cohere
		// (/compatibility/v1/embeddings, đo 2026-12-07 bằng khoá thật: 200, khuôn
		// OpenAI, có prompt_tokens, không cần input_type). Tầng Embeddings tự
		// thêm /compatibility/v1 cho địa chỉ Cohere, như tầng Rerank tự bỏ nó.
		Formats: map[string]string{KindEmbed: "openai", KindRerank: "cohere"}},
	{ID: ProfileVoyage, Label: "Voyage AI", BaseURL: "https://api.voyageai.com/v1",
		Hosts: []string{"api.voyageai.com"}, Auth: AuthBearer,
		Formats: map[string]string{KindEmbed: "openai", KindRerank: "voyage"}},
	{ID: ProfileJina, Label: "Jina AI", BaseURL: "https://api.jina.ai/v1",
		Hosts: []string{"api.jina.ai"}, Auth: AuthBearer,
		Formats: map[string]string{KindEmbed: "openai", KindRerank: "openai"}},
	{ID: ProfileOpenAI, Label: "OpenAI", BaseURL: "https://api.openai.com/v1",
		Hosts: []string{"api.openai.com"}, Auth: AuthBearer,
		Formats: map[string]string{KindEmbed: "openai", KindSystemOne: ""}},
	{ID: ProfileTypeSafe, Label: "TypeSafe", BaseURL: "https://api.typesafe.ai",
		Hosts: []string{"api.typesafe.ai"}, Auth: AuthBearer,
		Formats: map[string]string{KindSystemOne: ""}},
	// ScaleDown: docs.scaledown.ai/api-reference/decisions — POST /v1/scaledown,
	// x-api-key, model chỉ nhận classify hoặc classify-1, không có danh sách.
	{ID: ProfileScaleDown, Label: "ScaleDown", BaseURL: "https://api.scaledown.ai",
		Hosts: []string{"api.scaledown.ai"}, Auth: AuthXAPI,
		Formats: map[string]string{KindSystemOne: ""},
		NoList:  true, Builtin: map[string][]string{KindSystemOne: {"classify", "classify-1"}},
		ListNote: "ScaleDown không có đường liệt kê model; model là classify hoặc classify-1 (tài liệu chính chủ)."},
	// Foundry: model là TÊN DEPLOYMENT của người vận hành, không liệt kê được
	// bằng khoá của tài nguyên.
	{ID: ProfileFoundry, Label: "Microsoft Foundry", Auth: AuthBearer,
		BaseHint: "https://<tài nguyên Foundry>/providers/microsoft",
		Formats:  map[string]string{KindSystemOne: ""}, NoList: true, KeyAddress: KeyAddressURL,
		ListNote: "Foundry gọi model bằng tên deployment đã tạo trong tài nguyên: gõ tên deployment vào bảng Model."},
	// Cloudflare Workers AI: token + Account ID; Decision đi /ai/run/{model}
	// (9router, LiteLLM), Embeddings đi /ai/v1/embeddings khuôn OpenAI
	// (new-api), Rerank đi /ai/run/{model} khuôn riêng; danh sách model ở
	// /ai/models/search.
	{ID: ProfileCloudflare, Label: "Cloudflare Workers AI", Auth: AuthBearer,
		Hosts: []string{"api.cloudflare.com"}, KeyAddress: KeyAddressAccount,
		// Rerank: reranker duy nhất của Workers AI là @cf/baai/bge-reranker-base,
		// gọi POST {gốc}/run/{model} với {query, contexts:[{text}], top_k} và
		// nhận {response:[{id, score}]} (schema-input/output.json chính chủ,
		// tra 2026-12-07); không có đường /v1 tương thích OpenAI cho rerank.
		Formats: map[string]string{KindSystemOne: "", KindEmbed: "openai", KindRerank: "cloudflare"},
		BaseTemplates: map[string]string{
			KindSystemOne: CloudflareAccountTemplate,
			KindEmbed:     CloudflareAccountTemplate + "/v1",
			KindRerank:    CloudflareAccountTemplate,
		},
		Builtin: map[string][]string{
			KindRerank:    {"@cf/baai/bge-reranker-base"},
			KindSystemOne: {"@cf/cloudflare/clef", "@cf/cloudflare/clef-flash", "@cf/cloudflare/clef-omni", "typesafe/jev"},
			KindEmbed: {"@cf/baai/bge-base-en-v1.5", "@cf/baai/bge-large-en-v1.5", "@cf/baai/bge-small-en-v1.5",
				"@cf/baai/bge-m3", "@cf/google/embeddinggemma-300m", "@cf/qwen/qwen3-embedding-0.6b", "@cf/pfnet/plamo-embedding-1b"},
		}},
	{ID: ProfileAnthropic, Label: "Anthropic", BaseURL: "https://api.anthropic.com",
		Hosts: []string{"api.anthropic.com"}, Auth: AuthXAPI, Hidden: true,
		Formats: map[string]string{}},
	// xAI không khai Hosts: chưa tra được xAI mở embeddings hay rerank, nên khoá
	// xAI không bao giờ bị coi là biết chắc (chỉ biết khuôn OpenAI).
	{ID: ProfileXAI, Label: "xAI", BaseURL: "https://api.x.ai/v1", Auth: AuthBearer, Hidden: true,
		Formats: map[string]string{KindEmbed: "openai", KindRerank: "openai"}},
	{ID: ProfileTEI, Label: "Text Embeddings Inference (tự host)", Auth: AuthBearer,
		BaseHint: "http://<máy chủ TEI>:8080",
		Formats:  map[string]string{KindRerank: "tei"}, KeyAddress: KeyAddressURL},
	{ID: ProfileCompat, Label: "Tương thích OpenAI (vLLM, Ollama, SiliconFlow...)", Auth: AuthBearer,
		BaseHint: "https://<địa chỉ>/v1",
		Formats:  map[string]string{KindEmbed: "openai", KindRerank: "openai", KindSystemOne: ""}, KeyAddress: KeyAddressURL},
}

// ProfileByID trả hồ sơ theo mã.
func ProfileByID(id string) (Profile, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// ProfilesShown trả mọi hồ sơ hiện trong ô chọn, cùng một thứ tự cho cả bốn
// tab. Ô chọn tự làm mờ nhà không có loại API của tab (theo Formats) kèm lý do,
// thay vì mỗi tab một danh sách khác nhau.
func ProfilesShown() []Profile {
	out := []Profile{}
	for _, p := range profiles {
		if !p.Hidden {
			out = append(out, p)
		}
	}
	return out
}

// kindLabels là tên hiển thị của bốn loại API.
var kindLabels = map[string]string{
	KindEmbed: "Embeddings", KindRerank: "Rerank", KindLive: "Gemini Live", KindSystemOne: "Decision",
}

// UnsupportedReason là câu giải thích vì sao khoá ở endpoint này không dùng
// được cho loại API kind; rỗng khi dùng được (hoặc chưa biết chắc).
func (e Endpoint) UnsupportedReason(kind string) string {
	if kind == "" || e.Supports(kind) {
		return ""
	}
	return e.Profile.Label + " không có " + kindLabels[kind]
}

// ProfileForBase nhận ra hồ sơ chính chủ từ tên miền của một địa chỉ.
func ProfileForBase(base string) (Profile, bool) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return Profile{}, false
	}
	h := strings.ToLower(u.Hostname())
	for _, p := range profiles {
		for _, ph := range p.Hosts {
			if h == ph {
				return p, true
			}
		}
	}
	return Profile{}, false
}

// credKindProfile là khuôn của từng loại credential trong config.yaml của CPA.
var credKindProfile = map[string]string{
	"gemini:apikey":              ProfileGemini,
	"gemini-interactions:apikey": ProfileGemini,
	"claude:apikey":              ProfileAnthropic,
	"codex:apikey":               ProfileOpenAI,
	"xai:apikey":                 ProfileXAI,
}

// DefaultBaseForCredKind là địa chỉ một credential CPA dùng khi khối để trống
// base-url. Rỗng khi loại ấy không có địa chỉ chung (vertex, openai-compatibility).
func DefaultBaseForCredKind(kind string) string {
	if p, ok := ProfileByID(credKindProfile[kind]); ok {
		return p.BaseURL
	}
	return ""
}

// Endpoint là nơi một khoá được gọi và cách gọi nó.
type Endpoint struct {
	BaseURL string
	Profile Profile
	// Known: địa chỉ là địa chỉ chính chủ của hồ sơ, nên Formats nói chắc nhà ấy
	// có hay không có loại API nào. Sai thì chỉ biết khuôn.
	Known bool
}

// Supports nói khoá ở endpoint này có thể phục vụ loại API không. Chỉ trả
// false khi biết CHẮC là không.
func (e Endpoint) Supports(kind string) bool {
	if !e.Known {
		return true
	}
	_, ok := e.Profile.Formats[kind]
	return ok
}

// Dialect là dialect của loại API theo khuôn của endpoint; rỗng khi không biết.
func (e Endpoint) Dialect(kind string) string {
	return e.Profile.Formats[kind]
}

// ForKind trả endpoint đã đặt đúng gốc của một loại API. Nhà định danh bằng
// Account ID có gốc khác nhau theo loại API (Cloudflare: Decision và Rerank
// gọi ".../ai", Embeddings gọi ".../ai/v1"), nên khoá mượn từ nguồn loại khác
// phải đổi gốc trước khi gọi; không có bước này nguồn Decision mượn khoá của
// nguồn Embeddings Cloudflare gọi ".../ai/v1/run" và luôn hỏng.
func (e Endpoint) ForKind(kind string) Endpoint {
	tpl := e.Profile.BaseTemplates[kind]
	if tpl == "" {
		return e
	}
	if root := CloudflareAPIRoot(e.BaseURL); root != "" {
		e.BaseURL = root
		if strings.HasSuffix(tpl, "/v1") {
			e.BaseURL += "/v1"
		}
	}
	return e
}

// Auth là kiểu gửi khoá của endpoint, mặc định Bearer.
func (e Endpoint) Auth() string {
	if e.Profile.Auth != "" {
		return e.Profile.Auth
	}
	return AuthBearer
}

func endpointFor(base, fallbackProfile string) Endpoint {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if p, ok := ProfileForBase(base); ok {
		return Endpoint{BaseURL: base, Profile: p, Known: true}
	}
	p, _ := ProfileByID(fallbackProfile)
	if p.ID == "" {
		p, _ = ProfileByID(ProfileCompat)
	}
	return Endpoint{BaseURL: base, Profile: p}
}

// CredentialEndpoint là endpoint của một credential trong config.yaml của CPA,
// theo đúng mặc định của CPA khi khối để trống base-url.
func CredentialEndpoint(c catalog.ConfigCredential) Endpoint {
	base := strings.TrimSpace(c.BaseURL)
	if base == "" {
		base = DefaultBaseForCredKind(c.Kind)
	}
	return endpointFor(base, credKindProfile[c.Kind])
}

// SourceEndpoint là endpoint của khoá riêng một nguồn MKP. Nguồn Gemini (Live,
// hay Embeddings khuôn gemini) để trống địa chỉ là gọi Google.
func SourceEndpoint(src Source) Endpoint {
	base := strings.TrimSpace(src.BaseURL)
	fallback := ""
	if src.Dialect == "gemini" || src.Kind == KindLive {
		fallback = ProfileGemini
		if base == "" {
			base = GeminiBaseURL
		}
	}
	return endpointFor(base, fallback)
}

// BorrowedEndpoint là endpoint chung của các khoá mượn trong members, đã đặt
// đúng gốc của loại API kind (xem ForKind). ok=false khi không có khoá mượn
// nào. Khoá mượn thuộc từ hai nhóm trở lên là lỗi: một nguồn chỉ có một địa chỉ
// và một khuôn gọi.
func BorrowedEndpoint(members []ResolvedMember, kind string) (Endpoint, bool, error) {
	var ep Endpoint
	group := ""
	var labels []string
	for _, m := range members {
		if m.Group == "" {
			continue
		}
		if group == "" {
			group, ep = m.Group, m.Borrowed
			labels = append(labels, groupLabel(m))
			continue
		}
		if m.Group != group {
			labels = append(labels, groupLabel(m))
		}
	}
	if len(labels) > 1 {
		return Endpoint{}, true, fmt.Errorf("%w: chỉ được mượn khoá của MỘT nhà cung cấp (một nhóm credential CPA hoặc một nguồn MKP), đang chọn: %s",
			ErrInvalid, strings.Join(labels, ", "))
	}
	return ep.ForKind(kind), group != "", nil
}

// GroupBase là phần địa chỉ dùng để gom khoá mượn thành nhóm. Nhà định danh
// bằng Account ID gom mọi tài khoản của nó thành một nhóm (mỗi khoá vẫn gọi
// tài khoản của mình, xem MemberEndpoint); nhà khác gom theo địa chỉ.
func GroupBase(ep Endpoint) string {
	if len(ep.Profile.BaseTemplates) > 0 && CloudflareAPIRoot(ep.BaseURL) != "" {
		return ep.Profile.ID + ":{account_id}"
	}
	return ep.BaseURL
}

func groupLabel(m ResolvedMember) string {
	base := m.Borrowed.BaseURL
	if base == "" {
		base = "không có địa chỉ"
	}
	if strings.HasPrefix(m.Group, "mkp:") {
		return strings.TrimPrefix(m.Group, "mkp:") + " (" + base + ")"
	}
	prov := strings.TrimPrefix(m.Group, "cpa:")
	if i := strings.IndexByte(prov, '|'); i >= 0 {
		prov = prov[:i]
	}
	return prov + " (" + base + ")"
}

// MemberEndpoint là nơi một khoá của nguồn src thực sự gọi, theo loại API của
// nguồn. Luật, theo thứ tự: địa chỉ riêng của khoá (khoá gắn với tài khoản hay
// máy chủ của nó) > Base URL người vận hành điền cho nguồn > địa chỉ của chính
// khoá mượn (mỗi khoá mượn giữ địa chỉ của nó: hai token Cloudflare của hai tài
// khoản gọi hai tài khoản) > mặc định của nguồn. Khuôn còn {account_id} không
// bao giờ được trả về như một địa chỉ gọi.
func MemberEndpoint(src Source, m ResolvedMember) Endpoint {
	own := m.Group == "" && m.BorrowedFrom == ""
	if own && strings.TrimSpace(m.BaseURL) != "" {
		ep := endpointFor(m.BaseURL, "")
		if !ep.Known {
			// Địa chỉ riêng của máy chủ tự host: khuôn và kiểu khoá vẫn của nguồn.
			src.BaseURL = m.BaseURL
			return SourceEndpoint(src)
		}
		return ep.ForKind(src.Kind)
	}
	if b := strings.TrimSpace(src.BaseURL); b != "" && !IsAccountTemplate(b) {
		return SourceEndpoint(src).ForKind(src.Kind)
	}
	if m.Group != "" {
		return m.Borrowed.ForKind(src.Kind)
	}
	ep := SourceEndpoint(src)
	if IsAccountTemplate(ep.BaseURL) {
		ep.BaseURL = ""
	}
	return ep
}

// EffectiveEndpoint là nơi một nguồn thực sự gọi. Luật, theo thứ tự:
// Base URL người vận hành điền > endpoint của khoá mượn > mặc định của nguồn
// (Gemini cho Live và Embeddings khuôn gemini). fromBorrow=true khi địa chỉ
// lấy từ khoá mượn: lúc ấy khuôn và kiểu gửi khoá cũng là của khoá mượn.
func EffectiveEndpoint(src Source, members []ResolvedMember) (Endpoint, bool) {
	if strings.TrimSpace(src.BaseURL) != "" {
		return SourceEndpoint(src), false
	}
	if ep, ok, err := BorrowedEndpoint(members, src.Kind); ok && err == nil {
		return ep, true
	}
	return SourceEndpoint(src), false
}
