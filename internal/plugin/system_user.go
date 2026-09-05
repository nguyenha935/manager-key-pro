package plugin

import (
	"log"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Key không bắt buộc phải có user.
//
// keys.user_id trong schema là NOT NULL REFERENCES users(id) ON DELETE CASCADE,
// và user_id còn chảy sâu vào mọi đường billing (reservations, key_packages,
// ví, ledger). Tháo cột NOT NULL là một migration phá dữ liệu và đòi sửa cả
// chuỗi hold/charge/spill — quá rủi ro cho cái lợi "không chọn user lúc tạo".
//
// Đường an toàn và đủ nghĩa: mỗi lần tạo key KHÔNG chọn owner, plugin bảo đảm
// tồn tại MỘT user hệ thống ('system', role admin, không mật khẩu, không
// telegram) và gán key đó cho user này. Key vẫn hoạt động bình thường: gate,
// quota, log, analytics đều chạy như key thường. Khi admin muốn chuyển key cho
// ai đó thì dùng "User sở hữu" ở trang chi tiết (mgmtUpdateKey đã hỗ trợ
// transfer sẵn). Ví của 'system' luôn 0 — tràn sang ví sẽ bị từ chối đúng như
// một key thường hết tiền, không âm tiền ai.

const systemUsername = "system"

// EnsureSystemUser returns the shared system account, creating it on first use.
// Idempotent: two concurrent creates race on the unique username and the loser
// just reads the winner's row.
func EnsureSystemUser(db *store.DB) (store.User, error) {
	if u, errGet := db.Users().ByUsername(systemUsername); errGet == nil {
		return u, nil
	}
	u, errCreate := db.Users().Create(systemUsername, "", "", "admin")
	if errCreate != nil {
		// Lost the create race — the row exists now, read it.
		if strings.Contains(strings.ToLower(errCreate.Error()), "duplicate") ||
			strings.Contains(strings.ToLower(errCreate.Error()), "unique") {
			return db.Users().ByUsername(systemUsername)
		}
		return store.User{}, errCreate
	}
	log.Printf("[mkp] created system user %s for ownerless keys", u.ID)
	return u, nil
}
