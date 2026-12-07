package systemone

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

func TestParseRequestKiemDungKhung(t *testing.T) {
	ok := `{"model":"jev-1.14","state":"x","questions":{"a":{"type":"noul","instructions":"?"}}}`
	if r, err := parseRequest([]byte(ok)); err != nil || r.model != "jev-1.14" {
		t.Fatalf("thân hợp lệ bị từ chối: %v", err)
	}
	// state là mảng phần nội dung (ảnh) cũng hợp lệ.
	if _, err := parseRequest([]byte(`{"model":"m","state":[{"type":"text","text":"x"}],"questions":{"a":{}}}`)); err != nil {
		t.Errorf("state dạng mảng bị từ chối: %v", err)
	}
	for name, body := range map[string]string{
		"không phải object":   `[1,2]`,
		"thiếu model":         `{"state":"x","questions":{"a":{}}}`,
		"model rỗng":          `{"model":"  ","state":"x","questions":{"a":{}}}`,
		"thiếu state":         `{"model":"m","questions":{"a":{}}}`,
		"state null":          `{"model":"m","state":null,"questions":{"a":{}}}`,
		"thiếu questions":     `{"model":"m","state":"x"}`,
		"questions rỗng":      `{"model":"m","state":"x","questions":{}}`,
		"questions dạng mảng": `{"model":"m","state":"x","questions":[{"type":"noul"}]}`,
	} {
		if _, err := parseRequest([]byte(body)); err == nil {
			t.Errorf("%s: phải bị từ chối", name)
		}
	}
}

// TestSanitizeBoPhanCuaNhaCungCap dùng đúng câu trả lời đo được trên OpenCode
// ngày 2026-11-23.
func TestSanitizeBoPhanCuaNhaCungCap(t *testing.T) {
	real := `{"model":"jev-1.13-free","answers":{"is_urgent":{"type":"noul","noul":0.96}},"usage":{"input_tokens":290,"output_tokens":23,"cost":0,"opencode":{"billing_source":"free","list_cost":0,"tokens":{"input":290,"output":23}}}}`
	clean, in, out, usage, answered := sanitize([]byte(real), "jev")
	if !answered || !usage || in != 290 || out != 23 {
		t.Fatalf("answered=%v usage=%v in=%d out=%d", answered, usage, in, out)
	}
	var got map[string]any
	if err := json.Unmarshal(clean, &got); err != nil {
		t.Fatal(err)
	}
	if got["model"] != "jev" {
		t.Errorf("model trả khách %v, muốn tên khách gọi", got["model"])
	}
	u, _ := got["usage"].(map[string]any)
	if _, ok := u["cost"]; ok {
		t.Error("usage.cost còn trong câu trả khách")
	}
	if _, ok := u["opencode"]; ok {
		t.Error("usage.opencode còn trong câu trả khách")
	}
	if u["input_tokens"] != float64(290) || u["output_tokens"] != float64(23) {
		t.Errorf("usage trả khách %v", u)
	}
	if a, _ := got["answers"].(map[string]any); a["is_urgent"] == nil {
		t.Errorf("answers bị mất: %s", clean)
	}
	if _, _, _, _, answered := sanitize([]byte(`{"model":"m","usage":{}}`), "m"); answered {
		t.Error("câu trả không có answers bị coi là trả lời")
	}
	if _, _, _, usage, answered := sanitize([]byte(`{"answers":{"a":1}}`), "m"); !answered || usage {
		t.Errorf("không usage: answered=%v usage=%v", answered, usage)
	}
}

