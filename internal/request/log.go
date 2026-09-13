package request

import "log"

// logf gom mọi dòng nhật ký của gói này về một chỗ, kèm tiền tố chung.
//
// Tuyệt đối không in nội dung request, thân phản hồi, hay bất cứ giá trị cấu
// hình nào ở đây: nhật ký đi thẳng vào journal của hệ, và journal thì lưu trên
// đĩa.
func logf(format string, args ...any) {
	log.Printf("[mkp] "+format, args...)
}
