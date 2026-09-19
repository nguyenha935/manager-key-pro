// Package webshared giữ phần dùng chung của hai trang: lớp hàm JavaScript và
// khối CSS.
//
// Nó nằm riêng chứ không nằm trong gói tuyến quản trị vì luật bậc phụ thuộc:
// cổng người dùng ở bậc 3 và gói tuyến quản trị ở bậc 5, nên bậc 3 nhập bậc 5
// là phụ thuộc đi ngược. Lớp hàm này là tài sản tĩnh và chỉ cần bảng dịch mã
// lỗi ở bậc 0, nên nó thuộc về bậc 0.
package webshared

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

//go:embed shared.js
var template string

// css là khối CSS dùng chung, thay vào chỗ dành sẵn của mỗi trang.
//
// 348 trên 356 dòng CSS của trang quản trị và trên 373 dòng của trang người
// dùng từng giống hệt nhau, cùng thứ tự: mỗi lần sửa phải nhớ làm hai lần, và
// một lần quên là hai trang lệch nhau.
//
//go:embed shared.css
var css string

// CSS trả khối CSS dùng chung.
//
// Nó đi TRƯỚC luật riêng của từng trang, nên trang đè được luật chung mà không
// phải nâng bậc chọn.
func CSS() string { return css }

// errCodesPlaceholder là chỗ bảng dịch được thay vào.
//
// Nó gồm CẢ cặp ngoặc rỗng ngay sau khối chú thích, không chỉ khối chú thích.
// Nhờ vậy tệp gốc vẫn là JavaScript hợp lệ khi mở thẳng bằng trình duyệt, mà
// bản đã thay cũng hợp lệ.
const errCodesPlaceholder = "/*__ERRCODES__*/{}"

var (
	once sync.Once
	js   string
)

// JS trả lớp hàm dùng chung đã nhúng bảng dịch mã lỗi.
//
// Hai trang nhúng đúng chuỗi này, nên chúng không bao giờ lệch nhau về cách
// định dạng tiền, cách vẽ ô token, hay chữ hiển thị của một mã lỗi.
func JS() string {
	once.Do(func() {
		js = strings.Replace(template, errCodesPlaceholder, string(outcome.LabelsJSON()), 1)
	})
	return js
}
