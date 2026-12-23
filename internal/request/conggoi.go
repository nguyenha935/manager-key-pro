package request

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Cổng của LỚP GÓI, chạy TRƯỚC phép giữ chỗ và trước lớp key.
//
// Luật người vận hành chốt: gói là lớp TRÊN của key, phải qua được gói mới xuống tới
// quyền của key. Key không mất gì — bộ máy quyền và chặn của nó giữ nguyên
// từng dòng; đây là một tầng mới nằm trên.
//
// VÀ NÓ CHỈ HẸP ĐƯỢC XUỐNG. Không nhánh nào ở đây mở thêm cho key một thứ mà
// tầng key đã chặn: phạm vi của gói đi vào vé, và cổng chọn credential CẮT tập
// ứng viên theo phạm vi ấy TRƯỚC khi bộ máy của tầng key chạy trong phần còn
// lại.
//
// Bốn phép hỏi cho mỗi nhóm gói, theo đúng thứ tự chuỗi:
//
//	gate model của gói  ·  rpm của gói  ·  credential gán cho gói + nguồn chạy được (xétNguồn)  ·  (hạn mức, do money xử)
//
// Không qua thì BỎ QUA nhóm đó và thử nhóm kế, hết nhóm mới từ chối — đúng
// hình dạng "key có nhiều gói thì thử tiếp gói tiếp theo hoặc từ chối".
type cổngGói struct {
	// choPhép chỉ chứa nhóm QUA ĐƯỢC. Nhóm không có trong map là nhóm bị chặn.
	choPhép map[string]bool
	// refs là phạm vi credential của từng nhóm. Rỗng nghĩa gói không ghim
	// credential nào, và đó là một lời khai chứ không phải chỗ bỏ trống: vé
	// phạm vi mang nó sang cổng chọn credential, nơi rỗng = không cắt gì.
	refs map[string][]string
	// rpm là số lượt mỗi phút của từng nhóm qua được (0 là không giới hạn), để
	// cổng nhận ghi một lượt cho ĐÚNG nhóm đã nhận lượt.
	rpm map[string]int
	// mã là lý do khi MỌI nhóm đều bị lớp gói chặn. Rỗng khi còn ít nhất một
	// nhóm qua được, vì lúc đó phép từ chối (nếu có) là của tầng tiền chứ
	// không của tầng gói.
	mã outcome.Code
}

func (c cổngGói) chặn(groupID string) bool {
	if c.choPhép == nil {
		return false
	}
	return !c.choPhép[groupID]
}

// dựngCổngGói đi hết chuỗi gói đủ điều kiện của một key.
//
// Lỗi đọc KHÔNG từ chối request: nó trả về một cổng mở (choPhép nil) để lớp
// tiền chạy đúng như trước. Chiều an toàn ở đây là chiều KHÔNG cắt, vì cắt sai
// là chặn một lượt khách đã trả tiền, còn không cắt chỉ là chưa thi hành một
// giới hạn mà đợt sau sẽ thi hành.
func dựngCổngGói(db *store.DB, keyID, requested, resolved string, at int64) cổngGói {
	out := cổngGói{choPhép: map[string]bool{}, refs: map[string][]string{}, rpm: map[string]int{}}
	nhóm, errChain := plans.EligibleChainFor(db, keyID, at, requested, resolved)
	if errChain != nil {
		logf("đọc chuỗi gói của key %s cho cổng gói: %v", keyID, errChain)
		return cổngGói{}
	}
	if len(nhóm) == 0 {
		return out
	}
	chạm, errCap := plans.CappedSources(db, at)
	if errCap != nil {
		logf("đọc trần trên nguồn cho cổng gói của key %s: %v", keyID, errCap)
	}
	nc := &nguồnCache{chạmTrần: chạm}
	var mãĐầu outcome.Code
	for _, g := range nhóm {
		mã, refs, err := xétMộtNhóm(db, g, requested, resolved, at, nc)
		if err != nil {
			logf("xét nhóm gói %s của key %s: %v", g.ID, keyID, err)
			return cổngGói{}
		}
		if mã != "" {
			if mãĐầu == "" {
				mãĐầu = mã
			}
			continue
		}
		out.choPhép[g.ID] = true
		out.refs[g.ID] = refs
		out.rpm[g.ID] = rpmCủaNhóm(g)
	}
	// Mã của tầng gói chỉ được nói ra khi KHÔNG nhóm nào qua được. Còn một
	// nhóm qua mà request vẫn bị từ chối thì lý do thật là hạn mức của nhóm ấy,
	// và nói "gói hết nguồn" lúc đó là chỉ sai chỗ.
	if len(out.choPhép) == 0 {
		out.mã = mãĐầu
	}
	return out
}

