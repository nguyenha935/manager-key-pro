package extraprov

import (
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// OwnCandidate là một khoá thành viên đang hoạt động của nguồn riêng MKP,
// giải từ metadata mà KHÔNG giải mã ciphertext AES-256-GCM.
type OwnCandidate struct {
	ID       string
	Provider string
	// switchID là ResolvedMember.SwitchID của khoá này.
	switchID string
}

// ServedOwnModel là một tên model công khai mà ít nhất một nguồn riêng MKP
// đang bật khai báo phục vụ, kèm hợp các ứng viên thành viên đang sống.
type ServedOwnModel struct {
	Model      string
	OwnedBy    string
	SeenAt     int64
	Candidates []OwnCandidate
}

// SourceOwnedBy suy tên nhà cung cấp gọn sạch cho trường "owned_by" công khai
// trên /v1/models (không bao giờ lộ mã nội bộ mkp-<kind>-<hex>).
func SourceOwnedBy(src Source, ep Endpoint) string {
	profileSlug := func(p Profile) string {
		switch p.ID {
		case "", ProfileCompat:
			return ""
		case ProfileGemini:
			return "google"
		default:
			return p.ID
		}
	}

	// Thử nhận diện hồ sơ chính chủ trên địa chỉ nguồn (kể cả khuôn chứa
	// {account_id} của Cloudflare), địa chỉ hiệu lực, hồ sơ endpoint và địa chỉ
	// từng khoá riêng đang bật.
	if p, ok := ProfileForBase(src.BaseURL); ok {
		if slug := profileSlug(p); slug != "" {
			return slug
		}
	}
	if p, ok := ProfileForBase(ep.BaseURL); ok {
		if slug := profileSlug(p); slug != "" {
			return slug
		}
	}
	if slug := profileSlug(ep.Profile); slug != "" {
		return slug
	}
	for _, kv := range src.Keys {
		if kv.Disabled || strings.TrimSpace(kv.BaseURL) == "" {
			continue
		}
		if p, ok := ProfileForBase(kv.BaseURL); ok {
			if slug := profileSlug(p); slug != "" {
				return slug
			}
		}
	}
	if src.Dialect == "gemini" || src.Kind == KindLive {
		return "google"
	}

	// Rơi vào openai-compatible hoặc địa chỉ tuỳ chỉnh: trích nhãn tên miền gọn.
	for _, raw := range []string{src.BaseURL, ep.BaseURL} {
		if slug := hostLabel(raw); slug != "" {
			return slug
		}
	}
	for _, kv := range src.Keys {
		if kv.Disabled {
			continue
		}
		if slug := hostLabel(kv.BaseURL); slug != "" {
			return slug
		}
	}

	if slug := slugifyName(src.Name); slug != "" {
		return slug
	}
	return "mkp"
}

var hostNoisePrefix = map[string]bool{
	"api":       true,
	"www":       true,
	"inference": true,
	"gateway":   true,
	"models":    true,
}

var secondLevelTLD = map[string]bool{
	"co": true, "com": true, "net": true, "org": true, "gov": true, "edu": true, "ac": true,
}

func hostLabel(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u.Hostname()), "."))
	if h == "" || h == "localhost" || net.ParseIP(h) != nil {
		return ""
	}
	parts := strings.Split(h, ".")
	for len(parts) > 2 && hostNoisePrefix[parts[0]] {
		parts = parts[1:]
	}
	var pick string
	switch {
	case len(parts) >= 3 && len(parts[len(parts)-1]) == 2 && secondLevelTLD[parts[len(parts)-2]]:
		pick = parts[len(parts)-3]
	case len(parts) >= 2:
		pick = parts[len(parts)-2]
	default:
		pick = parts[0]
	}
	return slugifyName(pick)
}

