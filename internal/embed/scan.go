package embed

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

var errNoConfig = errors.New("chưa tìm thấy config.yaml của CPA")

// DetectedByOwn: model của một nguồn riêng. Người vận hành thêm nguồn ấy chính
// để phục vụ embeddings, nên mọi model của nó là model embedding.
const DetectedByOwn = "own"

// target là một model embedding trên một credential.
type target struct {
	CredentialID string
	Model        string
	Upstream     string
	Provider     string
	Dialect      string
	DetectedBy   string
}

// dialectOf chọn giao thức gọi theo loại khối credential.
//
// Gemini và Interactions dùng chung khoá của Google AI Studio và cùng địa chỉ
// generativelanguage. Bốn loại kia gọi theo lối OpenAI: Codex và xAI chính là
// API của OpenAI và xAI; khối Claude thường trỏ về một cổng trung gian, và
// nhiều cổng như vậy có thêm /v1/embeddings — lần gọi thử sẽ nói có hay không.
// Vertex chưa có bộ gọi (cần một khoá để đo trước khi viết).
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

// endpointOf dựng địa chỉ gọi của một giao thức. Địa chỉ gốc mặc định lấy đúng
// từ các bộ gọi của máy chủ (gemini_executor, claude_executor) cho khối không
// khai base-url; Codex thì khác máy chủ có chủ đích: máy chủ gọi
// chatgpt.com/backend-api/codex vốn không có embeddings, còn khoá API của
// OpenAI gọi được api.openai.com/v1. Ba giao thức kiểu OpenAI dùng chung địa
// chỉ gốc, mỗi giao thức một đường.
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
			// Khối Claude khai địa chỉ gốc không kèm /v1, vì bộ gọi của máy
			// chủ tự nối /v1/messages.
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
		return base + map[string]string{
			ProtocolOpenAI:     "/embeddings",
			ProtocolMultimodal: "/multimodalembeddings",
			ProtocolContextual: "/contextualizedembeddings",
		}[protocol]
	}
	return ""
}

// excluded nói một model có bị khối loại trừ không, theo luật ký tự đại diện
// của máy chủ: '*' khớp mọi chuỗi, không phân biệt chữ hoa.
func excluded(patterns []string, m catalog.ConfigModel) bool {
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		re, err := regexp.Compile("(?i)^" + strings.ReplaceAll(regexp.QuoteMeta(p), `\*`, ".*") + "$")
		if err != nil {
			continue
		}
		if re.MatchString(strings.TrimSpace(m.Name)) || re.MatchString(m.Exposed()) {
			return true
		}
	}
	return false
}

// KindCount là số đo của một loại khối credential trong lần quét.
type KindCount struct {
	Kind        string `json:"kind"`
	Dialect     string `json:"dialect"`
	Credentials int    `json:"credentials"`
	Disabled    int    `json:"disabled"`
	// Models là số cặp credential và model khối ấy khai; Embedding là phần
	// được nhận ra là model embedding.
	Models    int `json:"models"`
	Embedding int `json:"embedding"`
}

// ScanReport là kết quả lần quét gần nhất.
type ScanReport struct {
	At         int64       `json:"at"`
	ConfigPath string      `json:"config_path"`
	Targets    int         `json:"targets"`
	Kinds      []KindCount `json:"kinds"`
	Error      string      `json:"error,omitempty"`
}

// Scan đọc config.yaml, ghi lại embed_targets, và trả số đo của lần quét.
//
// Hàng là số liệu suy ra: thêm hàng mới, cập nhật hàng cũ, xoá hàng config
// không còn khai. Đổi tên gửi nhà cung cấp hay giao thức của một cặp là một
// model KHÁC, nên trạng thái gọi thử về lại từ đầu. Công tắc enabled của người
// vận hành thì giữ.
func (s *Service) Scan() (ScanReport, error) {
	report := ScanReport{At: store.Now(), ConfigPath: s.configPath()}
	list, _, err := s.sources()
	if err != nil {
		report.Error = err.Error()
		s.setLast(report)
		return report, err
	}
	marks, errMarks := s.marks()
	if errMarks != nil {
		report.Error = errMarks.Error()
		s.setLast(report)
		return report, errMarks
	}

	kinds := map[string]*KindCount{}
	var targets []target
	for _, c := range list {
		d := c.Dialect
		k := kinds[c.Kind]
		if k == nil {
			k = &KindCount{Kind: c.Kind, Dialect: d}
			kinds[c.Kind] = k
		}
		k.Credentials++
		if c.Disabled {
			k.Disabled++
			continue
		}
		for _, m := range c.Models {
			exposed := m.Exposed()
			upstream := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			if upstream == "" {
				upstream = exposed
			}
			if exposed == "" || excluded(c.Excluded, m) {
				continue
			}
			k.Models++
			why := DetectedByOwn
			if !c.Own {
				why = s.detect(upstream, exposed, marks)
			}
			if why == "" {
				continue
			}
			k.Embedding++
			targets = append(targets, target{
				CredentialID: c.ID, Model: exposed, Upstream: upstream,
				Provider: c.Provider, Dialect: d, DetectedBy: why,
			})
		}
	}
	for _, k := range kinds {
		report.Kinds = append(report.Kinds, *k)
	}
	sort.Slice(report.Kinds, func(i, j int) bool { return report.Kinds[i].Kind < report.Kinds[j].Kind })
	report.Targets = len(targets)

	if errWrite := s.writeTargets(targets, report.At); errWrite != nil {
		report.Error = errWrite.Error()
		s.setLast(report)
		return report, errWrite
	}
	s.setLast(report)
	return report, nil
}

