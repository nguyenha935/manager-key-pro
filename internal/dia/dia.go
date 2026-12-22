// Package dia hỏi hệ điều hành ổ đĩa còn bao nhiêu chỗ.
//
// Hai nơi cần: chụp bản sao lưu, và chụp dữ liệu trước khi nâng lược đồ. Cả hai
// ghi một tệp cỡ bằng cơ sở dữ liệu lên đúng ổ dữ liệu đang chạy, và làm đầy ổ ấy
// thì chính bản thật ngừng ghi được.
package dia

import (
	"fmt"
	"path/filepath"
)

// ĐủChỗ trả lỗi khi ổ chứa path không nhận thêm được cần byte mà vẫn chừa chỗ cho
// bản thật ghi tiếp (WAL, bảng mới, nhật ký).
func ĐủChỗ(path string, cần int64) error {
	trống, err := cònTrống(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("hỏi chỗ trống của ổ đĩa: %w", err)
	}
	if chừa := phầnChừa(cần); trống < uint64(cần)+chừa {
		return fmt.Errorf("ổ đĩa còn %d MB, tệp cần %d MB và phải chừa %d MB cho dữ liệu đang chạy",
			trống>>20, cần>>20, chừa>>20)
	}
	return nil
}

// phầnChừa bằng cỡ dữ liệu, trong khoảng 64 MB tới 1 GB. Một mức 1 GB cho mọi cỡ
// thì bản cài vài MB trên ổ nhỏ không sao lưu được lần nào.
func phầnChừa(cần int64) uint64 {
	return uint64(min(1<<30, max(64<<20, cần)))
}
