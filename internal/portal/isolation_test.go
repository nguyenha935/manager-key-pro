package portal

import (
	"database/sql"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedRequest dựng một request đã chốt tiền cho một key.
//
// Viết thẳng bằng SQL chứ không đi qua máy trạng thái request: phép kiểm này
// nói về quyền đọc, và một máy trạng thái đầy đủ ở giữa chỉ làm mờ điều đó.
func seedRequest(t *testing.T, db *store.DB, requestID, keyID, userID string,
	tokens, costMicro, chargedMicro int64) {
	t.Helper()
	now := store.Now()
	errTx := db.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
			INSERT INTO requests (request_id, key_id, user_id, kind, model_requested,
				model_resolved, started_at, finalized_at, outcome, http_status)
			VALUES (?, ?, ?, 'chat', 'mo-hinh-thu', 'mo-hinh-thu', ?, ?, 'ok', 200)`,
			requestID, keyID, userID, now, now); err != nil {
			return err
		}
		_, err := tx.Exec(`
			INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, model,
				uncached_input, output, total_tokens, cost_micro,
				charged_wallet_micro, charged_quota_micro_equiv, settled_at)
			VALUES (?, 'served', 'served', ?, ?, 'mo-hinh-thu', ?, ?, ?, ?, ?, 0, ?)`,
			requestID, keyID, userID, tokens/2, tokens-tokens/2, tokens,
			costMicro, chargedMicro, now)
		return err
	})
	if errTx != nil {
		t.Fatalf("dựng request mẫu: %v", errTx)
	}
}

// TestNguoiDungAKhongDocDuocDuLieuCuaB là phép kiểm trung tâm của cổng này.
//
// Mọi tuyến /me/* lọc theo mã người dùng lấy TỪ PHIÊN, không lấy từ tham số.
// Phép kiểm đi qua từng cửa mà một người tò mò sẽ gõ vào: mã key, mã request,
// bộ lọc theo key, và cửa lộ lại chuỗi key.
func TestNguoiDungAKhongDocDuocDuLieuCuaB(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")

	clientA := h.register("nguoia", "matkhaurat-dai")
	clientB := h.register("nguoib", "matkhaurat-dai")
	userA, userB := h.userID(clientA), h.userID(clientB)

	keyB := h.makeKey(userB, "key cua B")
	chuỗiB, errChuỗi := keys.Reveal(h.db, testSecret, keyB.ID)
	if errChuỗi != nil {
		t.Fatalf("đọc chuỗi key của B: %v", errChuỗi)
	}
	// Gói có thật, để cửa mua hàng trượt vì QUYỀN SỞ HỮU chứ không vì một mã
	// gói không tồn tại: một phép kiểm trượt vì lý do khác thì nó không canh gì.
	pkg := h.makePackage("goi thu", 1_000_000)
	seedRequest(t, h.db, "req_cua_b", keyB.ID, userB, 1000, 2_000_000, 1_500_000)

	// Ví của B phải có tiền để chắc chắn phép kiểm không đang so hai số 0.
	if _, err := account.Recharge(h.db, userB, 5_000_000, account.ReasonRecharge,
		"nap_cho_b", "test", account.ReferralConfig{}); err != nil {
		t.Fatalf("nạp ví cho B: %v", err)
	}

	cases := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"chi tiết key của B", "GET", "/me/keys/detail?id=" + keyB.ID, nil},
		{"nhật ký lọc theo key của B", "GET", "/me/logs?key_id=" + keyB.ID, nil},
		// KHÔNG liệt kê /me/logs/detail: tuyến ấy đã bị xoá, nên ServeMux trả 404
		// vì không có tuyến chứ không vì kiểm quyền - một hàng xanh vì lý do
		// khác là một hàng không canh gì. Việc tuyến đó còn bị xoá do phép kiểm
		// riêng canh.
		{"lộ lại key của B", "POST", "/me/keys/reveal", map[string]string{"id": keyB.ID}},
		{"đổi chuỗi key của B", "POST", "/me/keys/regenerate",
			map[string]string{"id": keyB.ID}},
		{"gỡ gói trên key của B", "POST", "/me/keys/packages/remove",
			map[string]string{"key_id": keyB.ID, "group_id": "grp_bat_ky"}},
		{"đổi thứ tự gói trên key của B", "POST", "/me/keys/packages/priority",
			map[string]any{"key_id": keyB.ID, "group_id": "grp_bat_ky", "priority": 1}},
		{"sửa key của B", "POST", "/me/keys/update",
			map[string]any{"id": keyB.ID, "name": "bi chiem"}},
		{"mua thêm gói vào key của B", "POST", "/me/orders",
			map[string]any{"package_id": pkg.ID, "kind": "topup", "key_id": keyB.ID}},
	}
	for _, c := range cases {
		status, body := h.call(clientA, c.method, c.path, c.body, nil)
		if status != http.StatusNotFound {
			t.Errorf("%s: A nhận %d %v, phải là 404", c.name, status, body)
		}
	}

	// Chuỗi key của B phải còn hiệu lực. Một lời gọi đổi chuỗi bị từ chối mà
	// vẫn kịp ghi thì key của B chết hẳn: không ai gọi được nữa, và chủ nó
	// không hề biết vì sao.
	if _, errBăm := keys.ByHash(h.db, crypto.HashKey(chuỗiB)); errBăm != nil {
		t.Fatalf("chuỗi key của B mất hiệu lực sau khi A thử đổi: %v", errBăm)
	}

	// Tên key của B phải còn nguyên: một lời gọi bị từ chối mà vẫn kịp ghi là
	// một lời gọi đã kiểm quyền SAU khi ghi.
	_, detail := h.call(clientB, "GET", "/me/keys/detail?id="+keyB.ID, nil, nil)
	if key, _ := detail["key"].(map[string]any); key == nil || key["name"] != "key cua B" {
		t.Fatalf("tên key của B đã đổi thành %v", detail["key"])
	}

	// Danh sách và các bảng tổng hợp của A phải trống trơn.
	_, list := h.call(clientA, "GET", "/me/keys", nil, nil)
	if items, _ := list["keys"].([]any); len(items) != 0 {
		t.Fatalf("A thấy %d key, phải là 0", len(items))
	}
	_, logs := h.call(clientA, "GET", "/me/logs", nil, nil)
	if items, _ := logs["logs"].([]any); len(items) != 0 {
		t.Fatalf("A thấy %d dòng nhật ký của người khác", len(items))
	}
	_, wallet := h.call(clientA, "GET", "/me/wallet", nil, nil)
	if balance, _ := wallet["balance"].(float64); balance != 0 {
		t.Fatalf("ví của A báo số dư %v, mà tiền đó là của B", balance)
	}
	// Hai tuyến thống kê, hai câu hỏi: /me/stats vẽ biểu đồ trang chủ, /me/usage
	// vẽ khối Hạn mức đã dùng của trang Key. Cả hai phải đếm 0 cho A.
	for _, tuyến := range []string{"/me/stats", "/me/usage"} {
		_, tk := h.call(clientA, "GET", tuyến, nil, nil)
		totals, _ := tk["totals"].(map[string]any)
		if requests, _ := totals["requests"].(float64); requests != 0 {
			t.Fatalf("%s của A đếm %v lượt gọi của người khác", tuyến, requests)
		}
	}

	// Tổng của A cũng phải là 0: một con số tổng đếm cả request của người khác
	// còn tệ hơn một danh sách rò, vì nó không lộ ra ở đâu cả.
	if tổng, _ := logs["total"].(float64); tổng != 0 {
		t.Fatalf("A thấy tổng %v dòng nhật ký, phải là 0", tổng)
	}

	// Và B vẫn đọc được đúng dữ liệu của chính mình: một phép cách ly chặn cả
	// chủ sở hữu thì không phải là cách ly, mà là hỏng.
	status, mine := h.call(clientB, "GET", "/me/logs", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("B đọc nhật ký của mình trả %d", status)
	}
	if items, _ := mine["logs"].([]any); len(items) != 1 {
		t.Fatalf("B thấy %d dòng nhật ký của mình, muốn 1", len(items))
	}
	if tổng, _ := mine["total"].(float64); tổng != 1 {
		t.Fatalf("tổng của B là %v, muốn 1", tổng)
	}
	// Tổng phải ĐỘC LẬP với cỡ trang: đó là cả lý do nó tồn tại. Lấy một trang
	// rỗng (offset vượt quá số dòng) mà tổng vẫn phải nói đúng một dòng.
	_, quaTrang := h.call(clientB, "GET", "/me/logs?limit=1&offset=5", nil, nil)
	if items, _ := quaTrang["logs"].([]any); len(items) != 0 {
		t.Fatalf("trang vượt quá cuối trả %d dòng, muốn 0", len(items))
	}
	if tổng, _ := quaTrang["total"].(float64); tổng != 1 {
		t.Fatalf("tổng ở trang vượt quá cuối là %v, muốn 1", tổng)
	}
	// Và tổng chịu đúng bộ lọc mà danh sách chịu.
	_, locSai := h.call(clientB, "GET", "/me/logs?outcome=khong-co-ket-qua-nay", nil, nil)
	if tổng, _ := locSai["total"].(float64); tổng != 0 {
		t.Fatalf("tổng khi lọc theo một kết quả không tồn tại là %v, muốn 0", tổng)
	}
	if userA == userB {
		t.Fatal("hai tài khoản thử lại có cùng một mã")
	}
}

// TestPhienCuaNguoiBiKhoaDungNgayLapTuc canh phép xét trạng thái nằm ở MỖI
// request chứ không chỉ ở lúc đăng nhập.
func TestPhienCuaNguoiBiKhoaDungNgayLapTuc(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoidung", "matkhaurat-dai")
	userID := h.userID(c)

	if err := account.SetStatus(h.db, userID, account.StatusDisabled); err != nil {
		t.Fatalf("khoá tài khoản: %v", err)
	}
	if status, _ := h.call(c, "GET", "/me", nil, nil); status != http.StatusForbidden {
		t.Fatalf("người đã bị khoá vẫn đọc được /me: %d", status)
	}
}
