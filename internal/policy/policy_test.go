package policy

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// TestCheckModelWildcard canh ba luật của danh sách model: rỗng cho tất cả,
// khớp nguyên văn, và hậu tố sao khớp theo tiền tố. Cũng canh vế "kiểm cả hai
// tên": một bí danh không được lách qua, và một danh sách viết theo bí danh
// không được chặn oan.
func TestCheckModelWildcard(t *testing.T) {
	cases := []struct {
		name      string
		allowed   []string
		requested string
		resolved  string
		want      bool
	}{
		{"danh sách rỗng cho tất cả", nil, "bất-kỳ-model", "", true},
		{"khớp nguyên văn", []string{"claude-sonnet-4"}, "claude-sonnet-4", "", true},
		{"hậu tố sao khớp tiền tố", []string{"claude-*"}, "claude-opus-4-1", "", true},
		{"hậu tố sao không khớp tiền tố khác", []string{"claude-*"}, "gpt-5", "", false},
		{"tên đã giải khớp thì cho qua", []string{"claude-opus-4-1"}, "opus", "claude-opus-4-1", true},
		{"tên client gửi khớp thì cho qua", []string{"opus"}, "opus", "claude-opus-4-1", true},
		{"không tên nào khớp thì chặn", []string{"gemini-*"}, "opus", "claude-opus-4-1", false},
		{"không phân biệt hoa thường", []string{"Claude-*"}, "claude-opus-4-1", "", true},
		{"sao một mình cho tất cả", []string{"*"}, "bất-kỳ-model", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v1 := CheckModel(Key{AllowedModels: tc.allowed}, tc.requested, tc.resolved)

			allowed, code := v1.Allowed, v1.Code
			if allowed != tc.want {
				t.Fatalf("allowed = %v, muốn %v", allowed, tc.want)
			}
			if !allowed && code != outcome.CodeModelNotAllowed {
				t.Fatalf("mã = %q, muốn %q", code, outcome.CodeModelNotAllowed)
			}
		})
	}
}

// TestCheckModelServedFailOpen canh quyết định quan trọng nhất của gói: chưa
// đọc được danh sách model của máy chủ thì CHO QUA. Đổi chiều nó là biến một
// lần đọc lỗi thành mất toàn bộ lưu lượng.
func TestCheckModelServedFailOpen(t *testing.T) {
	noEvidence := func(string) (bool, bool) { return false, false }
	if !CheckModelServed("opus", "claude-opus-4-1", noEvidence).Allowed {
		t.Fatal("không có bằng chứng thì phải cho qua")
	}
	if !CheckModelServed("opus", "", nil).Allowed {
		t.Fatal("không có hàm tra cứu thì phải cho qua")
	}

	// Có bằng chứng, và chỉ tên đã giải nằm trong danh sách: vẫn cho qua.
	served := func(name string) (bool, bool) { return name == "claude-opus-4-1", true }
	if !CheckModelServed("opus", "claude-opus-4-1", served).Allowed {
		t.Fatal("một trong hai tên được phục vụ là đủ để cho qua")
	}

	// Có bằng chứng và không tên nào được phục vụ: chặn, đúng mã.
	v2 := CheckModelServed("gpt-5", "gpt-5", served)

	allowed, code := v2.Allowed, v2.Code
	if allowed {
		t.Fatal("model không được phục vụ phải bị chặn")
	}
	if code != outcome.CodeModelNotServed {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeModelNotServed)
	}
}