// TestScrubGoDuongLink: câu 402 của OpenCode mang trang nạp tiền có mã tổ chức.
func TestScrubGoDuongLink(t *testing.T) {
	msg := errorMessage([]byte(`{"error":{"type":"invalid_request_error","message":"Insufficient balance. Top up at https://opencode.ai/console/org_ABC/billing?credits=1. OpenCode Go covers only requests to the OpenCode Go provider."}}`), 402)
	if strings.Contains(msg, "http") || strings.Contains(msg, "org_ABC") {
		t.Errorf("câu lỗi còn đường link: %q", msg)
	}
	if !strings.Contains(msg, "Insufficient balance") {
		t.Errorf("câu lỗi mất nội dung: %q", msg)
	}
	netMsg := scrub(`Post "http://10.0.0.5:8080/v1/decisions": dial tcp [::1]:8080: connect: connection refused`)
	if strings.Contains(netMsg, "10.0.0.5") || strings.Contains(netMsg, "::1") || strings.Contains(netMsg, "8080") {
		t.Errorf("câu lỗi mạng còn lộ IP/cổng nội bộ: %q", netMsg)
	}
	var svc Service
	badRes := svc.send(context.Background(), upstream{}, "http://10.0.0.5:8080/v1/\x7f", payload{}, "", "", decideRequest{})
	if strings.Contains(badRes.message, "10.0.0.5") || strings.Contains(badRes.message, "8080") {
		t.Errorf("send lỗi tạo request còn lộ URL/IP nội bộ: %q", badRes.message)
	}
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		r    callResult
		want verdict
	}{
		{callResult{status: 200, answered: true}, verdictOK},
		{callResult{status: 200}, verdictTransient},
		{callResult{status: 0}, verdictTransient},
		{callResult{status: 429}, verdictTransient},
		{callResult{status: 503}, verdictTransient},
		{callResult{status: 401}, verdictSource},
		{callResult{status: 402}, verdictSource},
		{callResult{status: 403}, verdictSource},
		{callResult{status: 404}, verdictModel},
		{callResult{status: 400}, verdictClient},
		{callResult{status: 422}, verdictClient},
	} {
		if got := classify(c.r); got != c.want {
			t.Errorf("HTTP %d answered=%v: %d, muốn %d", c.r.status, c.r.answered, got, c.want)
		}
	}
	if m := clientMessage(verdictSource, callResult{status: 402, message: "Top up org_ABC"}); strings.Contains(m, "org_ABC") {
		t.Errorf("lỗi của nguồn lộ câu của nhà cung cấp cho khách: %q", m)
	}
	if m := clientMessage(verdictClient, callResult{status: 400, message: "bad question type"}); m != "bad question type" {
		t.Errorf("lỗi của request phải trả nguyên lý do: %q", m)
	}
}

// TestNguonMuonKhoaBoTieuDeTheCho: khối OpenCode trên máy thật khai
// x-opencode-session: "$CPA-SESSION-ID", một biến CPA tự điền lúc gọi.
func TestNguonMuonKhoaBoTieuDeTheCho(t *testing.T) {
	s := &Service{}
	host := catalog.HostCredentials{ProxyURL: "http://proxy-chung:1", Credentials: []catalog.ConfigCredential{{
		ID: "openai-compatibility:OpenCode:abc", APIKey: "k", Headers: map[string]string{
			"User-Agent": "ua/1.0", "x-opencode-session": "$CPA-SESSION-ID",
		},
	}}}
	r := sourceRow{Source: Source{ID: "s", BaseURL: "https://x/", KeyFrom: "openai-compatibility:OpenCode:abc"}}
	u, why := s.upstreamOf(r, host, nil)
	if why != "" {
		t.Fatal(why)
	}
	if u.Route != nil || u.Candidates[0] != (callCandidate{"https://x/v1/systemone", KindSystemOne}) || u.APIKey != "k" || u.ProxyURL != "http://proxy-chung:1" {
		t.Errorf("nguồn dựng sai: %+v", u)
	}
	if u.Headers["User-Agent"] != "ua/1.0" {
		t.Errorf("mất tiêu đề thường: %v", u.Headers)
	}
	if _, ok := u.Headers["x-opencode-session"]; ok {
		t.Errorf("tiêu đề thế chỗ của CPA bị gửi nguyên văn: %v", u.Headers)
	}
	host.Credentials[0].Disabled = true
	if _, why := s.upstreamOf(r, host, nil); why == "" {
		t.Error("credential CPA đang tắt mà nguồn vẫn gọi được")
	}
	if _, why := s.upstreamOf(r, catalog.HostCredentials{}, nil); why == "" {
		t.Error("credential CPA không còn mà nguồn vẫn gọi được")
	}
	if code := errorCode(http.StatusPaymentRequired); code != "upstream_auth" {
		t.Errorf("402 ra mã %s", code)
	}
}

func TestModelCuaNguonBiDanhPhaiCoTen(t *testing.T) {
	base := SourceInput{Name: "N", BaseURL: "https://x"}
	in := base
	in.Models = []catalog.ConfigModel{{Name: "jev-1.13-free", Alias: "jev-1.13"}, {Name: "", Alias: ""}}
	if err := in.normalize(); err != nil || len(in.Models) != 1 || in.Models[0].Exposed() != "jev-1.13" {
		t.Errorf("hàng trống phải bị bỏ, bí danh giữ: %v %+v", err, in.Models)
	}
	in = base
	in.Models = []catalog.ConfigModel{{Name: "jev-1.13-free"}, {Name: " ", Alias: "jev-latest"}}
	if err := in.normalize(); err == nil || !strings.Contains(err.Error(), "jev-latest") {
		t.Errorf("bí danh không tên model phải bị từ chối: %v", err)
	}
	in = base
	in.Models = []catalog.ConfigModel{{Name: "a", Alias: "Jev"}, {Name: "jev"}}
	if err := in.normalize(); err == nil {
		t.Error("tên khách gọi trùng khác chữ hoa phải bị từ chối")
	}
}
