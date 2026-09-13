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
			allowed, code, _, _ := CheckModel(Key{AllowedModels: tc.allowed}, tc.requested, tc.resolved)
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
	if allowed, _, _, _ := CheckModelServed("opus", "claude-opus-4-1", noEvidence); !allowed {
		t.Fatal("không có bằng chứng thì phải cho qua")
	}
	if allowed, _, _, _ := CheckModelServed("opus", "", nil); !allowed {
		t.Fatal("không có hàm tra cứu thì phải cho qua")
	}

	// Có bằng chứng, và chỉ tên đã giải nằm trong danh sách: vẫn cho qua.
	served := func(name string) (bool, bool) { return name == "claude-opus-4-1", true }
	if allowed, _, _, _ := CheckModelServed("opus", "claude-opus-4-1", served); !allowed {
		t.Fatal("một trong hai tên được phục vụ là đủ để cho qua")
	}

	// Có bằng chứng và không tên nào được phục vụ: chặn, đúng mã.
	allowed, code, _, _ := CheckModelServed("gpt-5", "gpt-5", served)
	if allowed {
		t.Fatal("model không được phục vụ phải bị chặn")
	}
	if code != outcome.CodeModelNotServed {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeModelNotServed)
	}
}

// TestCheckIPSuffixStar canh khớp IP theo hậu tố sao, và canh cả GIỚI HẠN đã
// biết: dải CIDR không được hỗ trợ, nên một mục viết theo CIDR chặn sạch chứ
// không mở rộng.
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
		{"CIDR KHÔNG được hỗ trợ, nên không khớp", []string{"10.0.0.0/8"}, "10.0.0.1", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowed, code, _, _ := CheckIP(Key{IPAllowlist: tc.list}, tc.ip)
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
		if allowed, _, _, _ := limiter.Check(key, start+int64(i)*1_000); !allowed {
			t.Fatalf("lượt %d phải được cho qua", i+1)
		}
	}

	// Lượt thứ tư: chặn, đúng mã, và Retry-After đúng bằng phần còn lại của
	// cửa sổ tính từ lượt CŨ NHẤT.
	allowed, code, _, retry := limiter.Check(key, start+10_000)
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
	if allowed, _, _, _ := limiter.Check(key, start+60_001); !allowed {
		t.Fatal("lượt đầu đã rời cửa sổ, phải có chỗ trống")
	}
	if allowed, _, _, _ := limiter.Check(key, start+60_002); allowed {
		t.Fatal("chỉ một lượt rời cửa sổ, lượt kế phải bị chặn")
	}

	// Qua hẳn một cửa sổ: sạch.
	for i := 0; i < 3; i++ {
		if allowed, _, _, _ := limiter.Check(key, start+200_000); !allowed {
			t.Fatalf("qua hẳn cửa sổ, lượt %d phải được cho qua", i+1)
		}
	}

	// Retry-After không bao giờ vượt bề rộng cửa sổ.
	_, _, _, retry = limiter.Check(key, start+200_000)
	if retry < 1 || retry > 60 {
		t.Fatalf("retryAfterSec = %d, phải nằm trong 1..60", retry)
	}
}

// TestRPMUnlimited canh rpm <= 0 là không giới hạn, mặc định của lược đồ.
func TestRPMUnlimited(t *testing.T) {
	limiter := NewRateLimiter()
	key := Key{ID: "key-khong-gioi-han", RPM: 0}
	for i := 0; i < 1000; i++ {
		if allowed, _, _, _ := limiter.Check(key, 1_700_000_000_000); !allowed {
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

	if allowed, _, _, _ := limiter.Check(first, now); !allowed {
		t.Fatal("lượt đầu của key-a phải qua")
	}
	if allowed, _, _, _ := limiter.Check(first, now); allowed {
		t.Fatal("lượt thứ hai của key-a phải bị chặn")
	}
	if allowed, _, _, _ := limiter.Check(second, now); !allowed {
		t.Fatal("key-b có hạn mức riêng, lượt đầu phải qua")
	}

	// Forget trả key về trạng thái chưa có lượt nào.
	limiter.Forget("key-a")
	if allowed, _, _, _ := limiter.Check(first, now); !allowed {
		t.Fatal("sau Forget, key-a phải được tính lại từ đầu")
	}
}

// TestCheckKeyAndUserStatus canh hai cổng trạng thái và mã của chúng.
func TestCheckKeyAndUserStatus(t *testing.T) {
	const now int64 = 1_700_000_000_000

	if allowed, _, _, _ := CheckKeyStatus(Key{Status: "active", ExpiresAt: KeyNeverExpires}, now); !allowed {
		t.Fatal("key đang hoạt động và không hết hạn phải qua")
	}
	if _, code, _, _ := CheckKeyStatus(Key{Status: "disabled", ExpiresAt: KeyNeverExpires}, now); code != outcome.CodeKeyDisabled {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeKeyDisabled)
	}
	if _, code, _, _ := CheckKeyStatus(Key{Status: "active", ExpiresAt: now - 1}, now); code != outcome.CodeKeyExpired {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeKeyExpired)
	}
	if allowed, _, _, _ := CheckKeyStatus(Key{Status: "active", ExpiresAt: now + 1}, now); !allowed {
		t.Fatal("key còn hạn phải qua")
	}
	if allowed, _, _, _ := CheckUserStatus("active"); !allowed {
		t.Fatal("tài khoản đang hoạt động phải qua")
	}
	if _, code, _, _ := CheckUserStatus("banned"); code != outcome.CodeUserBlocked {
		t.Fatalf("mã = %q, muốn %q", code, outcome.CodeUserBlocked)
	}
}
