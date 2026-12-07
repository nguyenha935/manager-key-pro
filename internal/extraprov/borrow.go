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
func BuildBorrowable(db *store.DB, host catalog.HostCredentials, excludeSourceID string) (BorrowableOptions, error) {
	out := BorrowableOptions{
		Providers:        []BorrowableProvider{},
		UnsupportedOAuth: []UnsupportedOAuthGroup{},
	}
	provMap := map[string]*BorrowableProvider{}
	var order []string
	ensure := func(prov, label, source string) *BorrowableProvider {
		if p, ok := provMap[prov]; ok {
			return p
		}
		p := &BorrowableProvider{
			Provider:    prov,
			Label:       label,
			Source:      source,
			Credentials: []BorrowableCredential{},
		}
		provMap[prov] = p
		order = append(order, prov)
		return p
	}

	for _, c := range host.Credentials {
		if c.Disabled || strings.TrimSpace(c.APIKey) == "" {
			continue
		}
		p := ensure(c.Provider, c.Provider, "cpa")
		p.Credentials = append(p.Credentials, BorrowableCredential{
			Ref:          c.Provider + ":" + c.ID,
			CredentialID: c.ID,
			Provider:     c.Provider,
			Label:        MaskKey(c.APIKey),
			BaseURL:      strings.TrimRight(strings.TrimSpace(c.BaseURL), "/"),
			Source:       "cpa",
		})
		p.Count = len(p.Credentials)
	}

	if db != nil {
		rows, err := db.SQL().Query(`
			SELECT s.id, s.kind, s.provider, s.name, s.base_url,
			       k.id, k.label, k.key_last4
			  FROM extra_sources s
			  JOIN extra_source_keys k ON k.source_id = s.id
			 WHERE s.disabled = 0 AND k.disabled = 0
			 ORDER BY s.kind, s.name, k.seq, k.id`)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var srcID, kind, prov, name, baseURL, kid, klbl, last4 string
			if err := rows.Scan(&srcID, &kind, &prov, &name, &baseURL, &kid, &klbl, &last4); err != nil {
				_ = rows.Close()
				return out, err
			}
			if excludeSourceID != "" && srcID == excludeSourceID {
				continue
			}
			p := ensure(prov, name+" (mkp-"+kind+")", "mkp")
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
				BaseURL:      strings.TrimRight(strings.TrimSpace(baseURL), "/"),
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

	sort.Strings(order)
	for _, prov := range order {
		out.Providers = append(out.Providers, *provMap[prov])
	}
	return out, nil
}
