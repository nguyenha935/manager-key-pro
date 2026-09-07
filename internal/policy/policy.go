// Package policy enforces the per-key restrictions declared in the keys table:
// allowed models/providers, IP allowlist and RPM. Gates run in
// request.intercept_before so a violation terminates the request with the
// documented error codes (design §9) instead of reaching an upstream.
package policy

import (
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Decision reports whether a request may proceed, and if not, the HTTP status
// and machine-readable error code to terminate with.
type Decision struct {
	Allowed       bool
	Status        int
	Code          string
	Message       string
	RetryAfterSec int
}

func allow() Decision { return Decision{Allowed: true} }

func deny(status int, code, msg string) Decision {
	return Decision{Allowed: false, Status: status, Code: code, Message: msg}
}

// CheckModel validates the requested model against the key allowlist. An empty
// allowlist permits every model. The requested alias and the resolved model are
// both checked so an alias cannot smuggle a blocked model.
func CheckModel(key store.Key, requestedModel, resolvedModel string) Decision {
	if len(key.AllowedModels) == 0 {
		return allow()
	}
	if matchList(key.AllowedModels, requestedModel) || matchList(key.AllowedModels, resolvedModel) {
		return allow()
	}
	return deny(403, "model_not_allowed",
		"model "+firstNonEmpty(requestedModel, resolvedModel)+" is not allowed for this key")
}

// CheckModelServed chặn model mà host KHÔNG phục vụ.
//
// Khác CheckModel: hàm đó thi hành quyết định của admin ("key này được dùng model
// nào"), hàm này thi hành trạng thái của hệ ("hệ có model đó không"). Hai chuyện
// khác nhau nên hai mã khác nhau — admin đọc mã là biết phải sửa danh sách của key
// hay phải bật model ở host.
//
// ── FAIL-OPEN, VÀ ĐÓ LÀ HƯỚNG ĐÚNG ──────────────────────────────────────────
//
// hasEvidence = false nghĩa là chưa đọc được danh sách model của host. Khi đó hàm
// CHO QUA. Lý do anh Hà chốt, và nó đúng: nếu model thật sự không khả dụng thì CHÍNH
// HOST từ chối — cổng này chỉ để đỡ một vòng đi ra ngoài, nó không phải nơi duy nhất
// biết. Đổi chiều thì một lần đọc loopback lỗi (host đang restart) thành mất TOÀN BỘ
// lưu lượng.
//
// KIỂM CẢ HAI TÊN, giống CheckModel: client gửi alias còn host phục vụ tên đã giải,
// nên chỉ cần MỘT trong hai nằm trong danh sách là cho qua. Chặt hơn thế là chặn oan
// mọi request đi bằng alias.
func CheckModelServed(requestedModel, resolvedModel string, served func(string) (bool, bool)) Decision {
	if served == nil {
		return allow()
	}
	okRequested, haveRequested := served(requestedModel)
	okResolved, haveResolved := served(resolvedModel)
	if !haveRequested && !haveResolved {
		return allow() // chưa có bằng chứng: không kết luận
	}
	if okRequested || okResolved {
		return allow()
	}
	return deny(404, "model_not_served",
		"model "+firstNonEmpty(requestedModel, resolvedModel)+" is not served by this host")
}

// CheckProvider từng ở đây và đã bị XOÁ, không phải để nguyên như một hàm "chưa
// dùng tới": tầng này không bao giờ biết provider (CPA chọn credential sau
// intercept_before) nên nó luôn được gọi với chuỗi rỗng và luôn cho qua. Một cổng
// mang tên đúng, trả Decision đúng hình dạng, và không chặn được gì là thứ khó
// phát hiện nhất. Nơi thi hành thật là scheduler.HandlePick.

// CheckIP validates the client IP against the allowlist. Empty allowlist
// permits all. CIDR is not supported in v1 — exact match or wildcard suffix.
func CheckIP(key store.Key, ip string) Decision {
	if len(key.IPAllowlist) == 0 {
		return allow()
	}
	if ip != "" && matchList(key.IPAllowlist, ip) {
		return allow()
	}
	return deny(403, "ip_not_allowed", "client IP is not allowed for this key")
}

// matchList reports whether value matches any entry. Entries may end with "*"
// for prefix matching (e.g. "192.168.*", "claude-*").
func matchList(list []string, value string) bool {
	if value == "" {
		return false
	}
	value = strings.ToLower(strings.TrimSpace(value))
	for _, entry := range list {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if strings.HasSuffix(entry, "*") {
			if strings.HasPrefix(value, strings.TrimSuffix(entry, "*")) {
				return true
			}
			continue
		}
		if entry == value {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// ---- RPM limiter: in-memory sliding window per key ----

type rpmBucket struct {
	mu    sync.Mutex
	seen  map[string][]int64
	limit int
}

var rpm = &rpmBucket{seen: make(map[string][]int64)}

// CheckRPM allows at most key.RPM requests per sliding minute. When the limit
// is exceeded it reports 429 with a Retry-After hint. rpm <= 0 means unlimited.
func CheckRPM(key store.Key) Decision {
	if key.RPM <= 0 {
		return allow()
	}
	now := time.Now().UnixMilli()
	windowStart := now - 60_000

	rpm.mu.Lock()
	defer rpm.mu.Unlock()
	hits := rpm.seen[key.ID]
	kept := hits[:0]
	for _, ts := range hits {
		if ts >= windowStart {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= key.RPM {
		rpm.seen[key.ID] = kept
		// Retry when the oldest hit leaves the window. Round up so the caller does
		// not retry a few milliseconds early, but cap at the window length: the
		// previous "+1" made a request that had just arrived report 61s, which is
		// longer than the window it is waiting on.
		retry := 1
		if earliest := kept[0]; earliest > windowStart {
			waitMs := earliest + 60_000 - now
			retry = int((waitMs + 999) / 1000)
			if retry < 1 {
				retry = 1
			}
			if retry > 60 {
				retry = 60
			}
		}
		return Decision{Allowed: false, Status: 429, Code: "rate_limit_exceeded",
			Message: "RPM limit exceeded for this key", RetryAfterSec: retry}
	}
	kept = append(kept, now)
	rpm.seen[key.ID] = kept
	return allow()
}

// CheckUserStatus blocks keys whose owner is not in good standing (design §9:
// 403 user_disabled for pending/disabled/banned).
func CheckUserStatus(user store.User) Decision {
	switch user.Status {
	case "active":
		return allow()
	case "pending":
		return deny(403, "user_disabled", "account is awaiting approval")
	case "disabled":
		return deny(403, "user_disabled", "account is disabled")
	case "banned":
		return deny(403, "user_disabled", "account is banned")
	default:
		return deny(403, "user_disabled", "account status is "+user.Status)
	}
}