// xétMộtNhóm trả mã từ chối (rỗng = qua) và phạm vi credential của nhóm.
func xétMộtNhóm(db *store.DB, g plans.Group, requested, resolved string, at int64, nc *nguồnCache) (outcome.Code, []string, error) {
	// Gate model của gói: mọi thành viên của nhóm phải cho qua. Nhóm là một
	// phép VÀ về hạn mức, nên nó cũng là phép VÀ về quyền.
	for _, m := range g.Members {
		if v := policy.CheckPackageModel(m.PkgModels, requested, resolved); !v.Allowed {
			return v.Code, nil, nil
		}
	}

	// RPM CỦA GÓI: ghi lúc bán từ lâu nhưng trước bản này không gate nào đọc.
	// Nhóm đã hết lượt trong phút thì bỏ qua, như mọi phép chặn khác của gói.
	if rpm := rpmCủaNhóm(g); rpm > 0 && !policy.PackageRPMRoom(g.ID, rpm) {
		return outcome.CodeRateLimited, nil, nil
	}

	return xétNguồn(db, g, requested, resolved, at, nc)
}

// nguồnCache là những thứ cổng gói đọc MỘT lần cho cả lượt, dù xét bao nhiêu
// nhóm: nguồn đã chạm trần, và danh sách credential còn trong danh mục (chỉ đọc
// khi có nhóm thật sự phải cắt).
type nguồnCache struct {
	chạmTrần []string
	sống     []credential
	đãĐọc    bool
}

type credential struct{ provider, id string }

