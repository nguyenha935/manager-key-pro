package rerank

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const OwnProvider = "mkp-rerank"

var ErrInvalid = extraprov.ErrInvalid

type Provider = extraprov.Source
type ProviderInput = extraprov.SourceInput

// BorrowableKey giữ khuôn JSON cũ borrowable_keys cho giao diện hiện tại.
type BorrowableKey struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	BaseURL  string `json:"base_url"`
	KeyLast4 string `json:"key_last4"`
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func (s *Service) SaveProvider(in ProviderInput) (Provider, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		return Provider{}, invalid("tên gọi phải có, tối đa 60 ký tự")
	}
	in.Dialect = strings.ToLower(strings.TrimSpace(in.Dialect))
	if in.Dialect == "" {
		in.Dialect = DialectOpenAI
	}
	clean, errM := extraprov.ValidateModels(in.Models, false)
	if errM != nil {
		return Provider{}, errM
	}
	if len(clean) == 0 {
		return Provider{}, invalid("cần khai ít nhất một model rerank")
	}
	in.Models = clean

	// Tương thích ngược kiểm tra KeyFrom tồn tại khi người dùng gửi key_from đơn kiểu cũ.
	if kf := strings.TrimSpace(in.KeyFrom); kf != "" && len(in.BorrowRefs) == 0 {
		if strings.HasPrefix(kf, "mkp-") {
			src, errGet := extraprov.GetSourceByID(s.DB, kf)
			if errGet != nil {
				return Provider{}, invalid("không thấy nguồn %s để mượn khoá", kf)
			}
			if !src.HasKey {
				return Provider{}, invalid("nguồn %s không có khoá để mượn", kf)
			}
		} else if host, errHost := s.credentials(); errHost == nil {
			found := false
			for _, c := range host.Credentials {
				if c.ID == kf {
					found = true
					break
				}
			}
			if !found {
				return Provider{}, invalid("config.yaml không có credential %s để mượn khoá", kf)
			}
		}
	}

	if in.APIKey != "" || len(in.Keys) > 0 {
		needEnc := in.APIKey != ""
		for _, k := range in.Keys {
			if strings.TrimSpace(k.APIKey) != "" {
				needEnc = true
				break
			}
		}
		if needEnc && len(s.Secret) != 32 {
			return Provider{}, fmt.Errorf("khoá mã hoá của plugin không dùng được, không lưu được khoá nhà cung cấp")
		}
	}

	host, _ := s.credentials()
	p, err := extraprov.SaveSource(s.DB, s.Secret, extraprov.KindRerank, in, extraprov.SaveOptions{
		Host:            &host,
		RequireBaseURL:  true,
		DefaultDialect:  DialectOpenAI,
		AllowedDialects: []string{DialectOpenAI, DialectCohere, DialectVoyage, DialectTEI, DialectCloudflare},
	})
	if errors.Is(err, store.ErrNotFound) {
		return Provider{}, invalid("không có nguồn %s", in.ID)
	}
	if err == nil {
		extraprov.EnrichSourceView(s.DB, s.Secret, host, s.accountLabels(), &p)
		s.wakeSource(p.ID)
	}
	return p, err
}

// wakeSource cho mọi khoá của nguồn vừa lưu thôi nghỉ, kể cả khoá mượn, cùng lý do
// với đường embeddings.
func (s *Service) wakeSource(id string) {
	units, _, _ := s.scanUnits()
	for _, u := range units {
		if u.UnitID == id {
			s.wake(id, u.MemberIDs())
		}
	}
}

func (s *Service) DeleteProvider(id string) error {
	err := extraprov.DeleteSource(s.DB, extraprov.KindRerank, id)
	if errors.Is(err, store.ErrNotFound) {
		return invalid("không có nguồn %s", id)
	}
	return err
}

func (s *Service) Providers() ([]Provider, error) {
	srcs, err := extraprov.ListSources(s.DB, extraprov.KindRerank)
	if err != nil {
		return nil, err
	}
	host, _ := s.credentials()
	labels := s.accountLabels()
	for i := range srcs {
		extraprov.EnrichSourceView(s.DB, s.Secret, host, labels, &srcs[i])
	}
	return srcs, nil
}

