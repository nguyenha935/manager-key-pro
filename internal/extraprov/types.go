// Package extraprov giữ hạ tầng dùng chung bậc 3 cho bốn đường API bổ sung của
// MKP (Embeddings, Rerank, Gemini Live, System One): kho nguồn riêng đa khoá,
// mượn khoá đa nguồn (API key), gom cụm credential CPA giữ công tắc từng khoá
// lẻ (5B), khớp prefix theo force-model-prefix (CPA 8.1.2), và lấy danh sách
// model có dự phòng từ bảng giá.
package extraprov

import (
	"errors"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

const (
	KindEmbed     = "embed"
	KindRerank    = "rerank"
	KindLive      = "live"
	KindSystemOne = "systemone"

	StatePending     = "pending"
	StateOK          = "ok"
	StateFailed      = "failed"
	StateUnsupported = "unsupported"

	DetectedByName     = "name"
	DetectedByLiteLLM  = "litellm"
	DetectedByOperator = "operator"
	DetectedByOwn      = "own"

	// MaxProbeMembers là trần số khoá ĐANG BẬN thử khi dò một đơn vị, xem ProbeKeys.
	MaxProbeMembers = 3
)

// ErrInvalid là lỗi dữ liệu người nhập, không phải lỗi hệ thống.
var ErrInvalid = errors.New("dữ liệu không hợp lệ")

// KeyView là bản xem an toàn của một khoá riêng trong extra_source_keys: không
// bao giờ chứa bản rõ hay bản mã, chỉ bốn ký tự cuối để phân biệt.
type KeyView struct {
	ID        string `json:"id"`
	Seq       int    `json:"seq"`
	Label     string `json:"label"`
	KeyLast4  string `json:"key_last4"`
	ProxyURL  string `json:"proxy_url"`
	BaseURL   string `json:"base_url,omitempty"`
	Disabled  bool   `json:"disabled"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	Error     string `json:"error,omitempty"`
}

// KeyInput là một dòng khoá người vận hành gửi lên trong danh sách keys.
// Nếu ID khác rỗng và APIKey rỗng khi sửa nguồn -> giữ nguyên bản mã cũ.
type KeyInput struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	APIKey   string `json:"api_key"`
	ProxyURL string `json:"proxy_url"`
	// BaseURL là địa chỉ riêng của khoá (xem Profile.KeyAddress); rỗng là
	// dùng địa chỉ của nguồn.
	BaseURL  string `json:"base_url"`
	Disabled bool   `json:"disabled"`
}

// ProbeSummary là kết quả lần dò gần nhất gắn với nguồn (dùng cho System One
// và các nguồn muốn lưu dấu lần thử).
type ProbeSummary struct {
	State  string `json:"state"`
	At     int64  `json:"at"`
	Model  string `json:"model"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
}

// Source là một nguồn riêng lưu trong extra_sources kèm danh sách KeyView.
// Giữ đủ các trường cũ (key_from, key_from_label, key_last4, has_key) để giao
// diện hiện tại đọc không vỡ trước khi nâng cấp sang PR 3.
type Source struct {
	ID           string                `json:"id"`
	Kind         string                `json:"kind"`
	Provider     string                `json:"provider"`
	Name         string                `json:"name"`
	Dialect      string                `json:"dialect"`
	BaseURL      string                `json:"base_url"`
	ProxyURL     string                `json:"proxy_url"`
	Prefix       string                `json:"prefix"`
	Headers      map[string]string     `json:"headers"`
	Models       []catalog.ConfigModel `json:"models"`
	Excluded     []string              `json:"excluded"`
	BorrowRefs   []string              `json:"borrow_refs"`
	Keys         []KeyView             `json:"keys"`
	KeyFrom      string                `json:"key_from"`
	KeyFromLabel string                `json:"key_from_label,omitempty"`
	KeyLast4     string                `json:"key_last4"`
	HasKey       bool                  `json:"has_key"`
	KeyCount     int                   `json:"key_count"`
	Priority     int                   `json:"priority"`
	Disabled     bool                  `json:"disabled"`
	Probe        ProbeSummary          `json:"probe"`
	CreatedAt    int64                 `json:"created_at"`
	UpdatedAt    int64                 `json:"updated_at"`
	Error        string                `json:"error,omitempty"`
	// EffectiveBaseURL là địa chỉ nguồn thực sự gọi, BaseFrom nói nó lấy từ
	// đâu: "source" (người vận hành điền), "borrow" (theo khoá mượn),
	// "default" (mặc định của đường, ví dụ Google cho Live) hay "key" (mỗi khoá
	// gọi địa chỉ riêng của nó, ví dụ Account ID của từng token Cloudflare).
	EffectiveBaseURL string `json:"effective_base_url,omitempty"`
	BaseFrom         string `json:"base_from,omitempty"`
}

// SourceInput là payload tạo/sửa một nguồn riêng. Hỗ trợ cả khuôn đa khoá mới
// (keys + borrow_refs) lẫn khuôn cũ (api_key + clear_key + key_from).
type SourceInput struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Dialect    string                `json:"dialect"`
	BaseURL    string                `json:"base_url"`
	ProxyURL   string                `json:"proxy_url"`
	Prefix     string                `json:"prefix"`
	Headers    map[string]string     `json:"headers"`
	Models     []catalog.ConfigModel `json:"models"`
	Excluded   []string              `json:"excluded"`
	BorrowRefs []string              `json:"borrow_refs"`
	Keys       []KeyInput            `json:"keys"`
	APIKey     string                `json:"api_key"`
	ClearKey   bool                  `json:"clear_key"`
	KeyFrom    string                `json:"key_from"`
	Priority   int                   `json:"priority"`
	Disabled   bool                  `json:"disabled"`
}

