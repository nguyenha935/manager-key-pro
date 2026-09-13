package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Máy chủ dựng định danh của một credential khai trong tệp cấu hình bằng cách
// BĂM CHÍNH CREDENTIAL ĐÓ, nên plugin chỉ có thể gọi đúng tên ấy nếu băm đúng
// cùng dữ liệu vào. Mọi thứ trong tệp này chép lại bộ sinh định danh ổn định
// của máy chủ, kể cả bộ đếm va chạm. Đã đối chiếu với hệ thật: credential
// kiro.pix4k.com băm ra claude:apikey:fd74e9378020, đúng cái tên các hàng nhật
// ký đang mang cho lưu lượng đi qua nó.
//
// Giá trị api-key được đọc ĐÚNG để băm và không rời khỏi tiến trình: không lưu,
// không ghi nhật ký, không trả ra bất kỳ đầu ra nào. Chỉ định danh là được lưu.
//
// Lối còn lại là tự bịa định danh kiểu "config-claude-0", và đó là việc bản
// trước làm. Những tên ấy không khớp bất cứ thứ gì máy chủ nói ra, nên mọi ràng
// buộc dựng trên chúng đều lặng lẽ không trỏ tới đâu cả.

// authIDGenerator chép bộ sinh định danh ổn định của máy chủ, gồm cả bộ đếm va
// chạm: credential thứ hai băm ra cùng 12 ký tự hex nhận hậu tố "-1", cái thứ
// ba nhận "-2". THỨ TỰ QUAN TRỌNG, nên người gọi phải duyệt các khối cấu hình
// đúng thứ tự máy chủ duyệt.
type authIDGenerator struct {
	counters map[string]int
}

func newAuthIDGenerator() *authIDGenerator {
	return &authIDGenerator{counters: make(map[string]int)}
}

// next trả định danh đầy đủ ("kind:short") của một credential.
//
// Băm là sha256 trên kind rồi tới từng phần, mỗi phần đi trước bởi một byte
// 0x00 và đã cắt khoảng trắng hai đầu. Các byte 0x00 ngăn hai cách cắt khác
// nhau của cùng một chuỗi ký tự va vào nhau, nên chúng không phải trang trí.
func (g *authIDGenerator) next(kind string, parts ...string) string {
	hasher := sha256.New()
	hasher.Write([]byte(kind))
	for _, part := range parts {
		hasher.Write([]byte{0})
		hasher.Write([]byte(strings.TrimSpace(part)))
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	if len(digest) < 12 {
		digest = fmt.Sprintf("%012s", digest)
	}
	short := digest[:12]

	counterKey := kind + ":" + short
	index := g.counters[counterKey]
	g.counters[counterKey] = index + 1
	if index > 0 {
		short = fmt.Sprintf("%s-%d", short, index)
	}
	return kind + ":" + short
}

// cpaAuthID tính định danh của một credential ngoài bộ sinh, cho phép thử theo
// vectơ cố định và cho người gọi chỉ cần dạng không va chạm.
func cpaAuthID(kind string, parts ...string) string {
	return newAuthIDGenerator().next(kind, parts...)
}
