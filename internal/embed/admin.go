package embed

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

type TargetView struct {
	CredentialID  string                       `json:"credential_id"`
	Label         string                       `json:"label"`
	Kind          string                       `json:"kind"`
	Provider      string                       `json:"provider"`
	Model         string                       `json:"model"`
	Upstream      string                       `json:"upstream"`
	Dialect       string                       `json:"dialect"`
	DetectedBy    string                       `json:"detected_by"`
	State         string                       `json:"state"`
	StateAt       int64                        `json:"state_at"`
	HTTPStatus    int                          `json:"http_status"`
	Detail        string                       `json:"detail"`
	Dims          int                          `json:"dims"`
	UsageReported bool                         `json:"usage_reported"`
	Enabled       bool                         `json:"enabled"`
	Cooling       int64                        `json:"cooling"`
	Protocols     []ProtocolView               `json:"protocols"`
	IsCluster     bool                         `json:"is_cluster,omitempty"`
	MemberCount   int                          `json:"member_count,omitempty"`
	ActiveMembers int                          `json:"active_members,omitempty"`
	Members       []extraprov.TargetMemberView `json:"members,omitempty"`
}

type ProtocolView struct {
	Protocol   string `json:"protocol"`
	State      string `json:"state"`
	HTTPStatus int    `json:"http_status"`
	Detail     string `json:"detail"`
	Dims       int    `json:"dims"`
}

type Overview struct {
	Scan             ScanReport                        `json:"scan"`
	Targets          []TargetView                      `json:"targets"`
	Marks            []string                          `json:"marks"`
	Providers        []Provider                        `json:"providers"`
	Sources          []Provider                        `json:"sources"`
	Borrowable       extraprov.BorrowableOptions       `json:"borrowable"`
	UnsupportedOAuth []extraprov.UnsupportedOAuthGroup `json:"unsupported_oauth"`
	Syncing          bool                              `json:"syncing"`
}

func (s *Service) Overview() (Overview, error) {
	out := Overview{
		Syncing:          s.syncing.Load(),
		Targets:          []TargetView{},
		Marks:            []string{},
		Providers:        []Provider{},
		Sources:          []Provider{},
		UnsupportedOAuth: []extraprov.UnsupportedOAuthGroup{},
	}
	s.mu.Lock()
	out.Scan = s.last
	s.mu.Unlock()

	units, host, _ := s.scanUnits()
	unitsByID := make(map[string]extraprov.ScanUnit, len(units))
	for _, u := range units {
		unitsByID[u.UnitID] = u
	}
	labels := s.accountLabels()

	protocols, err := s.protocolViews()
	if err != nil {
		return out, err
	}
	rows, err := extraprov.ListTargets(s.DB, extraprov.KindEmbed)
	if err != nil {
		return out, fmt.Errorf("đọc model embedding: %w", err)
	}
	now := store.Now()
	for _, r := range rows {
		if r.SeenAt == 0 {
			continue // đang vắng mặt, xem extraprov.ListTargets
		}
		v := TargetView{
			CredentialID:  r.UnitID,
			Label:         labels[r.UnitID],
			Kind:          kindOf(r.UnitID),
			Provider:      r.Provider,
			Model:         r.Model,
			Upstream:      r.Upstream,
			Dialect:       r.Dialect,
			DetectedBy:    r.DetectedBy,
			State:         r.State,
			StateAt:       r.StateAt,
			HTTPStatus:    r.HTTPStatus,
			Detail:        r.Detail,
			Dims:          r.Dims,
			UsageReported: r.UsageReported,
			Enabled:       r.Enabled,
			Protocols:     protocols[[2]string{r.UnitID, r.Model}],
		}
		if v.Protocols == nil {
			v.Protocols = []ProtocolView{}
		}
		if u, hasU := unitsByID[r.UnitID]; hasU {
			v.Kind = u.Kind
			v.IsCluster = u.IsCluster
			v.MemberCount = len(u.Members)
			v.ActiveMembers = len(extraprov.ActiveMembers(u, r.DisabledMembers))
			v.Enabled = v.Enabled && (v.MemberCount == 0 || v.ActiveMembers > 0)
			v.Members = extraprov.BuildMemberViews(u, r.Enabled, r.DisabledMembers, func(cid string) bool {
				busy, _ := s.cooling(cid, now)
				return busy
			})
			if v.Label == "" && u.IsCluster {
				v.Label = fmt.Sprintf("%s (%d/%d khoá)", u.Provider, v.ActiveMembers, v.MemberCount)
			}
			v.Cooling = extraprov.UnitCooling(u, r.DisabledMembers, func(cid string) (bool, int64) {
				return s.cooling(cid, now)
			})
		} else if busy, until := s.cooling(v.CredentialID, now); busy {
			v.Cooling = until
		}
		out.Targets = append(out.Targets, v)
	}

	marks, err := extraprov.ListMarks(s.DB, extraprov.KindEmbed)
	if err != nil {
		return out, err
	}
	out.Marks = marks

	providers, err := s.Providers()
	if err != nil {
		return out, err
	}
	out.Providers = providers
	out.Sources = providers

	if b, errB := extraprov.BuildBorrowable(s.DB, host, "", extraprov.KindEmbed); errB == nil {
		out.Borrowable = b
		out.UnsupportedOAuth = b.UnsupportedOAuth
	}
	return out, nil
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
		var id, lbl string
		if rows.Scan(&id, &lbl) == nil && lbl != "" {
			out[id] = lbl
		}
	}
	return out
}