// SaveOptions cấu hình luật kiểm tra riêng của từng đường API bổ sung.
type SaveOptions struct {
	RequireBaseURL  bool
	DefaultBaseURL  string
	AllowedDialects []string
	DefaultDialect  string
	RequireKey      bool
	// Host là các credential trong config.yaml của CPA, để giải khoá mượn khi
	// lưu (kiểm một nhóm, lấy địa chỉ và khuôn của khoá mượn).
	Host *catalog.HostCredentials
}

// ResolvedMember là một khoá gọi thật trong RAM (không bao giờ tuần tự hoá ra JSON).
type ResolvedMember struct {
	ID           string            `json:"-"`
	SourceID     string            `json:"-"`
	Provider     string            `json:"-"`
	Label        string            `json:"-"`
	APIKey       string            `json:"-"`
	ProxyURL     string            `json:"-"`
	Headers      map[string]string `json:"-"`
	BorrowedFrom string            `json:"-"`
	// Borrowed là endpoint của chủ khoá mượn (credential CPA hay nguồn MKP);
	// rỗng với khoá riêng của chính nguồn. Group là mã nhóm mượn: mọi khoá mượn
	// của một nguồn phải chung một nhóm.
	Borrowed Endpoint `json:"-"`
	Group    string   `json:"-"`
	// BaseURL là địa chỉ riêng của khoá (khoá gắn với tài khoản hay máy chủ
	// của nó). Sau OwnScanUnit nó là địa chỉ GỌI của khoá theo loại API của
	// nguồn; rỗng là gọi theo địa chỉ của đơn vị.
	BaseURL string `json:"-"`
}

// SwitchID là mã mà công tắc của khoá (disabled_members) ghi theo.
//
// Khoá mượn mang mã của NGUỒN khi nó là khoá duy nhất, và mã riêng khi nguồn có thêm khoá.
// Công tắc theo mã ấy thì khoá mượn đã tắt chạy lại đúng lúc khoá riêng bị tắt; nên với
// khoá mượn, công tắc luôn theo mã riêng.
func (m ResolvedMember) SwitchID() string {
	if m.BorrowedFrom == "" {
		return m.ID
	}
	return VirtualBorrowID(m.SourceID, m.BorrowedFrom)
}

// ScanUnit là đơn vị quét và lưu trong extra_targets: một cụm CPA (>=2 khoá
// cùng chữ ký), một credential CPA đơn lẻ, hoặc một nguồn riêng MKP.
type ScanUnit struct {
	UnitID string
	// ClusterID là mã cụm của khối CPA này, có cả khi khối chỉ còn một khoá.
	ClusterID string
	IsCluster bool
	IsOwn     bool
	Provider  string
	Kind      string
	Dialect   string
	BaseURL   string
	ProxyURL  string
	Prefix    string
	Headers   map[string]string
	Models    []catalog.ConfigModel
	Excluded  []string
	Priority  int
	Members   []ResolvedMember
}

// MemberIDs là mã của mọi khoá trong đơn vị.
func (u ScanUnit) MemberIDs() []string { return MemberIDs(u.Members) }

// ContainsMember báo đơn vị có chứa khoá thành viên mang ID đó không.
func (u ScanUnit) ContainsMember(id string) bool {
	for _, m := range u.Members {
		if m.ID == id {
			return true
		}
	}
	return false
}

// TargetMemberView là bản xem từng khoá thành viên trong một TargetView (5B).
type TargetMemberView struct {
	CredentialID string `json:"credential_id"`
	Label        string `json:"label"`
	Enabled      bool   `json:"enabled"`
	Cooling      bool   `json:"cooling,omitempty"`
}

// TargetRow ánh xạ một hàng trong extra_targets.
type TargetRow struct {
	Kind            string
	UnitID          string
	Model           string
	Upstream        string
	Provider        string
	Dialect         string
	DetectedBy      string
	State           string
	StateAt         int64
	HTTPStatus      int
	Detail          string
	Dims            int
	UsageReported   bool
	Enabled         bool
	DisabledMembers []string
	SeenAt          int64
}

