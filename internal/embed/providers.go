package embed

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// OwnProvider giữ hằng họ cũ cho các kiểm tra tương thích ngược.
const OwnProvider = "mkp-embed"

// ErrInvalid là lỗi do người nhập, không phải do hệ.
var ErrInvalid = extraprov.ErrInvalid

// Provider và ProviderInput trỏ thẳng sang cấu trúc thống nhất của extraprov.
type Provider = extraprov.Source
type ProviderInput = extraprov.SourceInput

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func validateProviderInput(in *ProviderInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		return invalid("tên gọi phải có, tối đa 60 ký tự")
	}
	in.Dialect = strings.ToLower(strings.TrimSpace(in.Dialect))
	if in.Dialect != DialectOpenAI && in.Dialect != DialectGemini {
		return invalid("giao thức phải là %q hoặc %q", DialectOpenAI, DialectGemini)
	}
	clean, err := extraprov.ValidateModels(in.Models, true)
	if err != nil {
		return err
	}
	if len(clean) == 0 {
		return invalid("cần ít nhất một model")
	}
	in.Models = clean
	return nil
}

func (s *Service) SaveProvider(in ProviderInput) (Provider, error) {
	if err := validateProviderInput(&in); err != nil {
		return Provider{}, err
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
	p, err := extraprov.SaveSource(s.DB, s.Secret, extraprov.KindEmbed, in, extraprov.SaveOptions{
		Host:            &host,
		RequireBaseURL:  in.Dialect == DialectOpenAI,
		AllowedDialects: []string{DialectOpenAI, DialectGemini},
	})
	if errors.Is(err, store.ErrNotFound) {
		return Provider{}, invalid("không có nguồn %s", in.ID)
	}
	if err == nil {
		extraprov.EnrichSourceView(s.DB, s.Secret, host, nil, &p)
		s.wakeSource(p.ID)
	}
	return p, err
}

// wakeSource cho mọi khoá của nguồn vừa lưu thôi nghỉ, kể cả khoá mượn: khoá hay địa
// chỉ vừa sửa mà vẫn nghỉ mười phút vì lỗi của khoá cũ thì lần lưu coi như không có
// tác dụng.
func (s *Service) wakeSource(id string) {
	units, _, _ := s.scanUnits()
	for _, u := range units {
		if u.UnitID == id {
			s.wake(id, u.MemberIDs())
		}
	}
}

func (s *Service) DeleteProvider(id string) error {
	err := extraprov.DeleteSource(s.DB, extraprov.KindEmbed, id)
	if errors.Is(err, store.ErrNotFound) {
		return invalid("không có nguồn %s", id)
	}
	return err
}

func (s *Service) Providers() ([]Provider, error) {
	srcs, err := extraprov.ListSources(s.DB, extraprov.KindEmbed)
	if err != nil {
		return nil, err
	}
	host, _ := s.credentials()
	for i := range srcs {
		extraprov.EnrichSourceView(s.DB, s.Secret, host, nil, &srcs[i])
	}
	return srcs, nil
}

// OwnServes kiểm nguồn riêng mkp-embed đang bật có phục vụ model này không.
func (s *Service) OwnServes(model string) bool {
	name := strings.TrimSpace(model)
	if name == "" || s == nil || s.DB == nil {
		return false
	}
	units, host, err := s.scanUnits()
	if err != nil {
		return false
	}
	targets, errT := extraprov.ListTargets(s.DB, extraprov.KindEmbed)
	if errT != nil {
		return false
	}
	byKey := map[[2]string]extraprov.TargetRow{}
	for _, tr := range targets {
		if strings.HasPrefix(tr.UnitID, "mkp-embed:") {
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

// Serves trả lời (cóPhụcVụ, cóBằngChứng) cho cổng nhận của đường /v1/embeddings.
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
	rows, errT := extraprov.ListTargets(s.DB, extraprov.KindEmbed)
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
		srcs, _ := extraprov.ListSources(s.DB, extraprov.KindEmbed)
		if len(srcs) == 0 {
			return true, false
		}
	}
	return false, true
}
