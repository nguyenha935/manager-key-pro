// Package policy thi hành các ràng buộc khai trên từng key: model được dùng,
// dải IP được gọi, số lượt mỗi phút, và trạng thái của chính key lẫn chủ key.
//
// Mọi cổng ở đây chạy TRƯỚC khi request đi ra ngoài, nên một lần từ chối không
// tốn lượt gọi nào tới nhà cung cấp. Mỗi cổng trả về đúng một mã trong
// internal/outcome, và đó là mã sẽ được ghi vào hàng request: màn hình đọc
// thẳng cột đã lưu, không nơi nào suy diễn lại lý do từ chối.
//
// Gói này KHÔNG đọc cơ sở dữ liệu. Nó nhận sẵn một Key đã giải mã và trả lời
// bằng dữ liệu trên tay. Bản trước để cổng tự truy vấn, nên một cổng chạy hai
// lần trên cùng một request là hai lần đọc đĩa, và không kiểm thử được nếu
// không dựng cả một tệp dữ liệu.
package policy

import (
	"net"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Key là phần của hàng keys mà các cổng cần. Các danh sách ở đây đã được giải
// từ cột JSON trong bảng, nên gói này không biết gì về hình dạng lưu trữ.
type Key struct {
	ID string
	// Status lấy nguyên văn cột keys.status. Không có ràng buộc CHECK trong
	// lược đồ, nên giá trị lạ phải được xử lý ở đây chứ không được coi là
	// không thể xảy ra.
	Status string
	// ExpiresAt là mili giây Unix. -1 nghĩa là không hết hạn.
	ExpiresAt     int64
	AllowedModels []string
	IPAllowlist   []string
	RPM           int
}

// KeyNeverExpires là giá trị quy ước của cột keys.expires_at cho key vĩnh viễn.
const KeyNeverExpires = -1

// nowMillis tách ra để phép kiểm đóng băng được thời gian.
var nowMillis = func() int64 { return time.Now().UnixMilli() }

// CheckKeyStatus chặn key không còn ở trạng thái phục vụ được.
//
// Hai lý do tách thành hai mã: key bị khoá là quyết định của người vận hành,
// key hết hạn là thời gian trôi qua. Chủ key đọc mã là biết phải xin mở lại
// hay phải gia hạn, không phải đoán.
func CheckKeyStatus(key Key, now int64) Verdict {
	// HẾT HẠN XÉT TRƯỚC BỊ TẮT, và thứ tự này là một quyết định.
	//
	// Cổng vào đóng dấu status = 'expired' ngay khi thấy key quá hạn. Xét trạng
	// thái trước thì chính cái dấu ấy biến câu trả lời từ "hết hạn" thành "bị
	// khoá", tức chủ key đọc mã xong đi xin mở lại trong khi thứ họ cần là gia
	// hạn. Bản trước có hai đoạn canh ở hai nơi với hai thứ tự ngược nhau, nên
	// mã báo phụ thuộc đường nào chạy trước.
	status := strings.TrimSpace(key.Status)
	if status == "expired" ||
		(key.ExpiresAt != KeyNeverExpires && key.ExpiresAt > 0 && now >= key.ExpiresAt) {
		return Block(outcome.CodeKeyExpired, "key này đã hết hạn", 403)
	}
	if status != "active" {
		return Block(outcome.CodeKeyDisabled, "key này đang bị khoá", 403)
	}
	return Pass()
}

// CheckUserStatus chặn request của tài khoản không còn ở trạng thái tốt.
//
// Mọi trạng thái khác "active" đều dùng chung một mã: người gọi là chủ key,
// không phải người vận hành, và phân biệt "chờ duyệt" với "bị cấm" trong câu
// trả lời API là nói ra chuyện của tài khoản cho bất kỳ ai cầm key.
func CheckUserStatus(status string) Verdict {
	if strings.TrimSpace(status) == "active" {
		return Pass()
	}
	return Block(outcome.CodeUserBlocked, "tài khoản chủ key đang không dùng được", 403)
}

// CheckModel đối chiếu model được yêu cầu với danh sách của key.
//
// DANH SÁCH RỖNG CHO TẤT CẢ. Đây là mặc định của một key vừa tạo, và đổi nó
// thành "không cho gì" sẽ chặn mọi key đang chạy ngay lần nâng cấp.
//
// KIỂM CẢ HAI TÊN. Client gửi một tên (có thể là bí danh), máy chủ phục vụ tên
// đã giải. Chỉ kiểm tên client gửi thì một bí danh lách được model bị cấm; chỉ
// kiểm tên đã giải thì mọi danh sách viết theo bí danh đều chặn oan.
func CheckModel(key Key, requestedModel, resolvedModel string) Verdict {
	if len(key.AllowedModels) == 0 {
		return Pass()
	}
	if matchModel(key.AllowedModels, requestedModel) || matchModel(key.AllowedModels, resolvedModel) {
		return Pass()
	}
	return Block(outcome.CodeModelNotAllowed,
		"model "+firstNonEmpty(requestedModel, resolvedModel)+" không nằm trong danh sách của key", 403)
}

// CheckPackageModel là gate model của LỚP GÓI.
//
// Tách khỏi CheckModel vì hai danh sách khác nhau và hai mã khác nhau: cái kia
// là của key, cái này là của gói đang trả tiền cho lượt gọi. Dùng chung
// matchList nên hai gate không bao giờ hiểu một mẫu tên theo hai kiểu.
//
// Danh sách rỗng cho TẤT CẢ, đúng như gate của key: rỗng nghĩa gói không có ý
// kiến về model, và lớp key xử tiếp.
func CheckPackageModel(allowed []string, requestedModel, resolvedModel string) Verdict {
	if len(allowed) == 0 {
		return Pass()
	}
	if matchModel(allowed, requestedModel) || matchModel(allowed, resolvedModel) {
		return Pass()
	}
	return Block(outcome.CodePackageModelNotAllowed,
		"model "+firstNonEmpty(requestedModel, resolvedModel)+" không nằm trong danh sách của gói", 403)
}

// AllowedModels lọc một DANH SÁCH model theo danh sách của key.
//
// Tách khỏi CheckModel vì hai câu hỏi khác nhau: hàm kia trả lời "model này có
// được phép không" cho một request đang tới, hàm này trả lời "key này được thấy
// những model nào" cho cổng liệt kê. Dùng chung matchList nên hai câu trả lời
// không bao giờ lệch nhau.
//
// Danh sách rỗng cho TẤT CẢ, đúng như CheckModel: đó là mặc định của một key
// vừa tạo, và đổi nó thành "không thấy gì" sẽ làm mọi key đang chạy mất sạch
// danh mục ngay lần nâng cấp.
func AllowedModels(key Key, models []string) []string {
	if len(key.AllowedModels) == 0 {
		return models
	}
	out := make([]string, 0, len(models))
	for _, model := range models {
		if matchList(key.AllowedModels, model) {
			out = append(out, model)
		}
	}
	return out
}

// CheckModelServed chặn model mà máy chủ KHÔNG phục vụ.
//
// Khác CheckModel: hàm kia thi hành quyết định của người vận hành ("key này
// được dùng model nào"), hàm này thi hành trạng thái của hệ ("hệ có model đó
// không"). Hai chuyện khác nhau nên hai mã khác nhau, và người vận hành đọc mã
// là biết phải sửa danh sách của key hay phải bật model ở máy chủ.
//
// FAIL-OPEN, CÓ CHỦ ĐÍCH. served trả (cóPhụcVụ, cóBằngChứng). Không có bằng
// chứng nghĩa là chưa đọc được danh sách model của máy chủ, và khi đó hàm CHO
// QUA. Lý do: nếu model thật sự không phục vụ được thì CHÍNH MÁY CHỦ từ chối
// một nhịp sau đó. Cổng này chỉ để đỡ một vòng đi ra ngoài, nó không phải nơi
// duy nhất biết. Đổi chiều thì một lần đọc danh mục lỗi (máy chủ đang khởi
// động lại) thành mất TOÀN BỘ lưu lượng, đổi một phiền toái nhỏ lấy một sự cố.
//
// Kiểm cả hai tên vì cùng lý do như CheckModel: chỉ cần MỘT trong hai nằm
// trong danh sách phục vụ là cho qua.
func CheckModelServed(requestedModel, resolvedModel string, served func(string) (bool, bool)) Verdict {
	if served == nil {
		return Pass()
	}
	okRequested, haveRequested := served(requestedModel)
	okResolved, haveResolved := served(resolvedModel)
	if !haveRequested && !haveResolved {
		return Pass() // chưa có bằng chứng: không kết luận
	}
	if okRequested || okResolved {
		return Pass()
	}
	return Block(outcome.CodeModelNotServed,
		"máy chủ không phục vụ model "+firstNonEmpty(requestedModel, resolvedModel), 404)
}

// CheckIP đối chiếu IP của client với danh sách của key.
//
// Ba dạng mục được chấp nhận: nguyên văn ("203.0.113.7"), hậu tố sao
// ("192.168.*"), và dải CIDR ("10.0.0.0/8"). Dạng CIDR trước đây KHÔNG khớp IP
// nào, tức một người vận hành viết đúng cú pháp chuẩn của ngành lại bị chặn
// sạch.
//
// IP RỖNG THÌ CHẶN, và đó là chiều an toàn có chủ đích: plugin không nhìn thấy
// địa chỉ kết nối trực tiếp (máy chủ không gửi xuống), nên nó chỉ biết những gì
// tiêu đề nói. Không tin được tiêu đề thì không có bằng chứng, và không có bằng
// chứng thì một danh sách cho phép phải chặn chứ không được mở.
func CheckIP(key Key, ip string) Verdict {
	if len(key.IPAllowlist) == 0 {
		return Pass()
	}
	if ip != "" && ipListed(key.IPAllowlist, ip) {
		return Pass()
	}
	return Block(outcome.CodeIPNotAllowed, "địa chỉ IP này không được phép dùng key", 403)
}

// ipListed khớp một IP với danh sách, hiểu cả ba dạng mục.
func ipListed(list []string, ip string) bool {
	addr := net.ParseIP(strings.TrimSpace(ip))
	for _, raw := range list {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			if addr == nil {
				continue
			}
			if _, network, err := net.ParseCIDR(item); err == nil && network.Contains(addr) {
				return true
			}
			continue
		}
		if matchList([]string{item}, ip) {
			return true
		}
	}
	return false
}

