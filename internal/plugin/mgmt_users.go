package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/nguyenha935/manager-key-pro/internal/keyview"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// mgmtUserDeletePreflight đếm mọi thứ đang trỏ vào user trước khi admin bấm xoá.
//
// Endpoint này chỉ để NHÌN. Quyền xoá không do nó cấp: mgmtDeleteUser chạy lại
// đúng bản đếm này bên trong transaction, vì giữa lúc admin đọc và lúc admin bấm,
// user vẫn có thể đăng nhập hay gọi request.
func mgmtUserDeletePreflight(id string) ([]byte, error) {
	if id == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id là bắt buộc"})
	}
	pre, errPre := app.db.Users().DeletePreflight(id, systemUsername)
	if errPre != nil {
		if store.IsNotFound(errPre) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "không tìm thấy user"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errPre.Error()})
	}
	return mgmtJSON(http.StatusOK, pre)
}

// mgmtDeleteUser xoá cứng một user, và chỉ khi user đó không còn dấu vết nào.
//
// 409 chứ không 400: yêu cầu hợp lệ về hình thức, nó xung đột với trạng thái dữ
// liệu. Thân trả về nguyên bản đếm để cổng nói được "còn 4 dòng sổ cái ví, 8 bản
// ghi thu tiền" thay vì một câu "không xoá được" mà admin không làm gì tiếp được.
//
// Không có nhánh "xoá kèm mọi thứ". Với user còn tiền hoặc còn log thì đường đúng
// là lưu trữ (status disabled) — nó đã chặn cả đăng nhập và cả key, xem
// policy.CheckUserStatus — chứ không phải xoá sổ kế toán để một hàng users biến mất.
func mgmtDeleteUser(id string) ([]byte, error) {
	if id == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id là bắt buộc"})
	}
	pre, errDel := app.db.Users().Delete(id, systemUsername)
	if errDel != nil {
		if store.IsNotFound(errDel) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "không tìm thấy user"})
		}
		if errors.Is(errDel, store.ErrUserHasHistory) {
			return mgmtJSON(http.StatusConflict, map[string]any{
				"error":     "user còn dữ liệu phụ thuộc nên không xoá được",
				"preflight": pre,
			})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errDel.Error()})
	}
	// audit_log KHÔNG bị xoá theo user — nó là vết việc admin đã làm, không phải
	// tài sản của user. Dòng này là vết cuối cùng còn lại của hàng vừa mất.
	audit("admin", "user.delete", "", id, fmt.Sprintf(`{"username":%q}`, pre.Username))
	return mgmtJSON(http.StatusOK, map[string]string{
		"status": "deleted", "id": id, "username": pre.Username,
	})
}

// mgmtUnlockUser xoá khoá đăng nhập do sai mật khẩu nhiều lần.
func mgmtUnlockUser(id string) ([]byte, error) {
	if id == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id là bắt buộc"})
	}
	if errClear := app.db.Users().ClearLock(id); errClear != nil {
		if store.IsNotFound(errClear) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "không tìm thấy user"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errClear.Error()})
	}
	audit("admin", "user.unlock", "", id, "")
	return mgmtJSON(http.StatusOK, map[string]string{"status": "unlocked", "id": id})
}

// mgmtListUserKeys trả key của MỘT user.
//
// Cần một endpoint riêng chứ không lọc từ /keys: /keys chặn ở 100 hàng
// (Keys().List(100)) vì keyview.Build chạy ba truy vấn cho mỗi key, nên khi hệ
// thống vượt 100 key thì key của một user cụ thể có thể không nằm trong danh sách
// đó và cổng lọc ra bảng rỗng — nói sai rằng user này không có key nào.
//
// Trả CÙNG hình dạng với /keys (keyview.Key + user_id) để bảng key dùng lại được
// nguyên hàm dựng hàng, không phải viết bản thứ hai lệch dần theo thời gian.
func mgmtListUserKeys(userID string) ([]byte, error) {
	if userID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "user_id là bắt buộc"})
	}
	keys, errList := app.db.Keys().ListByUser(userID, 200)
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	type adminKeyRow struct {
		keyview.Key
		UserID string `json:"user_id"`
	}
	now := store.Now()
	out := make([]adminKeyRow, 0, len(keys))
	for _, k := range keys {
		view, errView := keyview.Build(app.db, k, now)
		if errView != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errView.Error()})
		}
		out = append(out, adminKeyRow{Key: view, UserID: k.UserID})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"keys": out, "user_id": userID})
}

// ---- Cấu hình cho cổng ----

// userAdminInfo là những sự thật về trang user mà cổng KHÔNG suy ra được từ dữ
// liệu, nên phải do host nói.
//
// system_username: cổng cần biết hàng nào không có nút xoá, và biết TRƯỚC khi
// bấm, chứ không phải bấm rồi nhận 409.
//
// role_grants_admin: cột users.role là cột TRANG TRÍ. store.User.IsAdmin() không
// được gọi ở bất kỳ đâu trong plugin (đo 2026-09-05), và quyền vào trang quản trị
// đến từ management secret key của CPA, không từ cột này. Ô "Vai trò" trong modal
// cài đặt vì thế không cấp quyền gì — cổng phải nói thật điều đó thay vì để admin
// tin rằng mình vừa phong quyền cho ai.
func userAdminInfoJSON() map[string]any {
	return map[string]any{
		"system_username":   systemUsername,
		"role_grants_admin": false,
	}
}

// updateUserResult là thân 400 khi username bị trùng, tách ra để cổng nhận được
// câu tiếng Việt thay vì nguyên văn "UNIQUE constraint failed: users.username".
func duplicateUsernameJSON() ([]byte, error) {
	return mgmtJSON(http.StatusBadRequest, map[string]string{
		"error": "tên đăng nhập này đã có người dùng",
	})
}

// mustMarshalCompact dùng cho phần detail của audit.
func mustMarshalCompact(v any) string {
	raw, errMarshal := json.Marshal(v)
	if errMarshal != nil {
		return "{}"
	}
	return string(raw)
}