func slugifyName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	lastDash := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// resolveSourceMeta giải tập ứng viên thành viên đang sống và endpoint hiệu lực
// cho một nguồn riêng từ metadata (0 lần giải mã AES-GCM), giữ đúng 1:1 luật
// sinh ID thành viên của ResolveSourceMembers.
func resolveSourceMeta(src Source, allByID map[string]Source, host catalog.HostCredentials) ([]OwnCandidate, Endpoint) {
	ownActive := make([]KeyView, 0, len(src.Keys))
	for _, kv := range src.Keys {
		if !kv.Disabled {
			ownActive = append(ownActive, kv)
		}
	}

	type borrowedMeta struct {
		origID string
		ep     Endpoint
	}
	var borrowedList []borrowedMeta
	seenBorrow := map[string]bool{}
	addBorrow := func(origID string, ep Endpoint) {
		if origID == "" || seenBorrow[origID] {
			return
		}
		seenBorrow[origID] = true
		borrowedList = append(borrowedList, borrowedMeta{origID: origID, ep: ep})
	}

	visited := map[string]bool{src.ID: true}
	addTargetKeys := func(target Source, credFilter string) {
		if target.Disabled {
			return
		}
		for _, kv := range target.Keys {
			if kv.Disabled {
				continue
			}
			if credFilter != "" && !strings.EqualFold(kv.ID, credFilter) {
				continue
			}
			addBorrow(kv.ID, MemberEndpoint(target, ResolvedMember{BaseURL: kv.BaseURL}))
		}
	}

	for _, ref := range src.BorrowRefs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if _, targetSrcID, ok := plans.OwnProviderSourceID(ref); ok {
			if visited[targetSrcID] {
				continue
			}
			if target, ok := allByID[targetSrcID]; ok {
				addTargetKeys(target, "")
			}
			continue
		}
		prov, credID := plans.SplitRef(ref)
		if _, targetSrcID, ok := plans.OwnProviderSourceID(prov); ok {
			if visited[targetSrcID] {
				continue
			}
			if target, ok := allByID[targetSrcID]; ok {
				addTargetKeys(target, credID)
			}
			continue
		}
		if strings.HasPrefix(ref, "mkp-") {
			if visited[ref] {
				continue
			}
			if target, ok := allByID[ref]; ok {
				addTargetKeys(target, "")
			}
			continue
		}
		for _, c := range host.Credentials {
			if c.Disabled || strings.TrimSpace(c.APIKey) == "" {
				continue
			}
			matched := false
			if credID == "" {
				matched = strings.EqualFold(c.Provider, prov) || strings.EqualFold(c.ID, ref)
			} else {
				matched = (strings.EqualFold(c.Provider, prov) && strings.EqualFold(c.ID, credID)) || strings.EqualFold(c.ID, ref)
			}
			if matched {
				addBorrow(c.ID, CredentialEndpoint(c))
			}
		}
	}

	ep := SourceEndpoint(src)
	if strings.TrimSpace(src.BaseURL) == "" && len(borrowedList) > 0 {
		ep = borrowedList[0].ep.ForKind(src.Kind)
	}

	total := len(ownActive) + len(borrowedList)
	if total == 0 {
		if len(src.BorrowRefs) > 0 || len(src.Keys) > 0 {
			return nil, ep
		}
		// Nguồn nội bộ không khoá và không borrow_refs (Ollama/TEI nội bộ).
		return []OwnCandidate{{ID: src.ID, Provider: src.Provider, switchID: src.ID}}, ep
	}

	out := make([]OwnCandidate, 0, total)
	for _, kv := range ownActive {
		out = append(out, OwnCandidate{ID: kv.ID, Provider: src.Provider, switchID: kv.ID})
	}
	for _, b := range borrowedList {
		mid, switchID := src.ID, VirtualBorrowID(src.ID, b.origID)
		if len(ownActive) > 0 || len(borrowedList) > 1 {
			mid = switchID
		}
		out = append(out, OwnCandidate{ID: mid, Provider: src.Provider, switchID: switchID})
	}
	return out, ep
}

func filterDisabledCandidates(cands []OwnCandidate, disabledMembers []string) []OwnCandidate {
	if len(cands) == 0 || len(disabledMembers) == 0 {
		return cands
	}
	blocked := make(map[string]bool, len(disabledMembers))
	for _, id := range disabledMembers {
		blocked[id] = true
	}
	out := make([]OwnCandidate, 0, len(cands))
	for _, c := range cands {
		if !blocked[c.switchID] {
			out = append(out, c)
		}
	}
	return out
}