// matchModel là matchList cho tên model: "gpt-5.5(high)" khớp mục viết đúng tên ấy,
// và khớp cả mục "gpt-5.5" vì đó vẫn là model ấy, chỉ khác mức suy luận.
//
// Phạm vi model của dòng hạn mức cũng đi qua đây, nên lượt gọi kèm mức vẫn trừ vào
// đúng dòng của model gốc.
func matchModel(list []string, model string) bool {
	if matchList(list, model) {
		return true
	}
	base, _, ok := tokens.SplitLevel(strings.TrimSpace(model))
	return ok && matchList(list, base)
}

// matchList cho biết value khớp mục nào trong list. Mục kết thúc bằng "*" khớp
// theo tiền tố ("192.168.*", "claude-*"). So sánh không phân biệt hoa thường.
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

// ---------------------------------------------------- giới hạn lượt mỗi phút

// windowMillis là bề rộng cửa sổ trượt. Cùng con số dùng cho cả phép đếm lẫn
// mức chặn trên của Retry-After, nên hai chỗ không thể lệch nhau.
const windowMillis int64 = 60_000

// RateLimiter đếm lượt gọi trong một cửa sổ trượt 60 giây, theo từng key.
//
// HAI GIỚI HẠN PHẢI NÓI RA, vì chúng quyết định nơi dùng được bộ đếm này:
//
//  1. Bộ đếm nằm trong bộ nhớ tiến trình. Khởi động lại là mất sạch, nên ngay
//     sau khi khởi động mọi key đều được một phút đầy lượt.
//  2. Không dùng được cho nhiều tiến trình. Hai bản chạy song song sẽ cho qua
//     gấp đôi hạn mức vì mỗi bản chỉ thấy phần lưu lượng của mình.
//
// Chấp nhận được ở đây vì RPM là chặn lạm dụng, không phải chặn tiền: phần
// tiền đi qua ví và hạn mức, hai thứ nằm trong cơ sở dữ liệu. Ngày nào cần
// chạy nhiều tiến trình thì bộ đếm này phải chuyển sang kho dùng chung, và chỗ
// phải sửa là đúng một hàm dưới đây.
type RateLimiter struct {
	mu   sync.Mutex
	hits map[string][]int64
	// lastSweep là lần cuối bản đồ được dọn. Xem sweepLocked.
	lastSweep int64
}

