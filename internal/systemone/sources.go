package systemone

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ErrInvalid là lỗi do người nhập, không phải do hệ.
var ErrInvalid = extraprov.ErrInvalid

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Source là một nguồn như trang quản trị thấy: giữ đủ toàn bộ trường JSON cũ
// đồng thời bổ sung các trường đa khoá/prefix/headers của extraprov.
type Source struct {
	ID           string                `json:"id"`
	Provider     string                `json:"provider"`
	Name         string                `json:"name"`
	Dialect      string                `json:"dialect,omitempty"`
	BaseURL      string                `json:"base_url"`
	KeyFrom      string                `json:"key_from"`
	KeyFromLabel string                `json:"key_from_label"`
	KeyLast4     string                `json:"key_last4"`
	HasKey       bool                  `json:"has_key"`
	KeyCount     int                   `json:"key_count"`
	ProxyURL     string                `json:"proxy_url"`
	Prefix       string                `json:"prefix,omitempty"`
	Headers      map[string]string     `json:"headers,omitempty"`
	Models       []catalog.ConfigModel `json:"models"`
	Excluded     []string              `json:"excluded,omitempty"`
	BorrowRefs   []string              `json:"borrow_refs"`
	// EffectiveBaseURL và BaseFrom: xem extraprov.Source.
	EffectiveBaseURL string              `json:"effective_base_url,omitempty"`
	BaseFrom         string              `json:"base_from,omitempty"`
	Keys             []extraprov.KeyView `json:"keys"`
	Priority         int                 `json:"priority"`
	Disabled         bool                `json:"disabled"`
	Probe            Probe               `json:"probe"`
	Route            Route               `json:"route"`
	Cooling          int64               `json:"cooling"`
	CreatedAt        int64               `json:"created_at"`
	UpdatedAt        int64               `json:"updated_at"`
	Error            string              `json:"error,omitempty"`
}

// Probe là kết quả lần gọi thử gần nhất của một nguồn.
type Probe struct {
	State      string    `json:"state"`
	At         int64     `json:"at"`
	Model      string    `json:"model"`
	HTTPStatus int       `json:"http_status"`
	Detail     string    `json:"detail"`
	Attempts   []Attempt `json:"attempts,omitempty"`
}

const (
	ProbeOK     = "ok"
	ProbeFailed = "failed"
)

// SourceInput là thứ người vận hành gửi lên (hỗ trợ cả khuôn cũ và khuôn đa khoá mới).
type SourceInput struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Dialect    string                `json:"dialect"`
	BaseURL    string                `json:"base_url"`
	KeyFrom    string                `json:"key_from"`
	APIKey     string                `json:"api_key"`
	ClearKey   bool                  `json:"clear_key"`
	ProxyURL   string                `json:"proxy_url"`
	Prefix     string                `json:"prefix"`
	Headers    map[string]string     `json:"headers"`
	Models     []catalog.ConfigModel `json:"models"`
	Excluded   []string              `json:"excluded"`
	BorrowRefs []string              `json:"borrow_refs"`
	Keys       []extraprov.KeyInput  `json:"keys"`
	Priority   int                   `json:"priority"`
	Disabled   bool                  `json:"disabled"`
}

func (in *SourceInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.KeyFrom = strings.TrimSpace(in.KeyFrom)
	in.APIKey = strings.TrimSpace(in.APIKey)
	in.ProxyURL = strings.TrimSpace(in.ProxyURL)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		return invalid("tên gọi phải có, tối đa 60 ký tự")
	}
	if in.BaseURL == "" && len(in.BorrowRefs) == 0 && in.KeyFrom == "" {
		in.BaseURL = DefaultBaseURL
	}
	for _, raw := range []string{in.BaseURL, in.ProxyURL} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.Scheme == "" {
			return invalid("địa chỉ %q không đọc được", raw)
		}
	}
	if len(in.Keys) == 0 && len(in.BorrowRefs) == 0 && in.KeyFrom != "" && in.APIKey != "" {
		return invalid("chọn MỘT nguồn khoá: credential của CPA hoặc khoá riêng")
	}
	models, errM := extraprov.ValidateModels(in.Models, false)
	if errM != nil {
		return errM
	}
	if len(models) == 0 {
		return invalid("cần ít nhất một model")
	}
	in.Models = models
	return nil
}

