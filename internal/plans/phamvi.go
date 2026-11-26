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

// ServesModel báo nhóm này nhận được một lượt gọi model ấy ngay lúc now.
//
// Hai điều kiện: có ít nhất một dòng tính cho model này (nhóm chỉ có dòng
// riêng cho model khác thì không phục vụ được lượt này, nếu không lượt ấy chạy
// mà không dòng nào đếm), và MỌI dòng tính cho model này còn chỗ. Dòng của
// model khác không chặn.
//
// Phép chặn của từng dòng là đúng phép của BlockingLine (đường tính tiền), chỉ
// thu về các dòng áp cho model.
func (g Group) ServesModel(now int64, requested, resolved string) bool {
	áp := 0
	for i := range g.Members {
		member := &g.Members[i]
		if member.Status == StatusRemoved || !member.AppliesTo(requested, resolved) {
			continue
		}
		if member.Status != StatusActive || chặnDẫnXuất(member, now) {
			return false
		}
		áp++
	}
	return áp > 0
}
