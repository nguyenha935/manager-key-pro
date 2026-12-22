package embed

import (
	"errors"
	"net/url"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

var errNoConfig = errors.New("chưa tìm thấy config.yaml của CPA")

const DetectedByOwn = extraprov.DetectedByOwn

type target struct {
	CredentialID string
	Model        string
	Upstream     string
	Provider     string
	Dialect      string
	DetectedBy   string
}

func dialectOf(kind string) string {
	switch {
	case kind == "gemini:apikey", kind == "gemini-interactions:apikey":
		return DialectGemini
	case kind == "codex:apikey", kind == "xai:apikey", kind == "claude:apikey",
		strings.HasPrefix(kind, "openai-compatibility:"):
		return DialectOpenAI
	}
	return ""
}

func endpointOf(c catalog.ConfigCredential, protocol, upstream string) string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	switch protocol {
	case ProtocolGemini:
		if base == "" {
			base = "https://generativelanguage.googleapis.com"
		}
		return base + "/v1beta/models/" + url.PathEscape(upstream) + ":batchEmbedContents"
	case ProtocolOpenAI, ProtocolMultimodal, ProtocolContextual:
		switch {
		case base != "" && c.Kind == "claude:apikey" && !strings.HasSuffix(base, "/v1"):
			base += "/v1"
		case base == "" && c.Kind == "codex:apikey":
			base = "https://api.openai.com/v1"
		case base == "" && c.Kind == "xai:apikey":
			base = "https://api.x.ai/v1"
		case base == "" && c.Kind == "claude:apikey":
			base = "https://api.anthropic.com/v1"
		}
		if base == "" {
			return ""
		}
		// Hai đường riêng của Voyage (multimodal, contextual) chỉ có ở Voyage và
		// ở cổng phục vụ khuôn Voyage có địa chỉ lạ (MongoDB Atlas). Nhà chính chủ
		// khác không có: đo 2026-12-07 trên Cloudflare, cả hai trả 400 "No route
		// for that URI" ở mọi lượt gọi thử.
		if protocol != ProtocolOpenAI {
			if p, ok := extraprov.ProfileForBase(base); ok && p.ID != extraprov.ProfileVoyage {
				return ""
			}
		}
		if protocol == ProtocolOpenAI && isCohereHost(base) && !strings.HasSuffix(strings.ToLower(base), "/compatibility/v1") {
			// Cohere mở embeddings khuôn OpenAI ở /compatibility/v1 (đo
			// 2026-12-07 bằng khoá thật).
			base += "/compatibility/v1"
		}
		return base + map[string]string{
			ProtocolOpenAI:     "/embeddings",
			ProtocolMultimodal: "/multimodalembeddings",
			ProtocolContextual: "/contextualizedembeddings",
		}[protocol]
	}
	return ""
}

// isCohereHost nói địa chỉ là API chính chủ của Cohere.
func isCohereHost(base string) bool {
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "api.cohere.com" || h == "api.cohere.ai"
}

type KindCount struct {
	Kind        string `json:"kind"`
	Dialect     string `json:"dialect"`
	Credentials int    `json:"credentials"`
	Disabled    int    `json:"disabled"`
	Models      int    `json:"models"`
	Embedding   int    `json:"embedding"`
}

type ScanReport struct {
	At         int64       `json:"at"`
	ConfigPath string      `json:"config_path"`
	Targets    int         `json:"targets"`
	Kinds      []KindCount `json:"kinds"`
	Error      string      `json:"error,omitempty"`
}

// Scan quét config.yaml và nguồn riêng, gom cụm CPA (5B), ghi extra_targets.
func (s *Service) Scan() (ScanReport, error) {
	report := ScanReport{At: store.Now(), ConfigPath: s.configPath()}
	// Đọc chặt, xem HostCache.Serving.
	host, err := s.credentials()
	if errors.Is(err, errNoConfig) {
		err = nil
	}
	var units []extraprov.ScanUnit
	if err == nil {
		units, err = s.unitsFrom(host)
	}
	if err != nil {
		report.Error = err.Error()
		s.setLast(report)
		return report, err
	}
	marksList, errMarks := extraprov.ListMarks(s.DB, extraprov.KindEmbed)
	if errMarks != nil {
		report.Error = errMarks.Error()
		s.setLast(report)
		return report, errMarks
	}
	marks := make(map[string]bool, len(marksList))
	for _, m := range marksList {
		marks[m] = true
	}

	kinds := map[string]*KindCount{}
	ensureKind := func(kind, dialect string) *KindCount {
		k := kinds[kind]
		if k == nil {
			k = &KindCount{Kind: kind, Dialect: dialect}
			kinds[kind] = k
		}
		return k
	}
	// Ghi nhận cả credential CPA bị tắt vào thống kê Kinds.
	for _, c := range host.Credentials {
		if c.Disabled {
			k := ensureKind(c.Kind, dialectOf(c.Kind))
			k.Credentials++
			k.Disabled++
		}
	}

	unitsByID := make(map[string]extraprov.ScanUnit, len(units))
	var desired []extraprov.DesiredTarget
	for _, u := range units {
		unitsByID[u.UnitID] = u
		k := ensureKind(u.Kind, u.Dialect)
		nCreds := len(u.Members)
		if nCreds == 0 {
			nCreds = 1
		}
		k.Credentials += nCreds
		for _, m := range u.Models {
			exposed := m.Exposed()
			upstream := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			if upstream == "" {
				upstream = exposed
			}
			if exposed == "" || catalog.Excluded(u.Excluded, m) {
				continue
			}
			k.Models++
			why := DetectedByOwn
			if !u.IsOwn {
				why = s.detect(upstream, exposed, marks)
			}
			if why == "" {
				continue
			}
			k.Embedding++
			desired = append(desired, extraprov.DesiredTarget{
				UnitID: u.UnitID, Model: exposed, Upstream: upstream,
				Provider: u.Provider, Dialect: u.Dialect, DetectedBy: why,
			})
		}
	}
	for _, k := range kinds {
		report.Kinds = append(report.Kinds, *k)
	}
	sort.Slice(report.Kinds, func(i, j int) bool { return report.Kinds[i].Kind < report.Kinds[j].Kind })
	report.Targets = len(desired)

	if _, errWrite := extraprov.SyncTargets(s.DB, extraprov.KindEmbed, desired, unitsByID, report.At); errWrite != nil {
		report.Error = errWrite.Error()
		s.setLast(report)
		return report, errWrite
	}
	s.setLast(report)
	return report, nil
}

func (s *Service) detect(upstream, exposed string, marks map[string]bool) string {
	for _, name := range []string{upstream, exposed} {
		if ok, why := pricing.IsEmbedding(s.DB, name); ok {
			return why
		}
	}
	if marks[pricing.Canonical(exposed)] || marks[pricing.Canonical(upstream)] {
		return DetectedByOperator
	}
	return ""
}

func (s *Service) setLast(r ScanReport) {
	s.mu.Lock()
	s.last = r
	s.mu.Unlock()
}