func (c *nguồnCache) credentials(db *store.DB) ([]credential, error) {
	if c.đãĐọc {
		return c.sống, nil
	}
	rows, err := db.SQL().Query(`SELECT id, provider FROM upstream_accounts WHERE ` + catalog.LiveSQL)
	if err != nil {
		return nil, fmt.Errorf("liệt kê credential cho cổng gói: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cr credential
		if err := rows.Scan(&cr.id, &cr.provider); err != nil {
			return nil, err
		}
		c.sống = append(c.sống, cr)
	}
	c.đãĐọc = true
	return c.sống, rows.Err()
}

// xétNguồn dựng tập credential lượt này được chạy, cho một nhóm đã qua gate
// model và rpm.
//
// Năm điều cắt, theo đúng thứ tự:
//  0. credential đã GÁN CHO GÓI (package_credentials), chỉ giữ cái còn sống và
//     còn chỗ dưới trần của gói — tính năng gán cũ, giữ nguyên;
//  1. nguồn được dùng của grant (rỗng là mọi nguồn) — phép CẤM;
//  2. bỏ nguồn của các dòng theo nguồn đã đầy — dòng đếm đã hết chỗ;
//  3. nhóm không có dòng chung nào áp cho lượt thì chỉ giữ nguồn của các dòng
//     theo nguồn còn chỗ, để lượt nào cũng có ít nhất một dòng đếm;
//  4. bỏ credential đã chạm trần trên nguồn, để lượt rơi được xuống nhóm kế
//     thay vì đụng phép chặn ở cổng chọn credential.
//
// Không điều nào cần cắt thì trả phạm vi rỗng (không cắt gì), và không đọc danh
// mục credential lần nào: đó là đường của gần như mọi lượt.
func xétNguồn(db *store.DB, g plans.Group, requested, resolved string, at int64, nc *nguồnCache) (outcome.Code, []string, error) {
	ghim, cóGhim, err := credentialGhimCònDùng(db, g)
	if err != nil {
		return "", nil, err
	}
	// Gói CÓ gán credential mà không cái nào dùng được: nhóm này không phục vụ
	// được gì, dù hạn mức còn nguyên.
	if cóGhim && len(ghim) == 0 {
		return outcome.CodePackageNoCredential, nil, nil
	}
	route := g.RouteFor(at, requested, resolved)
	allowed := g.Refs()
	if len(allowed) == 0 && len(route.FullRefs) == 0 && route.Common && len(nc.chạmTrần) == 0 {
		return "", ghim, nil
	}
	creds, err := nc.credentials(db)
	if err != nil {
		return "", nil, err
	}
	refs := make([]string, 0, len(creds))
	for _, c := range creds {
		if cóGhim && !plans.RefMatches(ghim, c.provider, c.id) {
			continue
		}
		if len(allowed) > 0 && !plans.RefMatches(allowed, c.provider, c.id) {
			continue
		}
		if plans.RefMatches(route.FullRefs, c.provider, c.id) {
			continue
		}
		if !route.Common && !plans.RefMatches(route.OpenRefs, c.provider, c.id) {
			continue
		}
		if plans.RefMatches(nc.chạmTrần, c.provider, c.id) {
			continue
		}
		refs = append(refs, c.provider+":"+c.id)
	}
	// Nhóm còn hạn mức mà không nguồn nào chạy được: đây là chỗ mã riêng của
	// tầng gói tồn tại để nói, thay vì "hết hạn mức".
	if len(refs) == 0 {
		return outcome.CodePackageNoCredential, nil, nil
	}
	return "", refs, nil
}

// rpmCủaNhóm là số lượt mỗi phút của một nhóm gói. Mọi dòng của một grant chép
// cùng một con số lúc gắn; lấy số nhỏ nhất khác 0 cho chắc trên dữ liệu sửa tay.
func rpmCủaNhóm(g plans.Group) int {
	rpm := 0
	for _, m := range g.Members {
		if m.PkgRPM > 0 && (rpm == 0 || m.PkgRPM < rpm) {
			rpm = m.PkgRPM
		}
	}
	return rpm
}

// credentialGhimCònDùng đọc tập credential admin đã GÁN CHO GÓI của nhóm và giữ
// cái còn sống trong danh mục, còn chỗ dưới trần riêng của gói. cóGhim = false
// khi gói không gán credential nào (hoặc nhóm gắn tay, không có gói trong danh
// mục): khi ấy không cắt gì.
func credentialGhimCònDùng(db *store.DB, g plans.Group) (sống []string, cóGhim bool, err error) {
	return credentialGhim(db, g, true)
}

// credentialGhim là credentialGhimCònDùng, kèm lựa chọn có xét chỗ dưới trần
// của gói hay không. Danh sách model không xét: trần đặt lại theo chu kỳ.
func credentialGhim(db *store.DB, g plans.Group, xétChỗ bool) (sống []string, cóGhim bool, err error) {
	if g.PackageID == "" {
		return nil, false, nil
	}
	creds, err := plans.ListCredentials(db, g.PackageID)
	if err != nil || len(creds) == 0 {
		return nil, false, err
	}
	sống = make([]string, 0, len(creds))
	for _, c := range creds {
		có, errLive := catalog.ProviderRefLive(db, c.AccountRef)
		if errLive != nil {
			return nil, true, errLive
		}
		if !có {
			continue
		}
		if !xétChỗ {
			sống = append(sống, c.AccountRef)
			continue
		}
		cònChỗ, errRoom := plans.CredentialHasRoom(db, g.ID, c)
		if errRoom != nil {
			return nil, true, errRoom
		}
		if cònChỗ {
			sống = append(sống, c.AccountRef)
		}
	}
	return sống, true, nil
}

// GroupServesModel trả lời theo CẤU TRÚC: nhóm gói này có phục vụ được model ấy
// không, và trên những credential nào. Đây là câu hỏi của danh sách model trả
// cho khách, nên nó KHÔNG xét gì tạm thời: hạn mức đang hết (đặt lại theo chu
// kỳ), dòng nguồn đang đầy, trần riêng của gói trên credential. Nó vẫn xét thứ
// không tự đổi: hạn dùng của gói đã qua, danh sách model của gói, phạm vi model
// của các dòng, credential gán cho gói, nguồn được dùng.
//
// Khớp từng điều với dựngCổngGói và xétNguồn, chỉ bỏ phần tạm thời.
func GroupServesModel(db *store.DB, g plans.Group, model string, now int64) (bool, func(provider, id string) bool, error) {
	if d := g.Deadline(); d > 0 && d <= now {
		return false, nil, nil
	}
	common := false
	var nguồnDòng []string
	for _, m := range g.Members {
		if m.Status == plans.StatusRemoved {
			continue
		}
		if m.Status == plans.StatusExpired {
			return false, nil, nil
		}
		if !policy.CheckPackageModel(m.PkgModels, model, model).Allowed {
			return false, nil, nil
		}
		if !m.AppliesTo(model, model) {
			continue
		}
		if m.IsSourceLine() {
			nguồnDòng = append(nguồnDòng, m.ScopeRefs...)
		} else {
			common = true
		}
	}
	if !common && len(nguồnDòng) == 0 {
		return false, nil, nil
	}
	ghim, cóGhim, err := credentialGhim(db, g, false)
	if err != nil {
		return false, nil, err
	}
	if cóGhim && len(ghim) == 0 {
		return false, nil, nil
	}
	allowed := g.Refs()
	return true, func(provider, id string) bool {
		if cóGhim && !plans.RefMatches(ghim, provider, id) {
			return false
		}
		if len(allowed) > 0 && !plans.RefMatches(allowed, provider, id) {
			return false
		}
		return common || plans.RefMatches(nguồnDòng, provider, id)
	}, nil
}