// ListServedOwnModels trả danh sách model công khai của mọi nguồn riêng MKP
// đang bật (cả bốn đường), hợp ứng viên thành viên đang sống và áp đúng luật
// excluded, disabled_members, prefix + host.ForceModelPrefix mà không giải mã
// ciphertext khoá.
func ListServedOwnModels(db *store.DB, host catalog.HostCredentials) ([]ServedOwnModel, error) {
	if db == nil {
		return nil, nil
	}

	// 1. Đọc toàn bộ extra_sources (kể cả nguồn đã tắt vào map allByID để tra
	// khoá mượn chéo biết ngay nguồn cho mượn có đang tắt không).
	rows, err := db.SQL().Query(`SELECT ` + sourceSelectCols + `
		FROM extra_sources
		ORDER BY priority DESC, created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("đọc extra_sources: %w", err)
	}
	var allSrcs []Source
	for rows.Next() {
		s, errScan := scanSourceRow(rows)
		if errScan != nil {
			_ = rows.Close()
			return nil, errScan
		}
		allSrcs = append(allSrcs, s)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return nil, errRows
	}
	_ = rows.Close()
	if len(allSrcs) == 0 {
		return nil, nil
	}

	// 2. Gắn metadata khoá riêng (không đọc cột key_cipher/key_nonce).
	if err := attachSourceKeys(db, allSrcs); err != nil {
		return nil, err
	}

	allByID := make(map[string]Source, len(allSrcs))
	for _, s := range allSrcs {
		allByID[s.ID] = s
	}

	// 3. Đọc mọi hàng extra_targets của nguồn riêng (mkp-*).
	tRows, err := db.SQL().Query(`
		SELECT kind, unit_id, model, COALESCE(upstream, ''), state, enabled, COALESCE(disabled_members, '[]'), seen_at
		  FROM extra_targets
		 WHERE unit_id LIKE 'mkp-%'
		 ORDER BY model ASC, unit_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("đọc extra_targets nguồn riêng: %w", err)
	}
	type miniTarget struct {
		kind            string
		unitID          string
		model           string
		upstream        string
		state           string
		enabled         bool
		disabledMembers []string
		seenAt          int64
	}
	targetsByUnit := map[[2]string][]miniTarget{}
	for tRows.Next() {
		var t miniTarget
		var en int
		var rawDis string
		if err := tRows.Scan(&t.kind, &t.unitID, &t.model, &t.upstream, &t.state, &en, &rawDis, &t.seenAt); err != nil {
			_ = tRows.Close()
			return nil, err
		}
		t.enabled = en != 0
		t.disabledMembers = parseDisabledMembers(rawDis)
		k := [2]string{t.kind, t.unitID}
		targetsByUnit[k] = append(targetsByUnit[k], t)
	}
	if errRows := tRows.Err(); errRows != nil {
		_ = tRows.Close()
		return nil, errRows
	}
	_ = tRows.Close()

	// 4. Hợp nhất theo tên model không phân biệt hoa thường.
	type acc struct {
		item     ServedOwnModel
		seenCand map[[2]string]bool
	}
	byLower := map[string]*acc{}
	mergeModel := func(name, ownedBy string, seenAt int64, cands []OwnCandidate) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		k := strings.ToLower(name)
		a, ok := byLower[k]
		if !ok {
			a = &acc{
				item:     ServedOwnModel{Model: name, OwnedBy: ownedBy, SeenAt: seenAt},
				seenCand: map[[2]string]bool{},
			}
			byLower[k] = a
		} else {
			if a.item.OwnedBy == "" && ownedBy != "" {
				a.item.OwnedBy = ownedBy
			}
			if seenAt > a.item.SeenAt {
				a.item.SeenAt = seenAt
			}
		}
		for _, c := range cands {
			ck := [2]string{strings.ToLower(c.Provider), c.ID}
			if a.seenCand[ck] {
				continue
			}
			a.seenCand[ck] = true
			a.item.Candidates = append(a.item.Candidates, c)
		}
	}

	for _, src := range allSrcs {
		if src.Disabled {
			continue
		}
		cands, ep := resolveSourceMeta(src, allByID, host)
		ownedBy := SourceOwnedBy(src, ep)

		inTargets := map[string]bool{}
		for _, t := range targetsByUnit[[2]string{src.Kind, src.ID}] {
			exp := strings.TrimSpace(t.model)
			if exp == "" {
				continue
			}
			inTargets[strings.ToLower(exp)] = true
			if !t.enabled || (t.state != StateOK && t.state != StatePending) {
				continue
			}
			if catalog.Excluded(src.Excluded, catalog.ConfigModel{Name: t.upstream, Alias: exp}) {
				continue
			}
			active := filterDisabledCandidates(cands, t.disabledMembers)
			seenAt := t.seenAt
			if seenAt <= 0 {
				seenAt = src.UpdatedAt
			}
			for _, name := range ExposedNames(src.Prefix, host.ForceModelPrefix, exp) {
				if catalog.Excluded(src.Excluded, catalog.ConfigModel{Name: name}) {
					continue
				}
				mergeModel(name, ownedBy, seenAt, active)
			}
		}

		for _, m := range src.Models {
			exp := m.Exposed()
			if exp == "" || catalog.Excluded(src.Excluded, m) {
				continue
			}
			if src.Kind != KindSystemOne && inTargets[strings.ToLower(exp)] {
				continue
			}
			for _, name := range ExposedNames(src.Prefix, host.ForceModelPrefix, exp) {
				if catalog.Excluded(src.Excluded, catalog.ConfigModel{Name: name}) {
					continue
				}
				mergeModel(name, ownedBy, src.UpdatedAt, cands)
			}
		}
	}

	out := make([]ServedOwnModel, 0, len(byLower))
	for _, a := range byLower {
		out = append(out, a.item)
	}
	sort.Slice(out, func(i, j int) bool {
		li, lj := strings.ToLower(out[i].Model), strings.ToLower(out[j].Model)
		if li != lj {
			return li < lj
		}
		return out[i].Model < out[j].Model
	})
	return out, nil
}