// NewRateLimiter tạo một bộ đếm rỗng.
func NewRateLimiter() *RateLimiter {
	return &RateLimiter{hits: make(map[string][]int64)}
}

// defaultLimiter là bộ đếm dùng chung cho cả tiến trình. Hàm CheckRPM ở mức gói
// chạy trên nó; phép thử dựng bộ đếm riêng để không lẫn lượt với nhau.
var defaultLimiter = NewRateLimiter()

// CheckRPM chạy trên bộ đếm dùng chung của tiến trình.
func CheckRPM(key Key) Verdict {
	return defaultLimiter.Check(key, nowMillis())
}

// Check cho qua tối đa key.RPM lượt trong 60 giây trượt. rpm <= 0 là KHÔNG
// GIỚI HẠN, và đó là mặc định của lược đồ.
//
// Lượt được ghi nhận chỉ khi cho qua. Đếm cả lượt bị chặn sẽ đẩy cửa sổ trôi
// theo chính các lần thử lại, nên một client thử lại liên tục sẽ tự khoá mình
// mãi mãi dù đã ngừng gửi request thật.
func (l *RateLimiter) Check(key Key, nowMillis int64) Verdict {
	if key.RPM <= 0 {
		return Pass()
	}
	windowStart := nowMillis - windowMillis

	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(windowStart, nowMillis)

	// Lọc tại chỗ: chỉ giữ các lượt còn nằm trong cửa sổ.
	hits := l.hits[key.ID]
	kept := hits[:0]
	for _, ts := range hits {
		if ts >= windowStart {
			kept = append(kept, ts)
		}
	}

	if len(kept) >= key.RPM {
		l.hits[key.ID] = kept
		// Thử lại khi lượt CŨ NHẤT rời khỏi cửa sổ. Làm tròn lên để người gọi
		// không thử lại sớm vài mili giây, và chặn trên đúng bằng bề rộng cửa
		// sổ: bản trước cộng thêm 1 giây nên một lượt vừa tới lại báo 61 giây,
		// dài hơn chính cửa sổ nó đang chờ.
		retry := 1
		if earliest := kept[0]; earliest > windowStart {
			waitMillis := earliest + windowMillis - nowMillis
			retry = int((waitMillis + 999) / 1000)
			if retry < 1 {
				retry = 1
			}
			if retry > int(windowMillis/1000) {
				retry = int(windowMillis / 1000)
			}
		}
		v := Block(outcome.CodeRateLimited, "key này đã vượt số lượt mỗi phút", 429)
		v.RetryAfter = retry
		return v
	}

	kept = append(kept, nowMillis)
	l.hits[key.ID] = kept
	return Pass()
}

