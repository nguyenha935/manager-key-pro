package plugin

import (
	"encoding/json"
	"testing"
)

// Tạo key với quota NHIỀU DÒNG phải tạo ĐÚNG các dòng admin khai và KHÔNG GÌ KHÁC.
//
// Trước bản 2026-09-05, issue.Key luôn dựng một gói mặc định trước, rồi management
// đánh dấu nó 'removed' và mới dựng nhóm thật — mỗi key tạo bằng form để lại một
// hàng rác. Giờ dòng khai được đưa thẳng vào issue.Spec.Windows, nên số hàng
// 'removed' phải bằng 0: có hàng nào là màn tạo-rồi-xoá đã quay lại.
func TestCreateKeyWithMultipleQuotaLines(t *testing.T) {
	booted := bootTestApp(t)
	booted.portalCfg = Config{PortalPath: "/user"}

	u, errUser := booted.db.Users().Create("tester-lines", "", "", "user")
	if errUser != nil {
		t.Fatalf("seed user: %v", errUser)
	}

	body := map[string]any{
		"user_id":    u.ID,
		"name":       "Key nhiều dòng",
		"quota_mode": "rolling",
		"lines": []map[string]any{
			{"dimension": "token", "total_amount": 100000, "period_hours": 5},
			{"dimension": "request", "period_hours": 24, "unlimited": true},
		},
	}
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
	// Hai lớp bọc: envelope RPC {ok, result} ngoài cùng, bên trong là
	// managementResponse{StatusCode, Headers, Body}.
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if errEnv := json.Unmarshal(rawResp, &env); errEnv != nil {
		t.Fatalf("decode envelope: %v (%s)", errEnv, string(rawResp))
	}
	if !env.OK {
		t.Fatalf("rpc error: %+v", env.Error)
	}
	var resp struct {
		StatusCode int    `json:"StatusCode"`
		Body       []byte `json:"Body"`
	}
	if errResp := json.Unmarshal(env.Result, &resp); errResp != nil {
		t.Fatalf("decode managementResponse: %v (%s)", errResp, string(env.Result))
	}
	var out struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	if errOut := json.Unmarshal(resp.Body, &out); errOut != nil {
		t.Fatalf("decode body %s: %v", string(resp.Body), errOut)
	}
	if out.ID == "" {
		t.Fatalf("create failed (http %d): %s", resp.StatusCode, out.Error)
	}

	groups, errGroups := booted.db.PackageGroups().ListGroups(out.ID)
	if errGroups != nil {
		t.Fatalf("list groups: %v", errGroups)
	}
	liveCount := 0
	dims := map[string]bool{}
	for _, g := range groups {
		for _, m := range g.Members {
			if m.Status != "removed" {
				liveCount++
				dims[m.Dimension] = true
			}
		}
	}
	if liveCount != 2 {
		t.Fatalf("want exactly 2 live package rows, got %d across %d groups", liveCount, len(groups))
	}
	if !dims["token"] || !dims["request"] {
		t.Fatalf("live rows missing declared dimensions: %v", dims)
	}
	all, errAll := booted.db.KeyPackages().ListByKey(out.ID)
	if errAll != nil {
		t.Fatalf("list packages: %v", errAll)
	}
	for _, pkg := range all {
		if pkg.Status == "removed" {
			t.Fatalf("còn hàng 'removed' (%s, %s): gói mặc định lại được tạo ra rồi xoá đi",
				pkg.ID, pkg.Dimension)
		}
	}
	if len(all) != 2 {
		t.Fatalf("key có %d hàng key_packages, muốn đúng 2 dòng admin khai", len(all))
	}
}
