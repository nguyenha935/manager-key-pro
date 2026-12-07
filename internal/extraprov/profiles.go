package extraprov

import (
	"fmt"
	"net/url"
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
		Formats: map[string]string{KindRerank: "cohere"}},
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
	{ID: ProfileScaleDown, Label: "ScaleDown", BaseURL: "https://api.scaledown.ai",
		Hosts: []string{"api.scaledown.ai"}, Auth: AuthXAPI,
		Formats: map[string]string{KindSystemOne: ""}},
	{ID: ProfileFoundry, Label: "Microsoft Foundry", Auth: AuthBearer,
		BaseHint: "https://<tài nguyên Foundry>/providers/microsoft",
		Formats:  map[string]string{KindSystemOne: ""}},
	{ID: ProfileCloudflare, Label: "Cloudflare Workers AI", Auth: AuthBearer,
		BaseHint: "https://api.cloudflare.com/client/v4/accounts/<mã tài khoản>/ai",
		Formats:  map[string]string{KindSystemOne: ""}},
	{ID: ProfileAnthropic, Label: "Anthropic", BaseURL: "https://api.anthropic.com",
		Hosts: []string{"api.anthropic.com"}, Auth: AuthXAPI,
		Formats: map[string]string{}},
	// xAI không khai Hosts: chưa tra được xAI mở embeddings hay rerank, nên khoá
	// xAI không bao giờ bị coi là biết chắc (chỉ biết khuôn OpenAI).
	{ID: ProfileXAI, Label: "xAI", BaseURL: "https://api.x.ai/v1", Auth: AuthBearer,
		Formats: map[string]string{KindEmbed: "openai", KindRerank: "openai"}},
	{ID: ProfileTEI, Label: "Text Embeddings Inference (tự host)", Auth: AuthBearer,
		BaseHint: "http://<máy chủ TEI>:8080",
		Formats:  map[string]string{KindRerank: "tei"}},
	{ID: ProfileCompat, Label: "Tương thích OpenAI (vLLM, Ollama, SiliconFlow...)", Auth: AuthBearer,
		BaseHint: "https://<địa chỉ>/v1",
		Formats:  map[string]string{KindEmbed: "openai", KindRerank: "openai", KindSystemOne: ""}},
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

// ProfilesFor trả các hồ sơ phục vụ một loại API, theo thứ tự hiển thị.
func ProfilesFor(kind string) []Profile {
	var out []Profile
	for _, p := range profiles {
		if _, ok := p.Formats[kind]; ok {
			out = append(out, p)
		}
	}
	return out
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

// BorrowedEndpoint là endpoint chung của các khoá mượn trong members. ok=false
// khi không có khoá mượn nào. Khoá mượn thuộc từ hai nhóm trở lên là lỗi: một
// nguồn chỉ có một địa chỉ và một khuôn gọi.
func BorrowedEndpoint(members []ResolvedMember) (Endpoint, bool, error) {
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
	return ep, group != "", nil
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

// EffectiveEndpoint là nơi một nguồn thực sự gọi. Luật, theo thứ tự:
// Base URL người vận hành điền > endpoint của khoá mượn > mặc định của nguồn
// (Gemini cho Live và Embeddings khuôn gemini). fromBorrow=true khi địa chỉ
// lấy từ khoá mượn: lúc ấy khuôn và kiểu gửi khoá cũng là của khoá mượn.
func EffectiveEndpoint(src Source, members []ResolvedMember) (Endpoint, bool) {
	if strings.TrimSpace(src.BaseURL) != "" {
		return SourceEndpoint(src), false
	}
	if ep, ok, err := BorrowedEndpoint(members); ok && err == nil {
		return ep, true
	}
	return SourceEndpoint(src), false
}