func (s *Service) protocolViews() (map[[2]string][]ProtocolView, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT p.unit_id, p.model, p.protocol, p.state, p.http_status, p.detail, p.dims, t.dialect
		  FROM extra_protocols p
		  JOIN extra_targets t ON t.kind = p.kind AND t.unit_id = p.unit_id AND t.model = p.model
		 WHERE p.kind = ?`, extraprov.KindEmbed)
	if err != nil {
		return nil, fmt.Errorf("đọc giao thức của model embedding: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[[2]string][]ProtocolView{}
	dialects := map[[2]string]string{}
	for rows.Next() {
		var k [2]string
		var v ProtocolView
		var dialect string
		if err := rows.Scan(&k[0], &k[1], &v.Protocol, &v.State, &v.HTTPStatus, &v.Detail, &v.Dims, &dialect); err != nil {
			return nil, err
		}
		out[k] = append(out[k], v)
		dialects[k] = dialect
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for k, list := range out {
		order := protocolsOf(dialects[k])
		slices.SortFunc(list, func(a, b ProtocolView) int {
			return slices.Index(order, a.Protocol) - slices.Index(order, b.Protocol)
		})
	}
	return out, nil
}

func kindOf(id string) string {
	if i := strings.LastIndexByte(id, ':'); i > 0 {
		return id[:i]
	}
	return ""
}

// SetEnabled bật hoặc tắt cả cụm/đơn vị HOẶC từng khoá lẻ thành viên (5B).
func (s *Service) SetEnabled(credentialID, model string, on bool) error {
	units, _, _ := s.scanUnits()
	err := extraprov.SetEnabled(s.DB, extraprov.KindEmbed, units, credentialID, model, on)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("không có model %s trên credential %s", model, credentialID)
	}
	return err
}

// SetMemberEnabled bật hoặc tắt đúng một khoá, xem extraprov.SetMemberEnabled.
func (s *Service) SetMemberEnabled(credentialID, model string, on bool) error {
	units, _, _ := s.scanUnits()
	err := extraprov.SetMemberEnabled(s.DB, extraprov.KindEmbed, units, credentialID, model, on)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("không có khoá %s cho model %s", credentialID, model)
	}
	return err
}

func (s *Service) Mark(model string, on bool) error {
	return extraprov.SetMark(s.DB, extraprov.KindEmbed, model, on)
}

func (s *Service) Reprobe(credentialID, model string) error {
	targetID := strings.TrimSpace(credentialID)
	units, _, _ := s.scanUnits()
	var unitMembers []string
	if targetID != "" {
		for _, u := range units {
			if u.UnitID == targetID || u.ContainsMember(targetID) {
				targetID = u.UnitID
				for _, m := range u.Members {
					unitMembers = append(unitMembers, m.ID)
				}
				break
			}
		}
	}
	var n int64
	if targetID == "" {
		res, err := s.DB.SQL().Exec(`
			UPDATE extra_targets SET state = ?, state_at = 0
			 WHERE kind = ? AND model = ? AND dialect <> ''`, StatePending, extraprov.KindEmbed, model)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
	} else {
		res, err := s.DB.SQL().Exec(`
			UPDATE extra_targets SET state = ?, state_at = 0
			 WHERE kind = ? AND unit_id = ? AND model = ? AND dialect <> ''`, StatePending, extraprov.KindEmbed, targetID, model)
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
	}
	if n == 0 {
		return fmt.Errorf("không có model %s để gọi thử", model)
	}
	if targetID != "" {
		s.wake(targetID, unitMembers)
	}
	return nil
}

// wake cho một đơn vị và các khoá của nó thôi nghỉ.
func (s *Service) wake(unitID string, members []string) {
	s.misses.Forget(unitID)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cool, unitID)
	for _, id := range members {
		delete(s.cool, id)
	}
}
