package live

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ModelView là một cặp khối Gemini và model Live trên trang quản trị (giữ nguyên
// cho giao diện hiện tại & uicheck Audit-G3).
type ModelView struct {
	CredentialID string `json:"credential_id"`
	Label        string `json:"label"`
	Model        string `json:"model"`
	Upstream     string `json:"upstream"`
	DetectedBy   string `json:"detected_by"`
	Disabled     bool   `json:"disabled"`
	Cooling      int64  `json:"cooling"`
}

// TargetView là một cặp (cụm hoặc nguồn riêng, model Live) trong extra_targets.
type TargetView struct {
	CredentialID  string                       `json:"credential_id"`
	Provider      string                       `json:"provider"`
	Kind          string                       `json:"kind"`
	Label         string                       `json:"label"`
	Model         string                       `json:"model"`
	Upstream      string                       `json:"upstream"`
	Dialect       string                       `json:"dialect"`
	DetectedBy    string                       `json:"detected_by"`
	Enabled       bool                         `json:"enabled"`
	State         string                       `json:"state"`
	StateAt       int64                        `json:"state_at"`
	HTTPStatus    int                          `json:"http_status"`
	Detail        string                       `json:"detail"`
	Protocols     []extraprov.ProtocolRow      `json:"protocols"`
	Cooling       int64                        `json:"cooling"`
	IsCluster     bool                         `json:"is_cluster"`
	MemberCount   int                          `json:"member_count,omitempty"`
	ActiveMembers int                          `json:"active_members,omitempty"`
	Members       []extraprov.TargetMemberView `json:"members"`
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
// Giữ nguyên 100% 5 trường cũ (paths, credentials, models, sessions, config_error)
// và bổ sung các trường thống nhất cho PR 3.
type Overview struct {
	Paths            []string                          `json:"paths"`
	Credentials      int                               `json:"credentials"`
	Models           []ModelView                       `json:"models"`
	Sessions         []SessionView                     `json:"sessions"`
	ConfigError      string                            `json:"config_error,omitempty"`
	Syncing          bool                              `json:"syncing"`
	Scan             ScanReport                        `json:"scan"`
	Targets          []TargetView                      `json:"targets"`
	Marks            []string                          `json:"marks"`
	Providers        []Provider                        `json:"providers"`
	Sources          []Provider                        `json:"sources"`
	Borrowable       extraprov.BorrowableOptions       `json:"borrowable"`
	UnsupportedOAuth []extraprov.UnsupportedOAuthGroup `json:"unsupported_oauth"`
}

func (s *Service) Overview() (Overview, error) {
	out := Overview{
		Models:    []ModelView{},
		Sessions:  []SessionView{},
		Targets:   []TargetView{},
		Marks:     []string{},
		Providers: []Provider{},
		Sources:   []Provider{},
		Syncing:   s.syncing.Load(),
	}
	s.mu.Lock()
	out.Scan = s.last
	s.mu.Unlock()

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
	host, errHost := s.hostCredentials()
	switch {
	case errors.Is(errHost, errNoConfig):
		out.ConfigError = errHost.Error()
	case errHost != nil:
		out.ConfigError = "đọc config.yaml: " + errHost.Error()
	}
	var creds []catalog.ConfigCredential
	if errHost == nil {
		for _, c := range host.Credentials {
			if c.Kind == credentialKind {
				creds = append(creds, c)
			}
		}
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
				why = DetectedByRealtime
			case liveName(name) || liveName(m.Exposed()):
				why = DetectedByName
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

	// Bổ sung bảng targets / marks / providers / borrowable hợp nhất.
	units, _, _ := s.scanUnits()
	unitByID := map[string]extraprov.ScanUnit{}
	for _, u := range units {
		unitByID[u.UnitID] = u
	}
	if rows, errT := extraprov.ListTargets(s.DB, extraprov.KindLive); errT == nil {
		protos, _ := extraprov.ListProtocols(s.DB, extraprov.KindLive)
		for _, tr := range rows {
			if tr.SeenAt == 0 {
				continue // đang vắng mặt, xem extraprov.ListTargets
			}
			u, hasUnit := unitByID[tr.UnitID]
			kind := ""
			lbl := labels[tr.UnitID]
			isCluster := false
			memberCount := 0
			activeCount := 0
			var members []extraprov.TargetMemberView
			var coolUntil int64
			if hasUnit {
				kind = u.Kind
				isCluster = u.IsCluster
				memberCount = len(u.Members)
				activeCount = len(extraprov.ActiveMembers(u, tr.DisabledMembers))
				tr.Enabled = tr.Enabled && (memberCount == 0 || activeCount > 0)
				members = extraprov.BuildMemberViews(u, tr.Enabled, tr.DisabledMembers, func(cid string) bool {
					busy, _ := s.cooling(cid, now)
					return busy
				})
				for i := range members {
					if ml := labels[members[i].CredentialID]; ml != "" {
						members[i].Label = ml
					}
				}
				coolUntil = extraprov.UnitCooling(u, tr.DisabledMembers, func(cid string) (bool, int64) {
					return s.cooling(cid, now)
				})
				if lbl == "" {
					if isCluster {
						lbl = fmt.Sprintf("%s (%d/%d khoá)", u.Provider, activeCount, memberCount)
					} else if len(members) > 0 {
						lbl = members[0].Label
					}
				}
			} else if busy, until := s.cooling(tr.UnitID, now); busy {
				coolUntil = until
			}
			pRows := protos[[2]string{tr.UnitID, tr.Model}]
			if pRows == nil {
				pRows = []extraprov.ProtocolRow{}
			}
			if members == nil {
				members = []extraprov.TargetMemberView{}
			}
			out.Targets = append(out.Targets, TargetView{
				CredentialID:  tr.UnitID,
				Provider:      tr.Provider,
				Kind:          kind,
				Label:         lbl,
				Model:         tr.Model,
				Upstream:      tr.Upstream,
				Dialect:       tr.Dialect,
				DetectedBy:    tr.DetectedBy,
				Enabled:       tr.Enabled,
				State:         tr.State,
				StateAt:       tr.StateAt,
				HTTPStatus:    tr.HTTPStatus,
				Detail:        tr.Detail,
				Protocols:     pRows,
				Cooling:       coolUntil,
				IsCluster:     isCluster,
				MemberCount:   memberCount,
				ActiveMembers: activeCount,
				Members:       members,
			})
		}
	}
	if marks, errM := extraprov.ListMarks(s.DB, extraprov.KindLive); errM == nil && marks != nil {
		out.Marks = marks
	}
	if prs, errP := s.Providers(); errP == nil && prs != nil {
		out.Providers = prs
		out.Sources = prs
	}
	if b, errB := extraprov.BuildBorrowable(s.DB, host, "", extraprov.KindLive); errB == nil {
		out.Borrowable = b
		out.UnsupportedOAuth = b.UnsupportedOAuth
	} else {
		out.Borrowable = extraprov.BorrowableOptions{
			Providers:        []extraprov.BorrowableProvider{},
			UnsupportedOAuth: []extraprov.UnsupportedOAuthGroup{},
		}
		out.UnsupportedOAuth = []extraprov.UnsupportedOAuthGroup{}
	}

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

func (s *Service) realtimeModels() (map[string]bool, error) {
	if s == nil || s.DB == nil {
		return map[string]bool{}, nil
	}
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

func (s *Service) labels() (map[string]string, error) {
	if s == nil || s.DB == nil {
		return map[string]string{}, nil
	}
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
