package scrub

import (
	"strings"
	"testing"
)

func TestScrubErrorKhuURLIPVaKhoa(t *testing.T) {
	cases := []struct {
		ten       string
		in        string
		wantSub   []string
		forbidSub []string
		wantExact string
	}{
		{
			ten:       "URL http và IPv4:port trong dial tcp",
			in:        `Post "http://10.0.0.5:8080/rerank": dial tcp 10.0.0.5:8080: connect: connection refused`,
			wantSub:   []string{`Post "<nguồn>":`, `dial tcp <máy chủ>: connect`},
			forbidSub: []string{"10.0.0.5", "8080", "http://"},
		},
		{
			ten:       "URL ws/wss",
			in:        `websocket dial wss://internal.proxy.local:8443/ws/live?key=abc failed`,
			wantSub:   []string{"<nguồn>", "failed"},
			forbidSub: []string{"wss://", "internal.proxy.local", "8443", "key=abc"},
		},
		{
			ten:       "URL cuối câu giữ dấu chấm",
			in:        `Insufficient balance. Top up at https://opencode.ai/console/org_ABC/billing?credits=1. OpenCode Go only.`,
			wantSub:   []string{"Insufficient balance.", "<nguồn>.", "OpenCode Go only."},
			forbidSub: []string{"http", "org_ABC"},
		},
		{
			ten:       "IPv6 có ngoặc kèm cổng",
			in:        `dial tcp [::1]:8080: i/o timeout`,
			wantExact: `dial tcp <máy chủ>: i/o timeout`,
		},
		{
			ten:       "IPv6 trần rút gọn và đầy đủ",
			in:        `dial tcp 2001:db8::1: connect failed, backup 2001:0db8:85a3:0000:0000:8a2e:0370:7334 and ::1`,
			wantSub:   []string{"dial tcp <máy chủ>: connect failed", "backup <máy chủ> and <máy chủ>"},
			forbidSub: []string{"2001:db8", "85a3", "::1"},
		},
		{
			ten:       "không ăn nhầm giờ HH:MM:SS hay chỉ số mảng hay namespace",
			in:        `request failed at 03:44:51 on [0] (std::vector) at [03:44:51]`,
			wantExact: `request failed at 03:44:51 on [0] (std::vector) at [03:44:51]`,
		},
		{
			ten:       "khử Bearer token và API key",
			in:        `Authorization: Bearer secret_tok_999; invalid key sk-proj-1234567890abcdef1234 and AIzaSyDummyKey1234567890abcd and pa-1234567890abcdef12 and jina_1234567890abcdef1234`,
			wantSub:   []string{"Bearer <khoá>", "<khoá>"},
			forbidSub: []string{"secret_tok_999", "sk-proj-", "AIzaSy", "pa-123456", "jina_1234"},
		},
		{
			ten:       "gộp xuống dòng và cắt ngắn 300 rune",
			in:        "dòng một\ndòng hai\r\n" + strings.Repeat("ă", 320),
			wantSub:   []string{"dòng một dòng hai ", "…"},
			forbidSub: []string{"\n", "\r"},
		},
	}
	for _, c := range cases {
		got := ScrubError(c.in)
		if c.wantExact != "" && got != c.wantExact {
			t.Errorf("%s: got %q, want %q", c.ten, got, c.wantExact)
		}
		for _, sub := range c.wantSub {
			if !strings.Contains(got, sub) {
				t.Errorf("%s: thiếu %q trong %q", c.ten, sub, got)
			}
		}
		for _, bad := range c.forbidSub {
			if strings.Contains(got, bad) {
				t.Errorf("%s: còn lộ %q trong %q", c.ten, bad, got)
			}
		}
		if len([]rune(got)) > maxErrorRunes+1 {
			t.Errorf("%s: độ dài %d vượt trần", c.ten, len([]rune(got)))
		}
	}
}

func TestShowAdminURL(t *testing.T) {
	if got := ShowAdminURL("https://user:matkhau@relay.example:8443/v1"); strings.Contains(got, "matkhau") || !strings.Contains(got, "user@relay.example:8443/v1") {
		t.Errorf("ShowAdminURL phải ẩn mật khẩu nhưng giữ host: %q", got)
	}
	if got := ShowAdminURL("https://api.voyageai.com/v1"); got != "https://api.voyageai.com/v1" {
		t.Errorf("URL không mật khẩu phải giữ nguyên: %q", got)
	}
}

func TestClientMessage(t *testing.T) {
	for _, ca := range []struct {
		lỗiKhách bool
		mã       int
		câu      string
		muốn     string
	}{
		{true, 400, "bad question type", "bad question type"},
		{false, 402, "Top up org_ABC", "nhà cung cấp trả HTTP 402"},
		{false, 0, "dial tcp: lookup may-chu.example", "không gọi được nhà cung cấp"},
		{false, 200, "phản hồi không phải JSON", "nhà cung cấp trả lời không đúng khuôn"},
		{true, 422, "", "nhà cung cấp trả HTTP 422"},
	} {
		if got := ClientMessage(ca.lỗiKhách, ca.mã, ca.câu); got != ca.muốn {
			t.Errorf("%+v ra %q", ca, got)
		}
	}
}