// BorrowableKeys giữ nguyên định dạng cũ cho UI hiện tại, đọc từ extra_sources/extra_source_keys.
func (s *Service) BorrowableKeys() []BorrowableKey {
	var out []BorrowableKey
	if rows, err := s.DB.SQL().Query(`
		SELECT s.id, s.name, s.base_url, COALESCE(MIN(k.key_last4), '')
		  FROM extra_sources s
		  JOIN extra_source_keys k ON k.source_id = s.id
		 WHERE s.kind = 'embed' AND s.disabled = 0 AND k.disabled = 0
		 GROUP BY s.id, s.name, s.base_url
		 ORDER BY s.name, s.id`); err == nil {
		for rows.Next() {
			var id, name, base, last4 string
			if rows.Scan(&id, &name, &base, &last4) == nil {
				lbl := name
				if last4 != "" {
					lbl += " …" + last4
				}
				out = append(out, BorrowableKey{ID: id, Label: lbl, Kind: "mkp-embed", BaseURL: base, KeyLast4: last4})
			}
		}
		_ = rows.Close()
	}
	if host, err := s.credentials(); err == nil {
		labels := s.accountLabels()
		for _, c := range host.Credentials {
			if c.Disabled || strings.TrimSpace(c.APIKey) == "" {
				continue
			}
			lbl := labels[c.ID]
			if lbl == "" {
				lbl = cpaLabel(c)
			}
			out = append(out, BorrowableKey{
				ID: c.ID, Label: lbl, Kind: c.Kind, BaseURL: c.BaseURL, KeyLast4: crypto.Last4(c.APIKey),
			})
		}
	}
	return out
}

func (s *Service) OwnServes(model string) bool {
	name := strings.TrimSpace(model)
	if name == "" || s == nil || s.DB == nil {
		return false
	}
	units, host, err := s.scanUnits()
	if err != nil {
		return false
	}
	targets, errT := extraprov.ListTargets(s.DB, extraprov.KindRerank)
	if errT != nil {
		return false
	}
	byKey := map[[2]string]extraprov.TargetRow{}
	for _, tr := range targets {
		if strings.HasPrefix(tr.UnitID, "mkp-rerank:") {
			byKey[[2]string{tr.UnitID, strings.ToLower(tr.Model)}] = tr
		}
	}
	for _, u := range units {
		if !u.IsOwn {
			continue
		}
		for _, m := range u.Models {
			if catalog.Excluded(u.Excluded, m) {
				continue
			}
			exposed := m.Exposed()
			if !extraprov.MatchModel(u.Prefix, host.ForceModelPrefix, exposed, name) {
				continue
			}
			if tr, ok := byKey[[2]string{u.UnitID, strings.ToLower(exposed)}]; ok {
				if tr.Enabled && (tr.State == StateOK || tr.State == StatePending) && len(extraprov.ActiveMembers(u, tr.DisabledMembers)) > 0 {
					return true
				}
				continue
			}
			if len(u.Members) > 0 {
				return true
			}
		}
	}
	return false
}

func (s *Service) Serves(model string) (bool, bool) {
	name := strings.TrimSpace(model)
	if name == "" || s == nil || s.DB == nil {
		return true, false
	}
	units, host, err := s.scanUnits()
	if err != nil {
		return true, false
	}
	byID := make(map[string]extraprov.ScanUnit, len(units))
	for _, u := range units {
		byID[u.UnitID] = u
	}
	rows, errT := extraprov.ListTargets(s.DB, extraprov.KindRerank)
	if errT != nil {
		return true, false
	}
	inTargets := map[[2]string]bool{}
	seenAny := 0
	for _, tr := range rows {
		if tr.Dialect == "" {
			continue
		}
		inTargets[[2]string{tr.UnitID, strings.ToLower(tr.Model)}] = true
		u, ok := byID[tr.UnitID]
		if !ok {
			continue
		}
		seenAny++
		if !tr.Enabled || tr.OnlySwitch(u) || (tr.State != StateOK && tr.State != StatePending) {
			continue
		}
		if len(extraprov.ActiveMembers(u, tr.DisabledMembers)) == 0 {
			continue
		}
		if extraprov.MatchModel(u.Prefix, host.ForceModelPrefix, tr.Model, name) {
			return true, true
		}
	}
	for _, u := range units {
		if !u.IsOwn || len(u.Members) == 0 {
			continue
		}
		for _, m := range u.Models {
			if catalog.Excluded(u.Excluded, m) {
				continue
			}
			exposed := m.Exposed()
			if !extraprov.MatchModel(u.Prefix, host.ForceModelPrefix, exposed, name) {
				continue
			}
			if !inTargets[[2]string{u.UnitID, strings.ToLower(exposed)}] {
				return true, true
			}
		}
	}
	if seenAny == 0 && len(inTargets) == 0 {
		srcs, _ := extraprov.ListSources(s.DB, extraprov.KindRerank)
		if len(srcs) == 0 {
			return true, false
		}
	}
	return false, true
}

func cpaLabel(c catalog.ConfigCredential) string {
	name := strings.TrimSpace(c.Provider)
	if name == "" {
		name = c.ID
	}
	if l4 := crypto.Last4(c.APIKey); l4 != "" {
		return name + " …" + l4
	}
	return name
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
