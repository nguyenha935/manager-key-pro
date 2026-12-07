package systemone

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

type CPACredential struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
}

type Overview struct {
	Sources          []Source                          `json:"sources"`
	Providers        []Source                          `json:"providers"`
	CPACredentials   []CPACredential                   `json:"cpa_credentials"`
	Borrowable       extraprov.BorrowableOptions       `json:"borrowable"`
	UnsupportedOAuth []extraprov.UnsupportedOAuthGroup `json:"unsupported_oauth"`
	DefaultBaseURL   string                            `json:"default_base_url"`
	ConfigError      string                            `json:"config_error,omitempty"`
}

func (s *Service) Overview() (Overview, error) {
	out := Overview{
		DefaultBaseURL: DefaultBaseURL,
		Sources:        []Source{},
		Providers:      []Source{},
		CPACredentials: []CPACredential{},
		Borrowable: extraprov.BorrowableOptions{
			Providers:        []extraprov.BorrowableProvider{},
			UnsupportedOAuth: []extraprov.UnsupportedOAuthGroup{},
		},
		UnsupportedOAuth: []extraprov.UnsupportedOAuthGroup{},
	}
	sources, err := s.Sources()
	if err != nil {
		return out, err
	}
	out.Sources = sources
	out.Providers = sources
	host, errHost := s.hostCredentials()
	if errHost != nil {
		out.ConfigError = "không đọc được config.yaml của CPA: " + errHost.Error()
	} else {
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
	}
	if b, errB := extraprov.BuildBorrowable(s.DB, host, "", extraprov.KindSystemOne); errB == nil {
		out.Borrowable = b
		out.UnsupportedOAuth = b.UnsupportedOAuth
	}
	return out, nil
}

const probeState = "Đây là một lượt gọi thử của Manager Key Pro."

func (s *Service) ProbeSource(ctx context.Context, id, model string) (Probe, error) {
	src, err := extraprov.GetSource(s.DB, extraprov.KindSystemOne, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Probe{}, invalid("không có nguồn %s", id)
		}
		return Probe{}, err
	}
	pick, upstreamName := "", ""
	for _, m := range src.Models {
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
	ups, why := s.upstreamsOfSource(src, host, hostErr)
	if why != "" || len(ups) == 0 {
		p.State, p.Detail = ProbeFailed, why
		s.recordProbe(id, p)
		return p, nil
	}
	questions, _ := json.Marshal(map[string]any{
		"is_test": map[string]any{"type": "noul", "instructions": "Is this a test request?"},
	})
	state, _ := json.Marshal(probeState)
	req := decideRequest{model: pick, raw: map[string]json.RawMessage{"state": state, "questions": questions}}

	limit := len(ups)
	if limit > extraprov.MaxProbeMembers {
		limit = extraprov.MaxProbeMembers
	}
	var res callResult
	for i := 0; i < limit; i++ {
		rTry, attempts := s.dial(ctx, ups[i], upstreamName, req, true)
		p.Attempts = append(p.Attempts, attempts...)
		res = rTry
		if res.answered {
			break
		}
		v := classify(res)
		if v == verdictClient || v == verdictModel {
			break
		}
	}
	p.HTTPStatus = res.status
	switch {
	case res.answered:
		s.unrest(id)
		p.State, p.Detail = ProbeOK, "trả answers"
		if rt, ok := s.route(id, ups[0].Base); ok {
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
