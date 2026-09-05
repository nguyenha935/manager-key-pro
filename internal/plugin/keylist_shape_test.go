package plugin

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/keyview"
)

// /keys của admin phải mang CHỦ KEY, còn keyview.Key thì KHÔNG được mang.
//
// Hai vế của cùng một quyết định:
//
//   - Bảng key của admin gọi uName(k.user_id). Khi endpoint đổi sang keyview.Key
//     mà thiếu field này, JS chạy .slice trên undefined và làm TRẮNG cả trang key:
//     "Cannot read properties of undefined (reading 'slice')".
//   - Nhưng keyview.Key là CHÍNH struct mà trang kiểm tra key công khai trả cho
//     người lạ (portal/tiers.go handleCheck). Thêm user_id vào đó là rò id chủ key
//     cho bất kỳ ai cầm key.
//
// Nên chủ key được bọc thêm ở tầng admin. Test giữ cả hai vế để không ai "sửa"
// vế này bằng cách phá vế kia.
func TestAdminKeyListCarriesOwnerWithoutLeakingItInKeyview(t *testing.T) {
	bootTestApp(t)
	keyID := seedKey(t)

	status, body := mgmtCall(t, "GET", "/keys", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /keys tra %d: %v", status, body)
	}
	rows, ok := body["keys"].([]any)
	if !ok || len(rows) == 0 {
		t.Fatalf("khong co hang key nao: %v", body["keys"])
	}
	row, _ := rows[0].(map[string]any)
	owner, hasOwner := row["user_id"]
	if !hasOwner {
		t.Fatal("hang key thieu user_id — bang key se no .slice tren undefined va lam trang ca trang")
	}
	if owner == "" || owner == nil {
		t.Errorf("user_id rong tren key co chu: %v", owner)
	}
	// Các field trang thật sự vẽ phải có mặt, không chỉ user_id.
	for _, field := range []string{"state", "state_tone", "plans", "masked"} {
		if _, present := row[field]; !present {
			t.Errorf("hang key thieu %q — cot goi/luong dung khong ve duoc", field)
		}
	}
	_ = keyID

	// Vế bảo mật: keyview.Key tự nó KHÔNG được có user_id.
	raw, errMarshal := json.Marshal(keyview.Key{})
	if errMarshal != nil {
		t.Fatalf("marshal keyview.Key: %v", errMarshal)
	}
	var shape map[string]any
	if errUnmarshal := json.Unmarshal(raw, &shape); errUnmarshal != nil {
		t.Fatalf("unmarshal keyview.Key: %v", errUnmarshal)
	}
	if _, leaked := shape["user_id"]; leaked {
		t.Error("keyview.Key mang user_id — trang kiem tra key cong khai se ro id chu key cho nguoi la")
	}
}