func toExtraInput(in SourceInput) extraprov.SourceInput {
	return extraprov.SourceInput{
		ID:         in.ID,
		Name:       in.Name,
		Dialect:    in.Dialect,
		BaseURL:    in.BaseURL,
		ProxyURL:   in.ProxyURL,
		Prefix:     in.Prefix,
		Headers:    in.Headers,
		Models:     in.Models,
		Excluded:   in.Excluded,
		BorrowRefs: in.BorrowRefs,
		Keys:       in.Keys,
		APIKey:     in.APIKey,
		ClearKey:   in.ClearKey,
		KeyFrom:    in.KeyFrom,
		Priority:   in.Priority,
		Disabled:   in.Disabled,
	}
}

func fromExtraSource(src extraprov.Source) Source {
	return Source{
		ID:               src.ID,
		Provider:         src.Provider,
		Name:             src.Name,
		Dialect:          src.Dialect,
		BaseURL:          src.BaseURL,
		KeyFrom:          src.KeyFrom,
		KeyFromLabel:     src.KeyFromLabel,
		KeyLast4:         src.KeyLast4,
		HasKey:           src.HasKey,
		KeyCount:         src.KeyCount,
		ProxyURL:         src.ProxyURL,
		Prefix:           src.Prefix,
		Headers:          src.Headers,
		Models:           src.Models,
		Excluded:         src.Excluded,
		BorrowRefs:       src.BorrowRefs,
		Keys:             src.Keys,
		EffectiveBaseURL: src.EffectiveBaseURL,
		BaseFrom:         src.BaseFrom,
		Priority:         src.Priority,
		Disabled:         src.Disabled,
		Probe: Probe{
			State:      src.Probe.State,
			At:         src.Probe.At,
			Model:      src.Probe.Model,
			HTTPStatus: src.Probe.Status,
			Detail:     src.Probe.Detail,
		},
		CreatedAt: src.CreatedAt,
		UpdatedAt: src.UpdatedAt,
		Error:     src.Error,
	}
}

// SaveSource thêm hoặc sửa một nguồn trên extra_sources/extra_source_keys.
func (s *Service) SaveSource(in SourceInput) (Source, error) {
	if err := in.normalize(); err != nil {
		return Source{}, err
	}
	if in.KeyFrom != "" && len(in.BorrowRefs) == 0 {
		if strings.HasPrefix(in.KeyFrom, "mkp-") {
			src, errGet := extraprov.GetSourceByID(s.DB, in.KeyFrom)
			if errGet != nil {
				return Source{}, invalid("không thấy nguồn %s để mượn khoá", in.KeyFrom)
			}
			if !src.HasKey {
				return Source{}, invalid("nguồn %s không có khoá để mượn", in.KeyFrom)
			}
		} else {
			host, err := s.hostCredentials()
			if err != nil {
				return Source{}, fmt.Errorf("đọc config.yaml của CPA để tìm credential %s: %w", in.KeyFrom, err)
			}
			if _, ok := findCredential(host, in.KeyFrom); !ok {
				return Source{}, invalid("config.yaml của CPA không có credential %s", in.KeyFrom)
			}
		}
	}
	needEnc := in.APIKey != ""
	for _, k := range in.Keys {
		if strings.TrimSpace(k.APIKey) != "" {
			needEnc = true
			break
		}
	}
	if needEnc && len(s.Secret) != 32 {
		return Source{}, fmt.Errorf("khoá mã hoá của plugin không dùng được, không lưu được khoá riêng")
	}

	host, hostErr := s.hostCredentials()
	saved, err := extraprov.SaveSource(s.DB, s.Secret, extraprov.KindSystemOne, toExtraInput(in), extraprov.SaveOptions{
		Host:           &host,
		DefaultBaseURL: DefaultBaseURL,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Source{}, invalid("không có nguồn %s", in.ID)
		}
		return Source{}, err
	}
	s.unrest(saved.ID)
	if !saved.HasKey && len(saved.BorrowRefs) == 0 {
		logf("nguồn %s không có khoá nào", saved.ID)
	}
	extraprov.EnrichSourceView(s.DB, s.Secret, host, s.accountLabels(), &saved)
	out := fromExtraSource(saved)
	ups, _ := s.upstreamsOfSource(saved, host, hostErr)
	out.Route = s.routeShown(out, ups)
	return out, nil
}