// TestCheckIPSuffixStar canh cả ba dạng mục được chấp nhận.
//
// Dải CIDR trước đây KHÔNG khớp IP nào, tức một người vận hành viết đúng cú
// pháp chuẩn của ngành lại bị chặn sạch. Phép kiểm cũ canh chính giới hạn ấy;
// nay nó canh hành vi đúng.
func TestCheckIPSuffixStar(t *testing.T) {
	cases := []struct {
		name string
		list []string
		ip   string
		want bool
	}{
		{"danh sách rỗng cho tất cả", nil, "203.0.113.9", true},
		{"khớp nguyên văn", []string{"203.0.113.9"}, "203.0.113.9", true},
		{"hậu tố sao khớp tiền tố", []string{"192.168.*"}, "192.168.1.25", true},
		{"hậu tố sao không khớp mạng khác", []string{"192.168.*"}, "10.0.0.1", false},
		{"sao một mình cho tất cả", []string{"*"}, "203.0.113.9", true},
		{"IP rỗng bị chặn khi có danh sách", []string{"192.168.*"}, "", false},
		{"CIDR khớp IP trong dải", []string{"10.0.0.0/8"}, "10.0.0.1", true},
		{"CIDR không khớp IP ngoài dải", []string{"10.0.0.0/8"}, "192.168.1.1", false},
		{"CIDR hẹp khớp đúng phần của nó", []string{"192.168.1.0/24"}, "192.168.1.25", true},
		{"CIDR hẹp không khớp mạng cạnh", []string{"192.168.1.0/24"}, "192.168.2.25", false},
		{"CIDR viết sai không mở toang", []string{"10.0.0.0/99"}, "10.0.0.1", false},
		{"CIDR đứng cạnh mục khác vẫn khớp", []string{"203.0.113.9", "10.0.0.0/8"}, "10.1.2.3", true},
		{"CIDR IPv6", []string{"2001:db8::/32"}, "2001:db8::1", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v3 := CheckIP(Key{IPAllowlist: tc.list}, tc.ip)

			allowed, code := v3.Allowed, v3.Code
			if allowed != tc.want {
				t.Fatalf("allowed = %v, muốn %v", allowed, tc.want)
			}
			if !allowed && code != outcome.CodeIPNotAllowed {
				t.Fatalf("mã = %q, muốn %q", code, outcome.CodeIPNotAllowed)
			}
		})
	}
}

// TestRPMSlidingWindow canh cửa sổ TRƯỢT, không phải cửa sổ cố định: lượt cũ
// rời khỏi cửa sổ thì chỗ của nó được dùng lại ngay, chứ không phải chờ tới
// đầu phút sau.
func TestRPMSlidingWindow(t *testing.T) {
	limiter := NewRateLimiter()
	key := Key{ID: "key-rpm", RPM: 3}
	const start int64 = 1_700_000_000_000

	// Ba lượt đầu, cách nhau một giây: cho qua.
	for i := 0; i < 3; i++ {
		if !limiter.Check(key, start+int64(i)*1_000).Allowed {
			t.Fatalf("lượt %d phải được cho qua", i+1)
		}
	}

	// Lượt thứ tư: chặn, đúng mã, và Retry-After đúng bằng phần còn lại của
	// cửa sổ tính từ lượt CŨ NHẤT.
	v4 := limiter.Check(key, start+10_000)

	allowed, code, retry := v4.Allowed, v4.Code, v4.RetryAfter
	if allowed {
		t.Fatal("lượt thứ tư trong cùng cửa sổ phải bị chặn")
	}
	if code != outcome.CodeRateLimited {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeRateLimited)
	}
	if retry != 50 {
		t.Fatalf("retryAfterSec = %d, muốn 50", retry)
	}

	// Lượt bị chặn KHÔNG được ghi nhận: nếu nó bị đếm thì cửa sổ trôi theo
	// chính các lần thử lại và client tự khoá mình mãi mãi. Sau khi lượt đầu
	// rời cửa sổ, đúng MỘT chỗ trống ra.
	if !limiter.Check(key, start+60_001).Allowed {
		t.Fatal("lượt đầu đã rời cửa sổ, phải có chỗ trống")
	}
	if limiter.Check(key, start+60_002).Allowed {
		t.Fatal("chỉ một lượt rời cửa sổ, lượt kế phải bị chặn")
	}

	// Qua hẳn một cửa sổ: sạch.
	for i := 0; i < 3; i++ {
		if !limiter.Check(key, start+200_000).Allowed {
			t.Fatalf("qua hẳn cửa sổ, lượt %d phải được cho qua", i+1)
		}
	}

	// Retry-After không bao giờ vượt bề rộng cửa sổ.
	retry = limiter.Check(key, start+200_000).RetryAfter
	if retry < 1 || retry > 60 {
		t.Fatalf("retryAfterSec = %d, phải nằm trong 1..60", retry)
	}
}

