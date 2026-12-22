package rerank

import (
	"errors"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

type target struct {
	CredentialID string
	Model        string
	Upstream     string
	Provider     string
	Dialect      string
	DetectedBy   string
}

type KindCount struct {
	Kind        string `json:"kind"`
	Credentials int    `json:"credentials"`
	Disabled    int    `json:"disabled"`
	Models      int    `json:"models"`
	Rerank      int    `json:"rerank"`
}

type ScanReport struct {
	At      int64       `json:"at"`
	Path    string      `json:"path"`
	Targets int         `json:"targets"`
	Kinds   []KindCount `json:"kinds"`
	Error   string      `json:"error,omitempty"`
}

func (s *Service) Scan() (ScanReport, error) {
	report := ScanReport{At: store.Now(), Path: s.configPath()}
	// Đọc chặt, xem HostCache.Serving.
	host, err := s.credentials()
	if errors.Is(err, errNoConfig) {
		err = nil
	}
	var units []extraprov.ScanUnit
	if err == nil {
		units, err = s.unitsFrom(host)
	}
	if err != nil {
		report.Error = err.Error()
		s.setLast(report)
		return report, err
	}
	marksList, err := extraprov.ListMarks(s.DB, extraprov.KindRerank)
	if err != nil {
		report.Error = err.Error()
		s.setLast(report)
		return report, err
	}
	marks := make(map[string]bool, len(marksList))
	for _, m := range marksList {
		marks[m] = true
	}

	kinds := map[string]*KindCount{}
	ensureKind := func(kind string) *KindCount {
		k := kinds[kind]
		if k == nil {
			k = &KindCount{Kind: kind}
			kinds[kind] = k
		}
		return k
	}
	for _, c := range host.Credentials {
		if c.Disabled {
			k := ensureKind(c.Kind)
			k.Credentials++
			k.Disabled++
		}
	}

	unitsByID := make(map[string]extraprov.ScanUnit, len(units))
	var desired []extraprov.DesiredTarget
	for _, u := range units {
		unitsByID[u.UnitID] = u
		k := ensureKind(u.Kind)
		nCreds := len(u.Members)
		if nCreds == 0 {
			nCreds = 1
		}
		k.Credentials += nCreds
		for _, m := range u.Models {
			exposed := m.Exposed()
			upstream := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			if upstream == "" {
				upstream = exposed
			}
			if exposed == "" || catalog.Excluded(u.Excluded, m) {
				continue
			}
			k.Models++
			why := DetectedByOwn
			if !u.IsOwn {
				why = s.detect(upstream, exposed, marks)
			}
			if why == "" {
				continue
			}
			k.Rerank++
			desired = append(desired, extraprov.DesiredTarget{
				UnitID: u.UnitID, Model: exposed, Upstream: upstream,
				Provider: u.Provider, Dialect: u.Dialect, DetectedBy: why,
			})
		}
	}
	for _, k := range kinds {
		report.Kinds = append(report.Kinds, *k)
	}
	sort.Slice(report.Kinds, func(i, j int) bool { return report.Kinds[i].Kind < report.Kinds[j].Kind })
	report.Targets = len(desired)

	if _, errWrite := extraprov.SyncTargets(s.DB, extraprov.KindRerank, desired, unitsByID, report.At); errWrite != nil {
		report.Error = errWrite.Error()
		s.setLast(report)
		return report, errWrite
	}
	s.setLast(report)
	return report, nil
}

func (s *Service) detect(upstream, exposed string, marks map[string]bool) string {
	for _, name := range []string{upstream, exposed} {
		if ok, why := pricing.IsRerank(s.DB, name); ok {
			return why
		}
	}
	if marks[pricing.Canonical(exposed)] || marks[pricing.Canonical(upstream)] {
		return DetectedByOperator
	}
	return ""
}

func (s *Service) setLast(r ScanReport) {
	s.mu.Lock()
	s.last = r
	s.mu.Unlock()
}