// routeShown là đường đã dò để hiện trên trang: đúng đường các lượt gọi đang dùng. Nguồn
// mượn khoá để trống Base URL, và khoá có khi mang địa chỉ riêng, nên không tra được bằng
// địa chỉ đã lưu. Nguồn không còn khoá nào gọi được thì mới tra theo địa chỉ ấy.
func (s *Service) routeShown(src Source, ups []upstream) Route {
	for _, u := range ups {
		if u.Route != nil {
			return *u.Route
		}
	}
	rt, _ := s.route(src.ID, src.BaseURL)
	return rt
}

// DeleteSource xoá một nguồn khỏi extra_sources/extra_source_keys và xoá đường đã dò.
func (s *Service) DeleteSource(id string) error {
	if err := extraprov.DeleteSource(s.DB, extraprov.KindSystemOne, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return invalid("không có nguồn %s", id)
		}
		return err
	}
	s.unrest(id)
	s.forgetRoute(id)
	return nil
}

func findCredential(host catalog.HostCredentials, id string) (catalog.ConfigCredential, bool) {
	for _, c := range host.Credentials {
		if c.ID == id {
			return c, true
		}
	}
	return catalog.ConfigCredential{}, false
}

// sourceRow giữ lại để các unit test cũ như TestNguonMuonKhoaBoTieuDeTheCho biên dịch và chạy nguyên bản.
type sourceRow struct {
	Source
	cipher, nonce []byte
}

// upstream là một khoá gọi đã giải thuộc một nguồn System One.
// ID là mã khoá (truyền vào scheduler/cooldown/settlement), SourceID là mã nguồn gốc (truyền vào systemone_paths).
type upstream struct {
	ID         string
	SourceID   string
	Provider   string
	Base       string
	Prefix     string
	Excluded   []string
	Route      *Route
	Candidates []callCandidate
	APIKey     string
	ProxyURL   string
	Headers    map[string]string
	Models     []catalog.ConfigModel
	Priority   int
	// Auth là kiểu gửi khoá BẮT BUỘC: khoá mượn gọi đúng địa chỉ của chủ nó thì
	// gửi đúng kiểu của chủ nó, không dò kiểu khác.
	Auth string
}

func (u upstream) sourceID() string {
	if u.SourceID != "" {
		return u.SourceID
	}
	return u.ID
}

func (u upstream) providerName() string {
	if u.Provider != "" {
		return u.Provider
	}
	return OwnProvider
}

