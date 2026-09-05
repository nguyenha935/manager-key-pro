package plugin

import (
	"encoding/json"
	"strings"
	"testing"
)

// /upstream/keys trả ĐUÔI API-KEY + ENDPOINT cho từng credential — hai thứ duy
// nhất nhận diện được credential với người vận hành, vì cả hai đều do chính họ
// gõ vào config.yaml. Endpoint này KHÔNG có đường ghi: không tồn tại bí danh
// nào để đặt.
func TestUpstreamKeysReturnsTailAndEndpoint(t *testing.T) {
	bootTestApp(t)

	if _, errExec := app.db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, base_url, source, status, first_seen, last_seen)
		VALUES ('claude:apikey:47615d85c637', 'claude', 'https://gorouter.app', 'config', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed catalog: %v", errExec)
	}
	if errSet := app.db.Settings().Set("upstream_tail.claude:apikey:47615d85c637", "N1"); errSet != nil {
		t.Fatalf("seed tail: %v", errSet)
	}

	raw, errList := mgmtUpstreamKeys()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	var env struct {
		OK     bool               `json:"ok"`
		Result managementResponse `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &env); errUnmarshal != nil || !env.OK {
		t.Fatalf("envelope: %v ok=%v", errUnmarshal, env.OK)
	}
	var body struct {
		Credentials []struct {
			ID      string `json:"id"`
			Tail    string `json:"tail"`
			BaseURL string `json:"base_url"`
		} `json:"credentials"`
	}
	if errDecode := json.Unmarshal(env.Result.Body, &body); errDecode != nil {
		t.Fatalf("decode: %v", errDecode)
	}
	found := false
	for _, c := range body.Credentials {
		if c.ID == "claude:apikey:47615d85c637" {
			found = true
			if c.Tail != "N1" {
				t.Errorf("tail = %q, muốn \"N1\"", c.Tail)
			}
			if c.BaseURL != "https://gorouter.app" {
				t.Errorf("base_url = %q", c.BaseURL)
			}
		}
	}
	if !found {
		t.Fatalf("không trả credential: %s", env.Result.Body)
	}

	// Api-key đầy đủ không bao giờ ra khỏi endpoint này — chỉ 2 ký tự cuối.
	if strings.Contains(string(env.Result.Body), "sk-") {
		t.Fatal("phản hồi chứa chuỗi key thô")
	}
}

// Credential OAuth KHÔNG có api-key — kind phải là "oauth" và Email phải bóc
// được từ tên file credential, để panel hiện email tài khoản thay vì đuôi key.
func TestUpstreamKeysMarksOAuthByEmail(t *testing.T) {
	bootTestApp(t)

	if _, errExec := app.db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, account_type, source, status, first_seen, last_seen)
		VALUES ('antigravity-thanhnhan727b@gmail.com.json', 'antigravity', 'oauth', 'config', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed catalog: %v", errExec)
	}

	raw, errList := mgmtUpstreamKeys()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	var env struct {
		Result managementResponse `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &env); errUnmarshal != nil {
		t.Fatalf("envelope: %v", errUnmarshal)
	}
	var body struct {
		Credentials []struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Email string `json:"email"`
			Tail  string `json:"tail"`
		} `json:"credentials"`
	}
	if errDecode := json.Unmarshal(env.Result.Body, &body); errDecode != nil {
		t.Fatalf("decode: %v", errDecode)
	}
	found := false
	for _, c := range body.Credentials {
		if c.ID == "antigravity-thanhnhan727b@gmail.com.json" {
			found = true
			if c.Kind != "oauth" {
				t.Errorf("kind = %q, muốn \"oauth\"", c.Kind)
			}
			if c.Email != "thanhnhan727b@gmail.com" {
				t.Errorf("email = %q, muốn \"thanhnhan727b@gmail.com\"", c.Email)
			}
			if c.Tail != "" {
				t.Errorf("OAuth không có api-key nhưng tail = %q", c.Tail)
			}
		}
	}
	if !found {
		t.Fatalf("không trả credential OAuth: %s", env.Result.Body)
	}
}

// Route phải nằm trong danh sách đăng ký với host: CPA giữ bản đồ route riêng
// và trả 404 NO ROUTE cho path chưa khai báo, TRƯỚC khi dispatch case chạy.
// Q38 từng dính đúng lỗi này — endpoint có code mà không bao giờ gọi được.
func TestUpstreamKeysRouteIsRegistered(t *testing.T) {
	raw, errRegister := managementRegister()
	if errRegister != nil {
		t.Fatalf("register: %v", errRegister)
	}
	if !strings.Contains(string(raw), "/plugins/manager-key-pro/upstream/keys") {
		t.Fatal("route /upstream/keys chưa đăng ký — host sẽ trả 404 trước dispatch")
	}
	// Endpoint bí danh cũ phải biến mất hoàn toàn.
	if strings.Contains(string(raw), "/upstream/labels") {
		t.Fatal("route bí danh /upstream/labels vẫn còn đăng ký")
	}
}
