package plugin

import (
	"encoding/json"
	"strings"
	"testing"
)

// createKeyCall gửi POST /keys và trả về mã HTTP + thân đã giải mã.
func createKeyCall(t *testing.T, body map[string]any) (int, map[string]any) {
	t.Helper()
	raw, errMarshal := json.Marshal(body)
	if errMarshal != nil {
		t.Fatalf("marshal: %v", errMarshal)
	}
	payload, errPayload := json.Marshal(managementRequest{Method: "POST", Path: "/keys", Body: raw})
	if errPayload != nil {
		t.Fatalf("marshal request: %v", errPayload)
	}
	rawResp, errHandle := handleManagement(payload)
	if errHandle != nil {
		t.Fatalf("handleManagement: %v", errHandle)
	}
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if errEnv := json.Unmarshal(rawResp, &env); errEnv != nil || !env.OK {
		t.Fatalf("rpc envelope: %v (%s)", errEnv, string(rawResp))
	}
	var resp struct {
		StatusCode int    `json:"StatusCode"`
		Body       []byte `json:"Body"`
	}
	if errResp := json.Unmarshal(env.Result, &resp); errResp != nil {
		t.Fatalf("decode response: %v", errResp)
	}
	out := map[string]any{}
	if errOut := json.Unmarshal(resp.Body, &out); errOut != nil {
		t.Fatalf("decode body %s: %v", string(resp.Body), errOut)
	}
	return resp.StatusCode, out
}

// Không khai hạn mức thì phải BÁO LỖI, không được bịa một cái trần.
//
// Từ f8c8eaa (18/08) tới 2026-09-05, mgmtCreateKey lặng lẽ đặt quota_kind=token,
// quota_scope=lifetime, quota_amount=1000 khi thân request không nói gì. Key sinh
// ra mang cái trần 1000 token không ai yêu cầu, và audit log ghi lại đúng con số
// bịa đó như thể admin đã khai. Trần hạn mức quyết định request bị chặn hay không,
// nên nó phải do người gọi khai. Chính repo này đã biết cách đúng:
// PackagesRepo.Create từ chối thẳng "quota_amount must be > 0".
func TestCreateKeyWithoutQuotaIsRejected(t *testing.T) {
	booted := bootTestApp(t)
	booted.portalCfg = Config{PortalPath: "/user"}
	u, errUser := booted.db.Users().Create("tester-noquota", "", "", "user")
	if errUser != nil {
		t.Fatalf("seed user: %v", errUser)
	}

	status, out := createKeyCall(t, map[string]any{"user_id": u.ID, "name": "Key trần"})
	if status != 400 {
		t.Fatalf("http %d, muốn 400: tạo key không khai hạn mức phải bị từ chối, không được bịa 1000 token (%v)", status, out)
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "hạn mức") {
		t.Fatalf("thông báo lỗi %q không nói tới hạn mức, admin không biết phải sửa gì", msg)
	}
	if id, _ := out["id"].(string); id != "" {
		t.Fatalf("bị từ chối mà vẫn sinh key %s", id)
	}

	// Và không được để lại key hay gói nào.
	keys, errKeys := booted.db.Keys().ListByUser(u.ID, 100)
	if errKeys != nil {
		t.Fatalf("list keys: %v", errKeys)
	}
	if len(keys) != 0 {
		t.Fatalf("lời gọi bị từ chối để lại %d key", len(keys))
	}
}

// Dòng khai sai cú pháp cũng không được sinh ra gì: bản cũ tạo key rồi mới dịch
// dòng, nên phải xoá key vừa tạo để lùi lại — một đường lùi có thể tự hỏng.
func TestCreateKeyWithBadLineCreatesNothing(t *testing.T) {
	booted := bootTestApp(t)
	booted.portalCfg = Config{PortalPath: "/user"}
	u, errUser := booted.db.Users().Create("tester-badline", "", "", "user")
	if errUser != nil {
		t.Fatalf("seed user: %v", errUser)
	}
	status, out := createKeyCall(t, map[string]any{
		"user_id": u.ID, "name": "Key dòng sai", "quota_mode": "rolling",
		"lines": []map[string]any{{"dimension": "credit", "total_amount": 1000}}, // thiếu chu kỳ
	})
	if status != 400 {
		t.Fatalf("http %d, muốn 400 (%v)", status, out)
	}
	keys, errKeys := booted.db.Keys().ListByUser(u.ID, 100)
	if errKeys != nil {
		t.Fatalf("list keys: %v", errKeys)
	}
	if len(keys) != 0 {
		t.Fatalf("dòng sai cú pháp vẫn để lại %d key", len(keys))
	}
}

// Ba cột keys.quota_* phải nói ĐÚNG dòng đầu admin khai. Không cổng nào đọc chúng
// nữa, nhưng response tạo key và audit log vẫn in ra, và trước bản này chúng in
// "token/1000" cho mọi key tạo bằng form — một bằng chứng cho việc chưa hề xảy ra.
func TestCreateKeyLegacyColumnsMatchDeclaredLine(t *testing.T) {
	booted := bootTestApp(t)
	booted.portalCfg = Config{PortalPath: "/user"}
	u, errUser := booted.db.Users().Create("tester-legacy", "", "", "user")
	if errUser != nil {
		t.Fatalf("seed user: %v", errUser)
	}
	status, out := createKeyCall(t, map[string]any{
		"user_id": u.ID, "name": "Key credit", "quota_mode": "lifetime",
		"lines": []map[string]any{{"dimension": "credit", "total_amount": 3_000_000_000}},
	})
	if status != 201 {
		t.Fatalf("http %d, muốn 201 (%v)", status, out)
	}
	if kind, _ := out["quota_kind"].(string); kind != "credit" {
		t.Fatalf("quota_kind = %q, muốn %q: cột cũ vẫn nói đơn vị bịa", kind, "credit")
	}
	amount, _ := out["quota_amount"].(float64)
	if int64(amount) != 3_000_000_000 {
		t.Fatalf("quota_amount = %d, muốn 3000000000", int64(amount))
	}

	id, _ := out["id"].(string)
	var detail string
	if errRow := booted.db.SQL().QueryRow(
		`SELECT detail FROM audit_log WHERE key_id = ? AND action = 'key.create'`, id).Scan(&detail); errRow != nil {
		t.Fatalf("đọc audit: %v", errRow)
	}
	if strings.Contains(detail, `"quota_amount":1000`) || strings.Contains(detail, `"quota_kind":"token"`) {
		t.Fatalf("audit ghi mặc định bịa ra: %s", detail)
	}
	if !strings.Contains(detail, `"dimension":"credit"`) || !strings.Contains(detail, "3000000000") {
		t.Fatalf("audit không ghi dòng thật admin khai: %s", detail)
	}
}