// upstreamOf giữ tương thích cho unit test nội bộ (TestNguonMuonKhoaBoTieuDeTheCho).
func (s *Service) upstreamOf(r sourceRow, host catalog.HostCredentials, hostErr error) (upstream, string) {
	if r.Error != "" {
		return upstream{}, r.Error
	}
	u := upstream{
		ID: r.ID, SourceID: r.ID, Provider: r.Provider,
		Base: normBase(r.BaseURL), Prefix: r.Prefix, Excluded: r.Excluded,
		Candidates: callCandidates(r.BaseURL),
		ProxyURL:   r.ProxyURL, Models: r.Models, Priority: r.Priority,
	}
	if rt, ok := s.route(r.ID, r.BaseURL); ok {
		u.Route = &rt
	}
	switch {
	case r.KeyFrom != "":
		if hostErr != nil {
			return upstream{}, "không đọc được config.yaml của CPA: " + hostErr.Error()
		}
		c, ok := findCredential(host, r.KeyFrom)
		if !ok {
			return upstream{}, "config.yaml của CPA không còn credential " + r.KeyFrom
		}
		if c.Disabled {
			return upstream{}, "credential " + r.KeyFrom + " đang tắt trong config.yaml của CPA"
		}
		u.APIKey = c.APIKey
		if u.ProxyURL == "" {
			u.ProxyURL = c.ProxyURL
		}
		if u.ProxyURL == "" {
			u.ProxyURL = host.ProxyURL
		}
		hdrs := extraprov.CleanHeaders(c.Headers)
		for k, v := range extraprov.CleanHeaders(r.Headers) {
			hdrs[k] = v
		}
		if len(hdrs) > 0 {
			u.Headers = hdrs
		}
	case r.HasKey:
		key, err := crypto.DecryptKey(r.cipher, r.nonce, s.Secret)
		if err != nil {
			return upstream{}, "khoá mã hoá của plugin không giải được khoá của nguồn này"
		}
		u.APIKey = key
		if len(r.Headers) > 0 {
			u.Headers = extraprov.CleanHeaders(r.Headers)
		}
	default:
		if len(r.Headers) > 0 {
			u.Headers = extraprov.CleanHeaders(r.Headers)
		}
	}
	return u, ""
}

func hasNonOwnBorrowRef(refs []string) bool {
	for _, ref := range refs {
		r := strings.TrimSpace(ref)
		if r != "" && !strings.HasPrefix(r, "mkp-") {
			return true
		}
	}
	return false
}

func (s *Service) upstreamsOfSource(src extraprov.Source, host catalog.HostCredentials, hostErr error) ([]upstream, string) {
	if src.Error != "" {
		return nil, src.Error
	}
	if len(src.BorrowRefs) > 0 && hasNonOwnBorrowRef(src.BorrowRefs) && len(src.Keys) == 0 && hostErr != nil {
		return nil, "không đọc được config.yaml của CPA: " + hostErr.Error()
	}
	mems, why := extraprov.ResolveSourceMembers(s.DB, s.Secret, host, src)
	if len(mems) == 0 {
		if why == "" {
			why = "nguồn không có khoá hiệu lực"
		}
		return nil, why
	}
	if _, _, errB := extraprov.BorrowedEndpoint(mems, src.Kind); errB != nil && strings.TrimSpace(src.BaseURL) == "" {
		return nil, errB.Error()
	}
	ep, fromBorrow := extraprov.EffectiveEndpoint(src, mems)
	out := make([]upstream, 0, len(mems))
	for _, m := range mems {
		// Mỗi khoá gọi địa chỉ của nó: token Cloudflare của tài khoản nào thì
		// gọi tài khoản ấy (MemberEndpoint).
		me := extraprov.MemberEndpoint(src, m)
		mb := me.BaseURL
		// Địa chỉ chính chủ của một nhà (dù điền tay hay lấy từ khoá mượn): chỉ
		// gửi khoá theo kiểu của nhà ấy. Đo 2026-12-08 trên nguồn Gemini điền
		// sẵn Base URL: lượt dò gửi khoá Google bằng Bearer tới 9 đường sai.
		auth := ""
		switch {
		case me.Known:
			auth = me.Auth()
		case fromBorrow:
			auth = ep.Auth()
		}
		if strings.TrimSpace(mb) == "" {
			return nil, "nguồn chưa có địa chỉ: điền Base URL hoặc mượn khoá của một nhà cung cấp có địa chỉ"
		}
		var rtPtr *Route
		lookup := s.route
		if normBase(mb) != normBase(ep.BaseURL) {
			// Khoá có địa chỉ riêng: dùng đường đã dò của nguồn, dời sang gốc của khoá.
			lookup = s.routeAt
		}
		if rt, ok := lookup(src.ID, mb); ok {
			rtCopy := rt
			rtPtr = &rtCopy
		}
		base := normBase(mb)
		cands := callCandidates(mb)
		out = append(out, upstream{
			ID:         m.ID,
			SourceID:   src.ID,
			Provider:   src.Provider,
			Base:       base,
			Prefix:     src.Prefix,
			Excluded:   src.Excluded,
			Route:      rtPtr,
			Candidates: cands,
			APIKey:     m.APIKey,
			ProxyURL:   m.ProxyURL,
			Headers:    m.Headers,
			Models:     src.Models,
			Priority:   src.Priority,
			Auth:       auth,
		})
	}
	return out, ""
}

