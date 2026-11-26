package request

import (
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Cổng của LỚP GÓI, chạy TRƯỚC phép giữ chỗ và trước lớp key.
//
// Luật Cậu chốt: gói là lớp TRÊN của key, phải qua được gói mới xuống tới
// quyền của key. Key không mất gì — bộ máy quyền và chặn của nó giữ nguyên
// từng dòng; đây là một tầng mới nằm trên.
//
// VÀ NÓ CHỈ HẸP ĐƯỢC XUỐNG. Không nhánh nào ở đây mở thêm cho key một thứ mà
// tầng key đã chặn: phạm vi của gói đi vào vé, và cổng chọn credential CẮT tập
// ứng viên theo phạm vi ấy TRƯỚC khi bộ máy của tầng key chạy trong phần còn
// lại.
//
// Ba phép hỏi cho mỗi nhóm gói, theo đúng thứ tự chuỗi:
//
//	gate model của gói  ·  credential của gói còn ai sống và còn chỗ  ·  (hạn mức, do money xử)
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
	var mãĐầu outcome.Code
	for _, g := range nhóm {
		mã, refs, err := xétMộtNhóm(db, g, requested, resolved)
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
func xétMộtNhóm(db *store.DB, g plans.Group, requested, resolved string) (outcome.Code, []string, error) {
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

	// Gắn tay thì không có gói trong danh mục để đọc tập credential.
	if g.PackageID == "" {
		return "", nil, nil
	}
	creds, errCreds := plans.ListCredentials(db, g.PackageID)
	if errCreds != nil {
		return "", nil, errCreds
	}
	if len(creds) == 0 {
		return "", nil, nil
	}

	sống := make([]string, 0, len(creds))
	for _, c := range creds {
		có, errLive := catalog.ProviderRefLive(db, c.AccountRef)
		if errLive != nil {
			return "", nil, errLive
		}
		if !có {
			continue
		}
		cònChỗ, errRoom := plans.CredentialHasRoom(db, g.ID, c)
		if errRoom != nil {
			return "", nil, errRoom
		}
		if !cònChỗ {
			continue
		}
		sống = append(sống, c.AccountRef)
	}
	// Gói CÓ ghim credential mà không cái nào dùng được: nhóm này không phục
	// vụ được gì, dù hạn mức còn nguyên. Đây là chỗ mã riêng của tầng gói tồn
	// tại để nói.
	if len(sống) == 0 {
		return outcome.CodePackageNoCredential, nil, nil
	}
	return "", sống, nil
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
