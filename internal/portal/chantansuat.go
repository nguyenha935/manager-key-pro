package portal

import (
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// settingPublicRPM là số lượt gọi một địa chỉ được phép trên hai tuyến công
// khai trong mỗi phút. 0 nghĩa là bỏ chặn.
const settingPublicRPM = "public_check_rpm"

// DefaultPublicRPM là trần mặc định cho một địa chỉ.
//
// 30 lượt một phút: một người dán key vào rồi bấm Kiểm tra lại vài lần không
// bao giờ tới gần con số ấy, còn một vòng lặp dò key thì chạm ngay.
const DefaultPublicRPM = 30

// settingPublicAuthRPM là trần cho ba tuyến xác thực công khai. 0 là bỏ chặn.
const settingPublicAuthRPM = "public_auth_rpm"

// DefaultPublicAuthRPM là trần mặc định cho nhóm xác thực.
//
// Thấp hơn nhóm kiểm key vì mỗi lượt ở đây đắt hơn NHIỀU: xác thực mật khẩu
// chạy Argon2id với m=64MiB. Không có trần thì bất kỳ ai cũng bắt được máy chủ
// cấp 64 MiB cho mỗi lượt thử, và đó là một đường làm cạn bộ nhớ chứ không chỉ
// là một đường dò mật khẩu.
//
// 10 lượt một phút: một người gõ sai mật khẩu vài lần không tới gần con số ấy,
// còn một vòng lặp dò tên hay dò mật khẩu thì chạm ngay.
const DefaultPublicAuthRPM = 10

// cửaSổChặn là bề rộng cửa sổ đếm, một phút.
const cửaSổChặn int64 = 60_000

// CHẶN TẦN SUẤT CHO HAI TUYẾN CÔNG KHAI.
//
// Vì sao cần, và vì sao cần TRƯỚC khi dựng thêm gì lên hai tuyến ấy:
//
//   - Đây là mặt công khai DUY NHẤT của cả hệ: /v1/key/check và /v1/key/logs
//     không đòi đăng nhập, chỉ cần một chuỗi key.
//   - keyCheck gọi plans.BuildView, và hàm ấy MỞ GIAO DỊCH GHI: nó làm mới chu
//     kỳ gói và đóng dấu trạng thái. Một tuyến công khai không đếm lượt mà mở
//     giao dịch ghi SQLite là một cái cửa ai cũng đẩy được.
//   - Không có dòng nào đếm lượt trong cả gói này trước bản này.
//
// Đếm trong bộ nhớ, không ghi cơ sở dữ liệu: mục đích là chặn một vòng lặp,
// và ghi một hàng cho mỗi lượt gọi bị chặn chính là thêm việc cho đúng cái
// đường đang bị đập. Mất số đếm khi khởi động lại là chấp nhận được.
type bộĐếmChặn struct {
	mu   sync.Mutex
	đếm  map[string]*ôĐếm
	quét int64
}

type ôĐếm struct {
	mốc int64
	số  int
}

// nhận trả về true khi lượt gọi này được đi tiếp.
func (b *bộĐếmChặn) nhận(khoá string, trần int, bâyGiờ int64) bool {
	if trần <= 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// Map dựng dưới khoá, không ở hàm khởi tạo: một Server dựng trực tiếp — như
	// trong phép kiểm — vẫn phải bị chặn. Bộ chặn mà tắt được bằng cách quên
	// một dòng khởi tạo là bộ chặn không đáng tin.
	if b.đếm == nil {
		b.đếm = map[string]*ôĐếm{}
	}

	// Dọn rác thưa thôi: một lần mỗi cửa sổ. Quét ở MỖI lượt gọi trên một map
	// lớn là tự tạo ra đúng loại chi phí mà bộ đếm này sinh ra để chặn.
	if bâyGiờ-b.quét > cửaSổChặn {
		for k, ô := range b.đếm {
			if bâyGiờ-ô.mốc > cửaSổChặn {
				delete(b.đếm, k)
			}
		}
		b.quét = bâyGiờ
	}

	ô := b.đếm[khoá]
	if ô == nil || bâyGiờ-ô.mốc > cửaSổChặn {
		b.đếm[khoá] = &ôĐếm{mốc: bâyGiờ, số: 1}
		return true
	}
	if ô.số >= trần {
		return false
	}
	ô.số++
	return true
}

// chặnCôngKhai bọc một tuyến kiểm key công khai bằng bộ đếm theo địa chỉ.
//
// Đếm theo ĐỊA CHỈ chứ không theo chuỗi key: một vòng lặp dò key đổi chuỗi key
// ở mỗi lượt, nên đếm theo key thì nó không bao giờ chạm trần.
func (s *Server) chặnCôngKhai(next http.HandlerFunc) http.HandlerFunc {
	return s.chặnNhóm("check", settingPublicRPM, DefaultPublicRPM,
		"quá nhiều lượt kiểm tra từ địa chỉ này, thử lại sau một phút", next)
}

// chặnXácThực bọc ba tuyến đăng nhập và đăng ký.
//
// XÔ ĐẾM RIÊNG, không dùng chung với nhóm kiểm key. Phép kiểm của nhóm kiểm key
// nói đúng rằng hai tuyến CÙNG LOẠI phải chung một cửa sổ, vì tách ra là cho
// phép gấp đôi. Nhưng đây là loại khác: dùng chung thì một người dán key kiểm
// tra vài chục lượt sẽ tự khoá luôn đường đăng nhập của chính mình, và trần
// của hai nhóm cũng khác nhau vì chi phí mỗi lượt khác nhau.
func (s *Server) chặnXácThực(next http.HandlerFunc) http.HandlerFunc {
	return s.chặnNhóm("auth", settingPublicAuthRPM, DefaultPublicAuthRPM,
		"quá nhiều lượt từ địa chỉ này, thử lại sau một phút", next)
}

// chặnNhóm đếm lượt theo cặp (nhóm, địa chỉ).
//
// Câu trả lời KHÔNG nói gì về tài khoản: nó đếm theo địa chỉ, nên nó giống hệt
// nhau dù tên có tồn tại hay không.
func (s *Server) chặnNhóm(nhóm, khoáCàiĐặt string, mặcĐịnh int,
	câu string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		trần := mặcĐịnh
		if raw := strings.TrimSpace(s.setting(khoáCàiĐặt, "")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
				trần = n
			}
		}
		if !s.chặn.nhận(nhóm+":"+s.clientIP(r), trần, store.Now()) {
			w.Header().Set("Retry-After", "60")
			writeErr(w, http.StatusTooManyRequests, câu)
			return
		}
		next(w, r)
	}
}
