package portal

import (
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Thẻ "Thông tin key" của cổng người dùng: MỘT hàm dựng cho ba tuyến (kiểm key
// công khai, danh sách key và chi tiết key của chủ), để ba màn hình không bao
// giờ nói ba điều khác nhau về cùng một key.

// nhàCungCấpKey là một nhà cung cấp trong danh sách cho phép của key, đã tóm
// lại: tên nhà cung cấp và số credential, KHÔNG BAO GIỜ kèm mã credential. Mã
// của credential dạng OAuth là tên tệp đăng nhập, chứa email của tài khoản bên
// thứ ba.
type nhàCungCấpKey struct {
	Provider string `json:"provider"`
	// Whole: key được dùng cả nhà cung cấp. Ngược lại Count là số credential
	// được chọn riêng.
	Whole bool `json:"whole_provider"`
	Count int  `json:"count"`
}

// thôngTinKey là những điều khoản của key mà người giữ key cần biết.
type thôngTinKey struct {
	CreatedAt  int64 `json:"created_at"`
	LastUsedAt int64 `json:"last_used_at"`
	ExpiresAt  int64 `json:"expires_at"`
	// Models rỗng là mọi model.
	Models []string `json:"models"`
	// RPM 0 là không giới hạn.
	RPM int `json:"rpm"`
	// IPCount luôn có; IPs CHỈ cho chủ key. Ai cầm một chuỗi key bị lộ không
	// được đọc ra dải IP mà chủ key đã khoá vào.
	IPCount          int             `json:"ip_count"`
	IPs              []string        `json:"ips,omitempty"`
	Providers        []nhàCungCấpKey `json:"providers"`
	BoundCredentials int             `json:"bound_credentials"`
	OverflowToWallet bool            `json:"overflow_to_wallet"`
}

// dựngThôngTinKey tóm một key thành thẻ thông tin. gắn là số credential gán cố
// định (đọc bằng soCredentialGắn), chủ nói người hỏi có phải chủ key không.
func dựngThôngTinKey(k keys.Key, gắn int, chủ bool) thôngTinKey {
	out := thôngTinKey{
		CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, ExpiresAt: k.ExpiresAt,
		Models: k.AllowedModels, RPM: k.RPM, IPCount: len(k.IPAllowlist),
		Providers: tómNhàCungCấp(k.AllowedProviders), BoundCredentials: gắn,
		OverflowToWallet: k.OverflowToWallet,
	}
	if out.Models == nil {
		out.Models = []string{}
	}
	if chủ {
		out.IPs = k.IPAllowlist
	}
	return out
}

// tómNhàCungCấp gom danh sách cho phép theo nhà cung cấp, giữ thứ tự xuất hiện.
// Một nhà cung cấp vừa có mục "cả nhà" vừa có mục credential riêng thì là cả
// nhà: bộ chọn credential cũng đọc như vậy.
func tómNhàCungCấp(danhSách []string) []nhàCungCấpKey {
	out := make([]nhàCungCấpKey, 0, len(danhSách))
	chỗ := map[string]int{}
	for _, mục := range danhSách {
		provider, ref := plans.SplitRef(mục)
		provider = strings.TrimSpace(provider)
		if provider == "" {
			continue
		}
		i, có := chỗ[strings.ToLower(provider)]
		if !có {
			i = len(out)
			chỗ[strings.ToLower(provider)] = i
			out = append(out, nhàCungCấpKey{Provider: provider})
		}
		if strings.TrimSpace(ref) == "" {
			out[i].Whole = true
		} else {
			out[i].Count++
		}
	}
	for i := range out {
		if out[i].Whole {
			out[i].Count = 0
		}
	}
	return out
}

// soCredentialGắn đếm credential gán cố định (đang bật) của từng key, một câu
// cho cả danh sách.
func soCredentialGắn(db *store.DB, ids []string) (map[string]int, error) {
	out := make(map[string]int, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	chỗ := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, errQuery := db.SQL().Query(`SELECT key_id, COUNT(*) FROM key_account_bindings
		 WHERE enabled = 1 AND key_id IN (`+chỗ+`) GROUP BY key_id`, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đếm credential gán cố định: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var n int
		if errScan := rows.Scan(&id, &n); errScan != nil {
			return nil, fmt.Errorf("đọc số credential gán cố định: %w", errScan)
		}
		out[id] = n
	}
	return out, rows.Err()
}