// upstreams trả mọi khoá gọi đang bật của các nguồn System One.
func (s *Service) upstreams() ([]upstream, catalog.HostCredentials, error) {
	srcs, err := extraprov.ListSources(s.DB, extraprov.KindSystemOne)
	if err != nil {
		return nil, catalog.HostCredentials{}, err
	}
	host := s.cache.Serving(s.configPath())
	var out []upstream
	for _, src := range srcs {
		if src.Disabled {
			continue
		}
		if ups, why := s.upstreamsOfSource(src, host, nil); why == "" {
			out = append(out, ups...)
		}
	}
	return out, host, nil
}

// Sources trả mọi nguồn cho trang quản trị, không kèm khoá.
func (s *Service) Sources() ([]Source, error) {
	srcs, err := extraprov.ListSources(s.DB, extraprov.KindSystemOne)
	if err != nil {
		return nil, err
	}
	host, hostErr := s.hostCredentials()
	labels := s.accountLabels()
	now := store.Now()
	out := make([]Source, 0, len(srcs))
	for i := range srcs {
		extraprov.EnrichSourceView(s.DB, s.Secret, host, labels, &srcs[i])
		ups, why := s.upstreamsOfSource(srcs[i], host, hostErr)
		if why != "" {
			srcs[i].Error = why
		}
		item := fromExtraSource(srcs[i])
		item.Route = s.routeShown(item, ups)
		if len(ups) > 0 {
			allCooling := true
			var soonest int64
			for _, u := range ups {
				if busy, until := s.cooling(u.ID, now); busy {
					if soonest == 0 || until < soonest {
						soonest = until
					}
				} else {
					allCooling = false
				}
			}
			if allCooling && soonest > 0 {
				item.Cooling = soonest
			}
		} else if busy, until := s.cooling(item.ID, now); busy {
			item.Cooling = until
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *Service) ServesLookup(model string) (bool, bool) {
	if strings.TrimSpace(model) == "" || s == nil || s.DB == nil {
		return true, false
	}
	return s.Serves(model), true
}

func (s *Service) Serves(model string) bool {
	name := strings.TrimSpace(model)
	if name == "" || s == nil || s.DB == nil {
		return false
	}
	srcs, err := extraprov.ListSources(s.DB, extraprov.KindSystemOne)
	if err != nil {
		return false
	}
	host, _ := s.hostCredentials()
	for _, src := range srcs {
		if src.Disabled {
			continue
		}
		for _, m := range src.Models {
			if catalog.Excluded(src.Excluded, m) {
				continue
			}
			if extraprov.MatchModel(src.Prefix, host.ForceModelPrefix, m.Exposed(), name) {
				return true
			}
		}
	}
	return false
}

func (s *Service) accountLabels() map[string]string {
	out := map[string]string{}
	if s == nil || s.DB == nil {
		return out
	}
	rows, err := s.DB.SQL().Query(`SELECT id, COALESCE(label, '') FROM upstream_accounts`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, label string
		if rows.Scan(&id, &label) == nil {
			out[id] = label
		}
	}
	return out
}

func (s *Service) recordProbe(id string, p Probe) {
	if err := extraprov.RecordSourceProbe(s.DB, extraprov.KindSystemOne, id, extraprov.ProbeSummary{
		State:  p.State,
		At:     p.At,
		Model:  p.Model,
		Status: p.HTTPStatus,
		Detail: truncate(p.Detail, 300),
	}); err != nil {
		logf("ghi kết quả gọi thử %s: %v", id, err)
	}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
