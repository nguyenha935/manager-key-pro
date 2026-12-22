package plans

import "strings"

// SettledBy là điều kiện SQL chọn những dòng chốt thuộc về một mục nguồn ("<ncc>" hay
// "<ncc>:<mã credential>"), kèm tham số của nó.
//
// Đây là nửa SQL của RefMatches: cổng cho một khoá chạy theo mục nào thì trần của mục ấy
// phải đếm đúng những lượt của khoá ấy. Trần của gói, trần trên nguồn và trần gán trên key
// (SettledByAccount) đều đi qua đây; mỗi nơi một câu riêng thì có nơi đếm thiếu, và trần
// đếm thiếu là trần không bao giờ chạm.
//
// Mục có mã credential thì chỉ so mã: một mã không bao giờ thuộc hai nhà cung cấp.
func SettledBy(ref string) (string, []any) {
	prov, id := SplitRef(ref)
	kind, srcID, own := OwnProviderSourceID(prov)
	legacy := IsLegacyOwnFamily(prov)
	switch {
	case id != "" && own && strings.EqualFold(id, srcID):
		// Khoá mượn ảo thuộc về khoá gốc của nguồn, khoá riêng phụ thì không.
		return authIDOr(id, srcID+":bm-")
	case id != "" && legacy:
		return authIDOr(id, id+":")
	case id != "":
		return `auth_id = ?`, []any{id}
	case own:
		// Dòng chốt trước khi mỗi nguồn có tên riêng mang tên của cả họ.
		where, args := authIDOr(srcID, srcID+":")
		return `(provider = ? OR (provider = ? AND ` + where + `))`, append([]any{prov, "mkp-" + kind}, args...)
	case legacy:
		return `(provider = ? OR provider LIKE ?)`, []any{prov, prov + "-%"}
	}
	return `provider = ?`, []any{prov}
}

// authIDOr khớp đúng một mã, hoặc mọi mã bắt đầu bằng prefix. So bằng khoảng chứ không
// bằng LIKE để SQLite dùng được chỉ mục theo auth_id.
func authIDOr(id, prefix string) (string, []any) {
	end := prefix[:len(prefix)-1] + string(prefix[len(prefix)-1]+1)
	return `(auth_id = ? OR (auth_id >= ? AND auth_id < ?))`, []any{id, prefix, end}
}

// SettledByAccount là SettledBy cho account_ref của ràng buộc trên key, thứ lưu MÃ credential
// chứ không phải mục nguồn: mã đầy đủ của máy chủ, hay riêng phần đuôi (tên tệp OAuth), và
// khớp cả hai chiều như cổng chọn credential.
func SettledByAccount(ref string) (string, []any) {
	ref = strings.TrimSpace(ref)
	prov, id := SplitRef(ref)
	_, _, own := OwnProviderSourceID(prov)
	if IsLegacyOwnFamily(prov) {
		if _, full := ProviderFromOwnAuthID(id); full {
			own = true
		} else if p, ok := ProviderFromOwnAuthID(ref); ok {
			// Mã trần của một khoá nguồn riêng: "mkp-<loại>:<hex>".
			ref, own = p+":"+ref, true
		}
	}
	if own {
		return SettledBy(ref)
	}
	return `(auth_id = ? OR auth_id LIKE ? OR ? LIKE '%:' || auth_id)`, []any{ref, "%:" + ref, ref}
}
