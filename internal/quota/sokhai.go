package quota

import (
	"strconv"
	"strings"
)

// SốKhai là một con số NHÀ CUNG CẤP khai, đọc từ JSON của họ.
//
// VÌ SAO KHÔNG DÙNG *float64. Số đo ngày 2026-09-18: credits.balance của codex
// trả về chuỗi "0" chứ không phải số, và vì trường ấy khai là *float64,
// json.Unmarshal vỡ CẢ phản hồi và plugin mất luôn khối rate_limit vốn đọc
// được hoàn hảo. Hai credential đã thất bại 34.780 lần vì đúng một dấu ngoặc
// kép. Một trường phụ không được quyền làm vỡ bản đọc chính.
//
// Nên SốKhai nhận số, nhận chuỗi số, nhận null, và KHÔNG BAO GIỜ trả lỗi. Đọc
// không ra thì Có là false, tức "nhà cung cấp không khai" - đúng luật TRỐNG
// KHÁC SỐ KHÔNG của cả gói này, và khác hẳn với việc khai số không.
type SốKhai struct {
	Có  bool
	Giá float64
}

// UnmarshalJSON không bao giờ trả lỗi. Đó là cả điểm của kiểu này.
func (n *SốKhai) UnmarshalJSON(raw []byte) error {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	// Chuỗi số: bóc ngoặc kép rồi đọc. Chuỗi rỗng là không khai.
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = strings.TrimSpace(s[1 : len(s)-1])
		if s == "" {
			return nil
		}
	}
	// true và false không phải số, và cũng không phải lỗi: chỉ là không khai.
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	n.Có, n.Giá = true, v
	return nil
}

// ConTrỏ trả về dạng *float64 cho những chỗ còn nhận con trỏ.
func (n SốKhai) ConTrỏ() *float64 {
	if !n.Có {
		return nil
	}
	v := n.Giá
	return &v
}
