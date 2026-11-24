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
// định, và DÒ LẠI đường gọi từ đầu: thử mọi đường đã biết (routes.go), đường
// trả answers được lưu là RouteOK. Không đường nào trả answers thì đường đầu
// tiên có thật (không 404/405, ví dụ 401/402 vì khoá hay credit) được lưu là
// RouteTentative, để lượt gọi thật vẫn biết đi đâu. Attempts kể từng đường.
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
	body, err := requestBody(decideRequest{raw: map[string]json.RawMessage{"state": state, "questions": questions}}, upstreamName)
	if err != nil {
		return Probe{}, err
	}
	var tentative *callResult
	tentativeURL := ""
	for _, ep := range u.Candidates {
		res := s.send(ctx, u, ep, body, pick)
		note := res.message
		if classify(res) == verdictOK {
			note = "trả answers"
		}
		p.Attempts = append(p.Attempts, Attempt{URL: showURL(ep), Status: res.status, Note: note})
		if classify(res) == verdictOK {
			s.saveCall(id, u.Base, ep, RouteOK)
			s.unrest(id)
			p.State, p.HTTPStatus, p.Detail = ProbeOK, res.status, "trả answers qua "+showURL(ep)
			if res.usage {
				p.Detail += ", nhà cung cấp khai token"
			}
			s.recordProbe(id, p)
			return p, nil
		}
		if tentative == nil && res.status != 0 && !pathMissing(res.status) {
			r := res
			tentative, tentativeURL = &r, ep
		}
	}
	p.State = ProbeFailed
	if tentative != nil {
		s.saveCall(id, u.Base, tentativeURL, RouteTentative)
		p.HTTPStatus = tentative.status
		p.Detail = "đường " + showURL(tentativeURL) + " có thật nhưng chưa trả answers: " + tentative.message
	} else {
		p.Detail = "không đường gọi nào khớp (404/405 hoặc không kết nối được)"
	}
	s.recordProbe(id, p)
	return p, nil
}