// OnlySwitch nói hàng của đơn vị u đang vắng mặt và chỉ còn để nhớ công tắc (xem
// switches.go): trang không vẽ nó, nên cũng không phục vụ model ấy. Nguồn riêng thì khác:
// nguồn vừa bật lại phục vụ ngay bằng hàng cũ, không chờ lượt quét.
func (r TargetRow) OnlySwitch(u ScanUnit) bool { return r.SeenAt == 0 && !u.IsOwn }

// ProtocolRow ánh xạ một hàng trong extra_protocols.
type ProtocolRow struct {
	Kind       string `json:"-"`
	UnitID     string `json:"-"`
	Model      string `json:"-"`
	Protocol   string `json:"protocol"`
	State      string `json:"state"`
	HTTPStatus int    `json:"http_status"`
	Detail     string `json:"detail"`
	Dims       int    `json:"dims,omitempty"`
	StateAt    int64  `json:"state_at"`
}

// DesiredTarget là cặp (unit, model) tìm thấy trong lượt quét hiện tại.
type DesiredTarget struct {
	UnitID     string
	Model      string
	Upstream   string
	Provider   string
	Dialect    string
	DetectedBy string
}

// SyncResult tóm tắt thay đổi của SyncTargets.
type SyncResult struct {
	Total   int
	Added   int
	Updated int
	Removed int
}

// BorrowableCredential là một khoá API key có thể mượn.
type BorrowableCredential struct {
	Ref          string `json:"ref"`
	CredentialID string `json:"credential_id"`
	Provider     string `json:"provider"`
	Label        string `json:"label"`
	BaseURL      string `json:"base_url,omitempty"`
	// BaseDefault: khối không khai địa chỉ, BaseURL là mặc định của nhà ấy.
	BaseDefault bool   `json:"base_default,omitempty"`
	Source      string `json:"source"`
}

// BorrowableProvider gom các khoá API key mượn được theo nhà cung cấp.
type BorrowableProvider struct {
	Provider    string                 `json:"provider"`
	Label       string                 `json:"label"`
	Source      string                 `json:"source"`
	Count       int                    `json:"count"`
	Credentials []BorrowableCredential `json:"credentials"`
	// BaseURL là địa chỉ chung của cả nhóm (rỗng khi các khoá khác địa chỉ),
	// Profile và ProfileLabel là hồ sơ nhà cung cấp của nhóm.
	BaseURL      string `json:"base_url,omitempty"`
	Profile      string `json:"profile,omitempty"`
	ProfileLabel string `json:"profile_label,omitempty"`
	// Dialect là khuôn của loại API đang xem theo nhóm khoá này (rỗng khi
	// không biết); nguồn để trống Base URL mà mượn nhóm này sẽ dùng khuôn ấy.
	Dialect string `json:"dialect,omitempty"`
	// Unsupported khác rỗng khi nhóm BIẾT CHẮC không phục vụ loại API đang
	// xem: cây vẫn hiện nhóm (mờ, kèm câu này) để khoá đã thêm ở tab khác không
	// biến mất không lời giải thích; lưu nguồn mượn nhóm ấy vẫn bị từ chối.
	Unsupported string `json:"unsupported,omitempty"`
}

// UnsupportedOAuthGroup thống kê chỉ-đọc các tài khoản OAuth đang hoạt động
// nhưng chưa hỗ trợ mượn trực tiếp vì host.auth.get không làm mới token (Điểm 2).
type UnsupportedOAuthGroup struct {
	Provider string `json:"provider"`
	Count    int    `json:"count"`
	Reason   string `json:"reason"`
}

// BorrowableOptions là danh sách nguồn mượn khoá hợp nhất cho giao diện.
type BorrowableOptions struct {
	Providers        []BorrowableProvider    `json:"providers"`
	UnsupportedOAuth []UnsupportedOAuthGroup `json:"unsupported_oauth"`
	// Profiles là mọi nhà cung cấp có sẵn cấu hình (cùng một danh sách cho cả
	// bốn tab); Formats của từng nhà nói nó có loại API đang xem không.
	Profiles []Profile `json:"profiles"`
}

// FetchModelsRequest là đầu vào cho POST /admin/api/<kind>/models/fetch.
type FetchModelsRequest struct {
	SourceID   string            `json:"source_id"`
	Kind       string            `json:"kind"`
	Dialect    string            `json:"dialect"`
	BaseURL    string            `json:"base_url"`
	ProxyURL   string            `json:"proxy_url"`
	APIKey     string            `json:"api_key"`
	KeyFrom    string            `json:"key_from"`
	BorrowRefs []string          `json:"borrow_refs"`
	Headers    map[string]string `json:"headers"`
}

// FetchedModel là một model trả về từ endpoint /models hoặc dự phòng bảng giá.
type FetchedModel struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name,omitempty"`
	Mode            string `json:"mode,omitempty"`
	FromCatalogHint bool   `json:"from_catalog_hint,omitempty"`
}

// FetchModelsResult là kết quả lấy danh sách model.
type FetchModelsResult struct {
	Models []FetchedModel `json:"models"`
	Source string         `json:"source"`
	Detail string         `json:"detail,omitempty"`
}
