package live

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

var ErrInvalid = extraprov.ErrInvalid

type Provider = extraprov.Source
type ProviderInput = extraprov.SourceInput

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
		in.Dialect = DialectGemini
	}
	if in.Dialect != DialectGemini {
		return Provider{}, invalid("Gemini Live chỉ hỗ trợ giao thức %q", DialectGemini)
	}
	clean, errM := extraprov.ValidateModels(in.Models, true)
	if errM != nil {
		return Provider{}, errM
	}
	if len(clean) == 0 {
		return Provider{}, invalid("cần ít nhất một model Live")
	}
	in.Models = clean

	if in.APIKey != "" || len(in.Keys) > 0 {
		needEnc := strings.TrimSpace(in.APIKey) != ""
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

	host, _ := s.hostCredentials()
	p, err := extraprov.SaveSource(s.DB, s.Secret, extraprov.KindLive, in, extraprov.SaveOptions{
		Host:            &host,
		DefaultBaseURL:  defaultBase,
		DefaultDialect:  DialectGemini,
		AllowedDialects: []string{DialectGemini},
	})
	if errors.Is(err, store.ErrNotFound) {
		return Provider{}, invalid("không có nguồn %s", in.ID)
	}
	if err == nil {
		labels, _ := s.labels()
		extraprov.EnrichSourceView(s.DB, s.Secret, host, labels, &p)
		s.wakeSource(p.ID)
	}
	return p, err
}

// wakeSource cho mọi khoá của nguồn vừa lưu thôi nghỉ, kể cả khoá mượn, cùng lý do
// với đường embeddings.
func (s *Service) wakeSource(id string) {
	units, _, _ := s.scanUnits()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range units {
		if u.UnitID == id {
			for _, m := range u.MemberIDs() {
				delete(s.cool, m)
			}
		}
	}
}

func (s *Service) DeleteProvider(id string) error {
	err := extraprov.DeleteSource(s.DB, extraprov.KindLive, id)
	if errors.Is(err, store.ErrNotFound) {
		return invalid("không có nguồn %s", id)
	}
	return err
}

func (s *Service) Providers() ([]Provider, error) {
	if s == nil || s.DB == nil {
		return []Provider{}, nil
	}
	srcs, err := extraprov.ListSources(s.DB, extraprov.KindLive)
	if err != nil {
		return nil, err
	}
	host, _ := s.hostCredentials()
	labels, _ := s.labels()
	for i := range srcs {
		extraprov.EnrichSourceView(s.DB, s.Secret, host, labels, &srcs[i])
	}
	return srcs, nil
}

// OwnServes kiểm nguồn riêng mkp-live đang bật có phục vụ model này không.
func (s *Service) OwnServes(model string) bool {
	name := strings.TrimSpace(model)
	if name == "" || s == nil || s.DB == nil {
		return false
	}
	units, host, err := s.scanUnits()
	if err != nil {
		return false
	}
	tmap := s.targetMap()
	for _, u := range units {
		if !u.IsOwn || len(u.Members) == 0 {
			continue
		}
		_, _, base, ok := matchModelWithForce(u.Prefix, host.ForceModelPrefix, u.Excluded, u.Models, name)
		if !ok {
			continue
		}
		if tr, exists := tmap[[2]string{u.UnitID, strings.ToLower(base)}]; exists {
			if tr.Enabled && len(extraprov.ActiveMembers(u, tr.DisabledMembers)) > 0 {
				return true
			}
			continue
		}
		return true
	}
	return false
}
