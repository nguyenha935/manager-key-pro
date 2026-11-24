package systemone

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// CPACredential là một credential của config.yaml mà nguồn có thể mượn khoá:
// chỉ tên và chỗ, KHÔNG BAO GIỜ có khoá.
type CPACredential struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
}

// Overview là toàn bộ tab Decision của trang API bổ sung.
type Overview struct {
	Sources        []Source        `json:"sources"`
	CPACredentials []CPACredential `json:"cpa_credentials"`
	DefaultBaseURL string          `json:"default_base_url"`
	ConfigError    string          `json:"config_error,omitempty"`
}

// Overview đọc mọi nguồn kèm danh sách credential CPA có khoá.
func (s *Service) Overview() (Overview, error) {
	out := Overview{DefaultBaseURL: DefaultBaseURL, Sources: []Source{}, CPACredentials: []CPACredential{}}
	sources, err := s.Sources()
	if err != nil {
		return out, err
	}
	out.Sources = sources
	host, errHost := s.hostCredentials()
	if errHost != nil {
		out.ConfigError = "không đọc được config.yaml của CPA: " + errHost.Error()
		return out, nil
	}
	labels := s.accountLabels()
	for _, c := range host.Credentials {
		if c.APIKey == "" {
			continue
		}
		label := labels[c.ID]
		if label == "" {
			label = c.ID
		}
		out.CPACredentials = append(out.CPACredentials, CPACredential{
			ID: c.ID, Label: label, Kind: c.Kind, BaseURL: c.BaseURL,
		})
	}
	sort.Slice(out.CPACredentials, func(i, j int) bool {
		return out.CPACredentials[i].Label < out.CPACredentials[j].Label
	})
	return out, nil
}

// probeState là trạng thái của lượt gọi thử, đi cùng MỘT câu hỏi có/không: đủ
// để nhà cung cấp trả answers và usage. Đo ngày 2026-11-23 trên OpenCode với
// jev-1.13-free: một câu dài tương đương tốn 290 token vào.
const probeState = "Đây là một lượt gọi thử của Manager Key Pro."

// ProbeSource gọi thử một nguồn bằng model đầu tiên của nó, hoặc model chỉ
// định, và DÒ LẠI đường gọi từ đầu theo luật ở routes.go (dial): đường trả
// answers được lưu là RouteOK; lỗi của nguồn (402, 429, 5xx, khoá bị mọi kiểu
// từ chối) lưu đường tạm, để lượt gọi thật vẫn biết đi đâu. Attempts kể từng
// lần thử: địa chỉ, khuôn thân, kiểu gửi khoá.
//
// Lượt gọi thử không đi qua cổng nhận và không tính tiền khách nào: nó là chi
// phí của người vận hành, vài trăm token mỗi đường có thật.
func (s *Service) ProbeSource(ctx context.Context, id, model string) (Probe, error) {
	r, err := s.sourceRow(id)
	if err != nil {
		return Probe{}, err
	}
	pick, upstreamName := "", ""
	for _, m := range r.Models {
		if model == "" || strings.EqualFold(m.Exposed(), model) {
			pick, upstreamName = m.Exposed(), m.Name
			break
		}
	}
	if pick == "" {
		return Probe{}, invalid("nguồn %s không khai model %s", id, model)
	}
	p := Probe{At: store.Now(), Model: pick, Attempts: []Attempt{}}
	host, hostErr := s.hostCredentials()
	u, why := s.upstreamOf(r, host, hostErr)
	if why != "" {
		p.State, p.Detail = ProbeFailed, why
		s.recordProbe(id, p)
		return p, nil
	}
	questions, _ := json.Marshal(map[string]any{
		"is_test": map[string]any{"type": "noul", "instructions": "Is this a test request?"},
	})
	state, _ := json.Marshal(probeState)
	req := decideRequest{model: pick, raw: map[string]json.RawMessage{"state": state, "questions": questions}}
	res, attempts := s.dial(ctx, u, upstreamName, req, true)
	p.Attempts = append(p.Attempts, attempts...)
	p.HTTPStatus = res.status
	switch {
	case res.answered:
		s.unrest(id)
		p.State, p.Detail = ProbeOK, "trả answers"
		if rt, ok := s.route(id, u.Base); ok {
			p.Detail += " qua " + showURL(rt.CallURL) + " (" + kindLabel(rt.CallKind) + ", khoá " + rt.CallAuth + ")"
		}
		if res.usage {
			p.Detail += ", nhà cung cấp khai token"
		}
	case res.status == 0 || pathMissing(res.status):
		p.State, p.Detail = ProbeFailed, "không đường gọi nào khớp (404/405 hoặc không kết nối được)"
		if res.message != "" && res.status == 0 {
			p.Detail += ": " + res.message
		}
	default:
		p.State, p.Detail = ProbeFailed, "chưa trả answers: "+res.message
	}
	s.recordProbe(id, p)
	return p, nil
}

// kindLabel là tên khuôn thân để hiện cho người vận hành.
func kindLabel(kind string) string {
	switch kind {
	case KindCloudflare:
		return "khuôn Cloudflare"
	case KindGoogle:
		return "khuôn Google"
	case KindOpenAI:
		return "khuôn OpenAI"
	}
	return "khuôn System One"
}
