package plugin

import (
	"encoding/json"
	"testing"
)

// Key tạo KHÔNG chọn user phải thành công và thuộc về user hệ thống —
// không bị chặn "user_id required".
func TestCreateKeyWithoutOwner(t *testing.T) {
	booted := bootTestApp(t)
	booted.portalCfg = Config{PortalPath: "/user"}

	body := map[string]any{
		"name":       "Key không có chủ",
		"quota_mode": "lifetime",
		"lines":      []map[string]any{{"dimension": "credit", "total_amount": 500000}},
	}
	raw, _ := json.Marshal(body)
	payload, _ := json.Marshal(managementRequest{Method: "POST", Path: "/keys", Body: raw})
	rawResp, errHandle := handleManagement(payload)
	if errHandle != nil {
		t.Fatalf("handleManagement: %v", errHandle)
	}
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if errEnv := json.Unmarshal(rawResp, &env); errEnv != nil || !env.OK {
		t.Fatalf("create without owner failed: %v / %+v (%s)", errEnv, env.Error, string(rawResp))
	}
	var resp struct {
		StatusCode int    `json:"StatusCode"`
		Body       []byte `json:"Body"`
	}
	_ = json.Unmarshal(env.Result, &resp)
	var out struct {
		ID     string `json:"id"`
		UserID string `json:"user_id"`
		Error  string `json:"error"`
	}
	if errOut := json.Unmarshal(resp.Body, &out); errOut != nil || out.ID == "" {
		t.Fatalf("create failed (http %d): %s / %v", resp.StatusCode, out.Error, errOut)
	}
	if out.UserID == "" {
		t.Fatal("key must still carry a user_id (the system user) for billing")
	}
	sys, errSys := EnsureSystemUser(booted.db)
	if errSys != nil {
		t.Fatalf("system user: %v", errSys)
	}
	if out.UserID != sys.ID {
		t.Fatalf("ownerless key should belong to the system user %s, got %s", sys.ID, out.UserID)
	}
}