// TestRPMUnlimited canh rpm <= 0 là không giới hạn, mặc định của lược đồ.
func TestRPMUnlimited(t *testing.T) {
	limiter := NewRateLimiter()
	key := Key{ID: "key-khong-gioi-han", RPM: 0}
	for i := 0; i < 1000; i++ {
		if !limiter.Check(key, 1_700_000_000_000).Allowed {
			t.Fatalf("rpm = 0 là không giới hạn, lượt %d bị chặn", i+1)
		}
	}
}

// TestRPMPerKey canh bộ đếm theo TỪNG key: lưu lượng của key này không ăn vào
// hạn mức của key kia.
func TestRPMPerKey(t *testing.T) {
	limiter := NewRateLimiter()
	const now int64 = 1_700_000_000_000
	first := Key{ID: "key-a", RPM: 1}
	second := Key{ID: "key-b", RPM: 1}

	if !limiter.Check(first, now).Allowed {
		t.Fatal("lượt đầu của key-a phải qua")
	}
	if limiter.Check(first, now).Allowed {
		t.Fatal("lượt thứ hai của key-a phải bị chặn")
	}
	if !limiter.Check(second, now).Allowed {
		t.Fatal("key-b có hạn mức riêng, lượt đầu phải qua")
	}

	// Forget trả key về trạng thái chưa có lượt nào.
	limiter.Forget("key-a")
	if !limiter.Check(first, now).Allowed {
		t.Fatal("sau Forget, key-a phải được tính lại từ đầu")
	}
}

// TestCheckKeyAndUserStatus canh hai cổng trạng thái và mã của chúng.
func TestCheckKeyAndUserStatus(t *testing.T) {
	const now int64 = 1_700_000_000_000

	if !CheckKeyStatus(Key{Status: "active", ExpiresAt: KeyNeverExpires}, now).Allowed {
		t.Fatal("key đang hoạt động và không hết hạn phải qua")
	}
	if code := CheckKeyStatus(Key{Status: "disabled", ExpiresAt: KeyNeverExpires}, now).Code; code != outcome.CodeKeyDisabled {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeKeyDisabled)
	}
	if code := CheckKeyStatus(Key{Status: "active", ExpiresAt: now - 1}, now).Code; code != outcome.CodeKeyExpired {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeKeyExpired)
	}
	if !CheckKeyStatus(Key{Status: "active", ExpiresAt: now + 1}, now).Allowed {
		t.Fatal("key còn hạn phải qua")
	}
	if !CheckUserStatus("active").Allowed {
		t.Fatal("tài khoản đang hoạt động phải qua")
	}
	if code := CheckUserStatus("banned").Code; code != outcome.CodeUserBlocked {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeUserBlocked)
	}
}

// TestMucSuyLuanVanLaModelAy: danh sách viết "gpt-5.5" nhận cả "gpt-5.5(high)", ở
// key, ở gói và ở phạm vi của dòng hạn mức (cùng một hàm). Danh sách viết đúng tên
// có mức thì chỉ nhận mức ấy.
func TestMucSuyLuanVanLaModelAy(t *testing.T) {
	for _, ca := range []struct {
		mục, gọi string
		muốn     bool
	}{
		{"gpt-5.5", "gpt-5.5(high)", true}, {"gpt-*", "gpt-5.5(high)", true},
		{"gpt-5.5(high)", "gpt-5.5(high)", true}, {"gpt-5.5(high)", "gpt-5.5(low)", false},
		{"gpt-5.5(high)", "gpt-5.5", false}, {"gpt-5.5", "gpt-6(high)", false},
	} {
		if got := CheckModel(Key{AllowedModels: []string{ca.mục}}, ca.gọi, "").Allowed; got != ca.muốn {
			t.Errorf("key cho %s, gọi %s: %v", ca.mục, ca.gọi, got)
		}
		if got := CheckPackageModel([]string{ca.mục}, ca.gọi, ca.gọi).Allowed; got != ca.muốn {
			t.Errorf("gói cho %s, gọi %s: %v", ca.mục, ca.gọi, got)
		}
	}
}
