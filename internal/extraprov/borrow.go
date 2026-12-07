package extraprov

import (
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const oauthUnsupportedReason = "Tài khoản OAuth chưa hỗ trợ mượn khoá trực tiếp do CPA host.auth.get chưa tự làm mới access_token."

// BuildBorrowable dựng danh sách khoá API key có thể mượn (từ config.yaml CPA
// và từ các nguồn riêng MKP có khoá riêng đang bật), đồng thời đọc thống kê
// chỉ-đọc các tài khoản OAuth đang hoạt động nhưng chưa hỗ trợ mượn (Điểm 2).
//
// kind khác rỗng thì nhóm khoá BIẾT CHẮC không phục vụ loại API ấy (khoá ở
// địa chỉ chính chủ của một nhà không có loại API đó) mang lý do Unsupported và
// xếp cuối; khoá chưa biết dùng được như thường.
// Mỗi khoá mang địa chỉ thật nó sẽ được gọi (kể cả mặc định của CPA khi khối
// để trống base-url) và hồ sơ của nó.
func BuildBorrowable(db *store.DB, host catalog.HostCredentials, excludeSourceID, kind string) (BorrowableOptions, error) {
	out := BorrowableOptions{
		Providers:        []BorrowableProvider{},
		UnsupportedOAuth: []UnsupportedOAuthGroup{},
		Profiles:         ProfilesShown(),
	}
	provMap := map[string]*BorrowableProvider{}
	var order []string
	ensure := func(prov, label, source string, ep Endpoint) *BorrowableProvider {
		if p, ok := provMap[prov]; ok {
			if p.BaseURL != ep.BaseURL {
				p.BaseURL = ""
			}
			return p
		}
		p := &BorrowableProvider{
			Provider:     prov,
			Label:        label,
			Source:       source,
			BaseURL:      ep.BaseURL,
			Profile:      ep.Profile.ID,
			ProfileLabel: ep.Profile.Label,
			Dialect:      ep.Dialect(kind),
			Unsupported:  ep.UnsupportedReason(kind),
			Credentials:  []BorrowableCredential{},
		}
		provMap[prov] = p
		order = append(order, prov)
		return p
	}

	for _, c := range host.Credentials {
		if c.Disabled || strings.TrimSpace(c.APIKey) == "" {
			continue
		}
		ep := CredentialEndpoint(c).ForKind(kind)
		p := ensure(c.Provider, c.Provider, "cpa", ep)
		p.Credentials = append(p.Credentials, BorrowableCredential{
			Ref:          c.Provider + ":" + c.ID,
			CredentialID: c.ID,
			Provider:     c.Provider,
			Label:        MaskKey(c.APIKey),
			BaseURL:      ep.BaseURL,
			BaseDefault:  strings.TrimSpace(c.BaseURL) == "" && ep.BaseURL != "",
			Source:       "cpa",
		})
		p.Count = len(p.Credentials)
	}

	if db != nil {
		rows, err := db.SQL().Query(`
			SELECT s.id, s.kind, s.provider, s.name, s.dialect, s.base_url,
			       k.id, k.label, k.key_last4, COALESCE(b.base_url, '')
			  FROM extra_sources s
			  JOIN extra_source_keys k ON k.source_id = s.id
			  LEFT JOIN extra_source_key_bases b ON b.key_id = k.id
			 WHERE s.disabled = 0 AND k.disabled = 0
			 ORDER BY s.kind, s.name, k.seq, k.id`)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var srcID, srcKind, prov, name, dialect, baseURL, kid, klbl, last4, keyBase string
			if err := rows.Scan(&srcID, &srcKind, &prov, &name, &dialect, &baseURL, &kid, &klbl, &last4, &keyBase); err != nil {
				_ = rows.Close()
				return out, err
			}
			if excludeSourceID != "" && srcID == excludeSourceID {
				continue
			}
			// Mỗi khoá hiện địa chỉ nó thật sự gọi: khoá có địa chỉ riêng (Account ID
			// của từng token Cloudflare) thì địa chỉ ấy.
			ep := MemberEndpoint(Source{Kind: srcKind, Dialect: dialect, BaseURL: baseURL},
				ResolvedMember{BaseURL: keyBase}).ForKind(kind)
			p := ensure(prov, name+" (mkp-"+srcKind+")", "mkp", ep)
			lbl := klbl
			if lbl == "" {
				lbl = name
				if last4 != "" {
					lbl += " …" + last4
				}
			}
			p.Credentials = append(p.Credentials, BorrowableCredential{
				Ref:          prov + ":" + kid,
				CredentialID: kid,
				Provider:     prov,
				Label:        lbl,
				BaseURL:      ep.BaseURL,
				BaseDefault:  strings.TrimSpace(baseURL) == "" && ep.BaseURL != "",
				Source:       "mkp",
			})
			p.Count = len(p.Credentials)
		}
		_ = rows.Close()

		oRows, errO := db.SQL().Query(`
			SELECT provider, COUNT(*)
			  FROM upstream_accounts
			 WHERE kind = 'oauth' AND status = 'active' AND disabled = 0
			   AND id NOT LIKE '.%' AND lower(provider) <> 'unknown'
			 GROUP BY provider
			 ORDER BY provider`)
		if errO != nil {
			return out, errO
		}
		for oRows.Next() {
			var prov string
			var cnt int
			if oRows.Scan(&prov, &cnt) == nil && cnt > 0 {
				out.UnsupportedOAuth = append(out.UnsupportedOAuth, UnsupportedOAuthGroup{
					Provider: prov,
					Count:    cnt,
					Reason:   oauthUnsupportedReason,
				})
			}
		}
		_ = oRows.Close()
	}

	// Nhóm dùng được đứng trước, nhóm không dùng được xếp cuối; trong mỗi phần
	// theo tên.
	sort.SliceStable(order, func(i, j int) bool {
		ui, uj := provMap[order[i]].Unsupported != "", provMap[order[j]].Unsupported != ""
		if ui != uj {
			return !ui
		}
		return order[i] < order[j]
	})
	for _, prov := range order {
		out.Providers = append(out.Providers, *provMap[prov])
	}
	return out, nil
}