// detect trả lý do model là embedding, rỗng khi không phải. Hỏi cả tên gửi
// nhà cung cấp lẫn tên khách gọi: alias có thể là tên hiển thị không nói gì.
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

func (s *Service) writeTargets(targets []target, at int64) error {
	return s.DB.Tx(func(tx *sql.Tx) error {
		for _, t := range targets {
			state := StatePending
			if t.Dialect == "" {
				state = StateUnsupported
			}
			// Đổi tên gửi nhà cung cấp hay giao thức là một model KHÁC: kết quả
			// gọi thử từng giao thức của model cũ không còn đúng.
			if _, err := tx.Exec(`
				DELETE FROM embed_protocols
				 WHERE credential_id = ? AND model = ? AND EXISTS (
				       SELECT 1 FROM embed_targets
				        WHERE credential_id = ? AND model = ? AND (upstream <> ? OR dialect <> ?))`,
				t.CredentialID, t.Model, t.CredentialID, t.Model, t.Upstream, t.Dialect); err != nil {
				return fmt.Errorf("dọn kết quả gọi thử của %s: %w", t.Model, err)
			}
			if _, err := tx.Exec(`
				INSERT INTO embed_targets
					(credential_id, model, upstream, provider, dialect, detected_by, state, seen_at)
				VALUES (?,?,?,?,?,?,?,?)
				ON CONFLICT(credential_id, model) DO UPDATE SET
					provider    = excluded.provider,
					detected_by = excluded.detected_by,
					seen_at     = excluded.seen_at,
					state = CASE WHEN embed_targets.upstream <> excluded.upstream
					              OR embed_targets.dialect <> excluded.dialect
					             THEN excluded.state ELSE embed_targets.state END,
					state_at = CASE WHEN embed_targets.upstream <> excluded.upstream
					                 OR embed_targets.dialect <> excluded.dialect
					                THEN 0 ELSE embed_targets.state_at END,
					http_status = CASE WHEN embed_targets.upstream <> excluded.upstream
					                    OR embed_targets.dialect <> excluded.dialect
					                   THEN 0 ELSE embed_targets.http_status END,
					detail = CASE WHEN embed_targets.upstream <> excluded.upstream
					               OR embed_targets.dialect <> excluded.dialect
					              THEN '' ELSE embed_targets.detail END,
					upstream = excluded.upstream,
					dialect  = excluded.dialect`,
				t.CredentialID, t.Model, t.Upstream, t.Provider, t.Dialect, t.DetectedBy,
				state, at); err != nil {
				return fmt.Errorf("ghi model embedding %s: %w", t.Model, err)
			}
		}
		if _, err := tx.Exec(`DELETE FROM embed_targets WHERE seen_at < ?`, at); err != nil {
			return fmt.Errorf("dọn model embedding config không còn khai: %w", err)
		}
		if _, err := tx.Exec(`
			DELETE FROM embed_protocols WHERE NOT EXISTS (
			       SELECT 1 FROM embed_targets t
			        WHERE t.credential_id = embed_protocols.credential_id AND t.model = embed_protocols.model)`); err != nil {
			return fmt.Errorf("dọn kết quả gọi thử của model không còn khai: %w", err)
		}
		return nil
	})
}

func (s *Service) marks() (map[string]bool, error) {
	rows, err := s.DB.SQL().Query(`SELECT model FROM embed_marks`)
	if err != nil {
		return nil, fmt.Errorf("đọc model đã đánh dấu: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out[m] = true
	}
	return out, rows.Err()
}

func (s *Service) setLast(r ScanReport) {
	s.mu.Lock()
	s.last = r
	s.mu.Unlock()
}
