package plans

import (
	"slices"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/policy"
)

// PHẠM VI MODEL CỦA DÒNG HẠN MỨC.
//
// Một gói khai được "100M token tổng, trong đó 20M cho opus": dòng tổng không
// có phạm vi, dòng opus có phạm vi claude-opus-*. Lượt gọi opus tính vào CẢ HAI
// dòng; lượt gọi model khác chỉ tính vào dòng tổng. Dòng opus đầy thì opus bị
// chặn trong gói đó, model khác vẫn chạy.
//
// Cú pháp phạm vi là cú pháp danh sách model của gói (policy.CheckPackageModel),
// và lượt gọi khớp khi model khách gọi HOẶC model đã giải khớp, đúng như gate
// model của gói. Một định nghĩa cho cả hai, nên chúng không lệch nhau.

// NormalizeScopeModels bỏ khoảng trắng, mục rỗng và mục trùng, rồi xếp thứ tự,
// để hai cách gõ cùng một phạm vi ra cùng một dòng.
func NormalizeScopeModels(models []string) []string {
	out := make([]string, 0, len(models))
	for _, m := range models {
		if m = strings.TrimSpace(m); m != "" && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

// encodeScope là cách ghi DUY NHẤT của một phạm vi xuống cột scope_models:
// chuẩn hoá rồi mã hoá, và phạm vi rỗng ghi chuỗi rỗng (đúng giá trị mặc định
// của cột và của mọi dòng có trước bậc 19). Ghi "[]" cho phạm vi rỗng là có hai
// cách viết cùng một nghĩa, và chỉ mục duy nhất của dòng gói sẽ coi chúng là
// hai dòng khác nhau.
func encodeScope(models []string) (string, error) {
	norm := NormalizeScopeModels(models)
	if len(norm) == 0 {
		return "", nil
	}
	return encodeModels(norm)
}

// AppliesTo báo dòng này có tính cho một lượt gọi model ấy không.
func (p KeyPackage) AppliesTo(requested, resolved string) bool {
	if len(p.ScopeModels) == 0 {
		return true
	}
	return policy.CheckPackageModel(p.ScopeModels, requested, resolved).Allowed
}

// PHẠM VI NGUỒN CỦA DÒNG, và NGUỒN ĐƯỢC DÙNG CỦA GRANT.
//
// Mục có hai hình dạng, đúng khuôn danh sách nhà cung cấp của key: "<ncc>" là
// cả nguồn, "<ncc>:<mã credential>" là đúng một credential.
//
// Hai thứ tách nhau. Nguồn được dùng (PkgRefs) là phép CẤM: lượt của grant chỉ
// chạy trên các nguồn ấy. Dòng theo nguồn (ScopeRefs) là phép ĐẾM: dòng chỉ tính
// khi lượt chạy trên nguồn của nó, và không cấm key chạy nguồn khác. Đây là
// cách LiteLLM và APIM đặt trần theo nguồn.

// OwnProviderSourceID tách tên nhà cung cấp nguồn riêng chuẩn mới
// "mkp-(embed|rerank|live|systemone)-<hex>" thành loại đường (kind) và mã
// nguồn gốc "mkp-<kind>:<hex>". Không khớp nếu chứa dấu hai chấm.
func OwnProviderSourceID(prov string) (kind, sourceID string, ok bool) {
	prov = strings.TrimSpace(prov)
	if prov == "" || strings.Contains(prov, ":") {
		return "", "", false
	}
	for _, k := range []string{"embed", "rerank", "live", "systemone"} {
		pfx := "mkp-" + k + "-"
		if len(prov) > len(pfx) && strings.EqualFold(prov[:len(pfx)], pfx) {
			hex := strings.TrimSpace(prov[len(pfx):])
			if hex != "" {
				return k, "mkp-" + k + ":" + hex, true
			}
		}
	}
	return "", "", false
}

// ProviderFromOwnAuthID suy tên nhà cung cấp "mkp-<kind>-<hex>" từ mã khoá
// nguồn riêng "mkp-<kind>:<hex>" hoặc "mkp-<kind>:<hex>:<subkey>".
func ProviderFromOwnAuthID(authID string) (provider string, ok bool) {
	authID = strings.TrimSpace(authID)
	for _, k := range []string{"embed", "rerank", "live", "systemone"} {
		pfx := "mkp-" + k + ":"
		if len(authID) > len(pfx) && strings.EqualFold(authID[:len(pfx)], pfx) {
			rest := authID[len(pfx):]
			if i := strings.IndexByte(rest, ':'); i >= 0 {
				rest = rest[:i]
			}
			rest = strings.TrimSpace(rest)
			if rest != "" {
				return "mkp-" + k + "-" + rest, true
			}
		}
	}
	return "", false
}

// IsLegacyOwnFamily báo tên nhà cung cấp là họ nguồn riêng kiểu cũ (mkp-embed,
// mkp-rerank, mkp-live, mkp-systemone) chưa tách theo mã nguồn.
func IsLegacyOwnFamily(prov string) bool {
	switch strings.ToLower(strings.TrimSpace(prov)) {
	case "mkp-embed", "mkp-rerank", "mkp-live", "mkp-systemone":
		return true
	default:
		return false
	}
}

// VirtualBorrowSourceID tách mã nguồn gốc "mkp-<kind>:<hex>" từ mã khoá mượn
// ảo "mkp-<kind>:<hex>:bm-<suffix>". Tuyệt đối không khớp khoá riêng phụ
// "mkp-<kind>:<hex>:<6hex>" để giữ nguyên cô lập giữa các khoá riêng cùng nguồn.
func VirtualBorrowSourceID(authID string) (sourceID string, ok bool) {
	authID = strings.TrimSpace(authID)
	for _, k := range []string{"embed", "rerank", "live", "systemone"} {
		pfx := "mkp-" + k + ":"
		if len(authID) <= len(pfx) || !strings.EqualFold(authID[:len(pfx)], pfx) {
			continue
		}
		rest := authID[len(pfx):]
		idx := strings.IndexByte(rest, ':')
		if idx <= 0 {
			return "", false
		}
		hexPart := strings.TrimSpace(rest[:idx])
		sub := rest[idx+1:]
		if hexPart == "" || len(sub) <= 3 || !strings.EqualFold(sub[:3], "bm-") {
			return "", false
		}
		suffix := strings.TrimSpace(sub[3:])
		if suffix == "" || strings.Contains(suffix, ":") {
			return "", false
		}
		return "mkp-" + k + ":" + hexPart, true
	}
	return "", false
}

// RefMatches báo credential (nhà cung cấp, mã) có nằm trong danh sách mục không.
// Credential không khai nhà cung cấp thì không khớp mục nào: không ai chứng minh
// được nó thuộc về đâu.
func RefMatches(refs []string, provider, id string) bool {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return false
	}
	id = strings.TrimSpace(id)
	lowerProv := strings.ToLower(provider)
	lowerID := strings.ToLower(id)
	for _, ref := range refs {
		prov, credID := SplitRef(ref)
		// Nhánh chuẩn: khớp chính xác nhà cung cấp và (nếu có) đúng một khoá cụ thể.
		if strings.EqualFold(prov, provider) {
			if credID == "" {
				return true // cả nhà cung cấp hoặc cả nguồn riêng
			}
			if id != "" && strings.EqualFold(credID, id) {
				return true // đúng credential này, không ăn lan sang khoá khác cùng nguồn
			}
			// Khoá mượn ảo ":bm-" nằm dưới credential gốc <sourceID> của nguồn riêng,
			// không ăn lan sang khoá riêng phụ ":<6hex>".
			if srcOfID, ok := VirtualBorrowSourceID(id); ok && strings.EqualFold(credID, srcOfID) {
				return true
			}
			continue
		}
		// Nhánh tương thích ngược: quy tắc cũ ghi họ mkp-<kind> (hoặc mkp-<kind>:mkp-<kind>:<hex>)
		// vẫn khớp nguồn mới mang provider mkp-<kind>-<hex> và mọi khoá con của nó.
		if IsLegacyOwnFamily(prov) && strings.HasPrefix(lowerProv, strings.ToLower(prov)+"-") {
			if credID == "" {
				return true
			}
			lowerCred := strings.ToLower(credID)
			if id != "" && (lowerID == lowerCred || strings.HasPrefix(lowerID, lowerCred+":")) {
				return true
			}
		}
	}
	return false
}

// IsSourceLine báo dòng này chỉ tính khi lượt chạy trên một nguồn.
func (p KeyPackage) IsSourceLine() bool { return len(p.ScopeRefs) > 0 }

// AppliesToCall báo dòng này có tính cho một lượt ĐÃ CHẠY trên credential ấy
// không: khớp phạm vi model và, nếu dòng có phạm vi nguồn, khớp nguồn.
func (p KeyPackage) AppliesToCall(requested, resolved, provider, authID string) bool {
	if !p.AppliesTo(requested, resolved) {
		return false
	}
	return !p.IsSourceLine() || RefMatches(p.ScopeRefs, provider, authID)
}

// Route là câu trả lời của một nhóm cho một lượt gọi, TRƯỚC khi biết lượt chạy
// trên credential nào.
type Route struct {
	// Serves: nhóm nhận được lượt này.
	Serves bool
	// Common: có dòng chung (không giới hạn nguồn) áp cho lượt.
	Common bool
	// OpenRefs và FullRefs là nguồn của các dòng theo nguồn áp cho lượt, còn
	// chỗ và đã đầy.
	OpenRefs, FullRefs []string
}

// RouteFor xét một nhóm cho một lượt gọi model ấy ngay lúc now.
//
// Dòng chung áp cho model mà đã chặn thì nhóm không nhận lượt. Dòng theo nguồn
// đầy KHÔNG chặn nhóm: nó chỉ loại nguồn của nó (cổng gói cắt tập credential).
// Nhóm nhận lượt khi có dòng chung áp cho lượt, hoặc có ít nhất một dòng theo
// nguồn còn chỗ — khi đó lượt chỉ được chạy trên các nguồn ấy, để lượt nào cũng
// có ít nhất một dòng đếm.
func (g Group) RouteFor(now int64, requested, resolved string) Route {
	var r Route
	for i := range g.Members {
		member := &g.Members[i]
		if member.Status == StatusRemoved || !member.AppliesTo(requested, resolved) {
			continue
		}
		chặn := member.Status != StatusActive || chặnDẫnXuất(member, now)
		if member.IsSourceLine() {
			if chặn {
				r.FullRefs = append(r.FullRefs, member.ScopeRefs...)
			} else {
				r.OpenRefs = append(r.OpenRefs, member.ScopeRefs...)
			}
			continue
		}
		if chặn {
			return Route{}
		}
		r.Common = true
	}
	r.Serves = r.Common || len(r.OpenRefs) > 0
	return r
}

// ServesModel báo nhóm này nhận được một lượt gọi model ấy ngay lúc now.
func (g Group) ServesModel(now int64, requested, resolved string) bool {
	return g.RouteFor(now, requested, resolved).Serves
}

// Refs là nguồn được dùng của grant: mọi dòng chép cùng một danh sách lúc gắn,
// nên lấy của dòng đầu có khai.
func (g Group) Refs() []string {
	for _, m := range g.Members {
		if len(m.PkgRefs) > 0 {
			return m.PkgRefs
		}
	}
	return nil
}