// RPM CỦA GÓI. Một key mang nhiều gói, mỗi gói có thể khai số lượt mỗi phút
// riêng, nên bộ đếm của gói mang mã của nhóm gói chứ không của key.
//
// Hai bước tách nhau vì cổng gói hỏi MỌI nhóm để chọn một: hỏi kèm ghi nhận
// sẽ đếm một lượt vào cả những nhóm không được chọn. Cổng gói hỏi bằng
// PackageRPMRoom, rồi chỉ nhóm thật sự nhận lượt được ghi bằng NotePackageRPM.
// Khe giữa hai bước có thể cho lọt vài lượt khi nhiều lượt cùng tới; chấp nhận
// được vì RPM là chặn lạm dụng, không phải chặn tiền.

// PackageRPMRoom báo nhóm gói còn lượt trong phút trượt hay không, không ghi gì.
func PackageRPMRoom(groupID string, rpm int) bool {
	return defaultLimiter.room(packageRPMKey(groupID), rpm, nowMillis())
}

// NotePackageRPM ghi một lượt cho nhóm gói vừa nhận lượt.
func NotePackageRPM(groupID string, rpm int) {
	if rpm <= 0 {
		return
	}
	defaultLimiter.note(packageRPMKey(groupID), nowMillis())
}

func packageRPMKey(groupID string) string { return "goi:" + groupID }

func (l *RateLimiter) room(id string, rpm int, nowMillis int64) bool {
	if rpm <= 0 {
		return true
	}
	windowStart := nowMillis - windowMillis
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, ts := range l.hits[id] {
		if ts >= windowStart {
			n++
		}
	}
	return n < rpm
}

func (l *RateLimiter) note(id string, nowMillis int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(nowMillis-windowMillis, nowMillis)
	l.hits[id] = append(l.hits[id], nowMillis)
}

// sweepLocked bỏ các key không còn lượt nào trong cửa sổ, tối đa một lần mỗi
// cửa sổ. Phải gọi khi đã giữ khoá.
//
// Có phép dọn này vì bản trước không có: mỗi key từng gọi để lại một mục trong
// bản đồ và không gì xoá nó, nên bộ nhớ tiến trình lớn dần theo TỔNG SỐ key đã
// từng gọi, kể cả key đã xoá từ lâu. Sau khi dọn, bản đồ chỉ còn các key thật
// sự hoạt động trong phút vừa rồi.
func (l *RateLimiter) sweepLocked(windowStart, nowMillis int64) {
	if nowMillis-l.lastSweep < windowMillis {
		return
	}
	l.lastSweep = nowMillis
	for id, hits := range l.hits {
		if len(hits) == 0 || hits[len(hits)-1] < windowStart {
			delete(l.hits, id)
		}
	}
}

// Forget xoá dấu vết của một key khỏi bộ đếm. Gọi khi xoá hoặc khoá key, để
// hạn mức không còn bị giữ bởi lưu lượng của một key đã chết.
func (l *RateLimiter) Forget(keyID string) {
	l.mu.Lock()
	delete(l.hits, keyID)
	l.mu.Unlock()
}

// Forget xoá dấu vết của một key khỏi bộ đếm dùng chung.
func Forget(keyID string) { defaultLimiter.Forget(keyID) }
