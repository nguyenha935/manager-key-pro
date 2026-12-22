// Package dia hỏi hệ điều hành ổ đĩa còn bao nhiêu chỗ.
//
// Hai nơi cần: chụp bản sao lưu lớn, và chụp dữ liệu trước khi nâng lược đồ. Cả
// hai ghi một tệp cỡ bằng cơ sở dữ liệu lên đúng ổ dữ liệu đang chạy, và làm đầy
// ổ ấy thì chính bản thật ngừng ghi được.
package dia

import "path/filepath"

// đệm là phần luôn chừa lại cho bản thật: WAL, bảng mới, nhật ký.
const đệm = 1 << 30

// ĐủChỗ nói ổ chứa path còn nhận thêm được cần byte mà vẫn chừa phần đệm không.
// Trả kèm số byte còn trống để câu báo lỗi nói được con số.
func ĐủChỗ(path string, cần int64) (đủ bool, trống uint64, err error) {
	trống, err = cònTrống(filepath.Dir(path))
	if err != nil {
		return false, 0, err
	}
	return trống >= uint64(max(cần, 0))+đệm, trống, nil
}
