package live

import (
	"errors"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ModelView là một cặp khối Gemini và model Live trên trang quản trị.
type ModelView struct {
	CredentialID string `json:"credential_id"`
	Label        string `json:"label"`
	// Model là tên khách gọi, Upstream là tên gửi Google.
	Model    string `json:"model"`
	Upstream string `json:"upstream"`
	// DetectedBy nói vì sao model được coi là model Live: "realtime" khi nguồn
	// giá khai mode realtime, "name" khi tên có chữ live.
	DetectedBy string `json:"detected_by"`
	Disabled   bool   `json:"disabled"`
	// Cooling là mốc (ms) credential hết nghỉ, 0 khi không nghỉ.
	Cooling int64 `json:"cooling"`
}

// SessionView là một phiên đang mở.
type SessionView struct {
	ID           string `json:"id"`
	KeyID        string `json:"key_id"`
	KeyName      string `json:"key_name"`
	Model        string `json:"model"`
	CredentialID string `json:"credential_id"`
	StartedAt    int64  `json:"started_at"`
	LastActive   int64  `json:"last_active"`
	Turns        int    `json:"turns"`
}

// Overview là phần Gemini Live của trang API bổ sung.
type Overview struct {
	// Paths là các đường khách gọi trên cổng trang người dùng.
	Paths []string `json:"paths"`
	// Credentials là số khối Gemini khai trong config.yaml.
	Credentials int           `json:"credentials"`
	Models      []ModelView   `json:"models"`
	Sessions    []SessionView `json:"sessions"`
	// ConfigError là lỗi đọc config.yaml, rỗng khi đọc được.
	ConfigError string `json:"config_error,omitempty"`
}

// Overview đọc các model Live khai trong config.yaml và các phiên đang mở.
//
// Đường Live nhận MỌI model khai trên khối Gemini và để Google quyết định model
// nào nói chuyện được. Danh sách ở đây chỉ để người vận hành thấy: nó giữ model
// mà nguồn giá khai mode realtime (litellm làm vậy cho cả họ Live), cộng model
// có chữ live trong tên cho model nguồn giá chưa biết.
func (s *Service) Overview() (Overview, error) {
	out := Overview{Models: []ModelView{}, Sessions: []SessionView{}}
	for _, v := range Versions {
		out.Paths = append(out.Paths, Path(v))
	}
	realtime, err := s.realtimeModels()
	if err != nil {
		return out, err
	}
	labels, err := s.labels()
	if err != nil {
		return out, err
	}
	creds, _, errCreds := s.credentials()
	switch {
	case errors.Is(errCreds, errNoConfig):
		out.ConfigError = errCreds.Error()
	case errCreds != nil:
		out.ConfigError = "đọc config.yaml: " + errCreds.Error()
	}
	out.Credentials = len(creds)
	now := store.Now()
	for _, c := range creds {
		_, until := s.cooling(c.ID, now)
		if until <= now {
			until = 0
		}
		for _, m := range c.Models {
			name := strings.TrimSpace(m.Name)
			if name == "" || catalog.Excluded(c.Excluded, m) {
				continue
			}
			why := ""
			switch {
			case realtime[pricing.Canonical(name)] || realtime[pricing.Canonical(m.Exposed())]:
				why = "realtime"
			case liveName(name) || liveName(m.Exposed()):
				why = "name"
			default:
				continue
			}
			out.Models = append(out.Models, ModelView{
				CredentialID: c.ID, Label: labels[c.ID], Model: m.Exposed(), Upstream: name,
				DetectedBy: why, Disabled: c.Disabled, Cooling: until,
			})
		}
	}
	sort.SliceStable(out.Models, func(i, j int) bool { return out.Models[i].Model < out.Models[j].Model })

	s.mu.Lock()
	list := make([]*session, 0, len(s.sessions))
	for sess := range s.sessions {
		list = append(list, sess)
	}
	s.mu.Unlock()
	for _, sess := range list {
		sess.mu.Lock()
		out.Sessions = append(out.Sessions, SessionView{
			ID: sess.id, KeyID: sess.keyID, KeyName: sess.keyName, Model: sess.model,
			CredentialID: sess.cred.ID, StartedAt: sess.started,
			LastActive: sess.lastActive.Load(), Turns: sess.turns,
		})
		sess.mu.Unlock()
	}
	sort.Slice(out.Sessions, func(i, j int) bool { return out.Sessions[i].StartedAt > out.Sessions[j].StartedAt })
	return out, nil
}

// liveName nói tên model có chữ live đứng riêng: gemini-3.8-live và
// gemini-live-2.5-flash có, olive-7b thì không.
func liveName(model string) bool {
	for _, tok := range strings.FieldsFunc(strings.ToLower(model), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if tok == "live" {
			return true
		}
	}
	return false
}

// realtimeModels trả mọi model mà một nguồn giá khai mode realtime, theo tên
// đã chuẩn hoá.
func (s *Service) realtimeModels() (map[string]bool, error) {
	rows, err := s.DB.SQL().Query(`SELECT DISTINCT model FROM model_modes WHERE mode = 'realtime'`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out[pricing.Canonical(m)] = true
		if i := strings.LastIndex(m, "/"); i >= 0 {
			out[pricing.Canonical(m[i+1:])] = true
		}
	}
	return out, rows.Err()
}

// labels trả nhãn của mọi credential trong danh mục.
func (s *Service) labels() (map[string]string, error) {
	rows, err := s.DB.SQL().Query(`SELECT id, label FROM upstream_accounts`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var id, label string
		if err := rows.Scan(&id, &label); err != nil {
			return nil, err
		}
		out[id] = label
	}
	return out, rows.Err()
}
