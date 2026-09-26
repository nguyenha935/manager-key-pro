// Package webshared giữ phần dùng chung của hai trang: lớp hàm JavaScript và
// khối CSS.
//
// Nó nằm riêng chứ không nằm trong gói tuyến quản trị vì luật bậc phụ thuộc:
// cổng người dùng ở bậc 3 và gói tuyến quản trị ở bậc 5, nên bậc 3 nhập bậc 5
// là phụ thuộc đi ngược. Lớp hàm này là tài sản tĩnh, nên nó thuộc về bậc 0.
//
// Bảng dịch mã lỗi KHÔNG nhúng ở đây: mỗi trang tự nhúng nó vào chỗ riêng
// (ERROR_CODES của trang quản trị, ERR_LABELS của trang người dùng). Bản cũ
// nhúng thêm một bản sao vào lớp hàm này cho một hàm vẽ huy hiệu không trang
// nào gọi, và hàm ấy chỉ biết hai kết quả.
package webshared

import _ "embed"

//go:embed shared.js
var js string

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

// JS trả lớp hàm dùng chung.
//
// Hai trang nhúng đúng chuỗi này, nên chúng không bao giờ lệch nhau về cách
// định dạng tiền hay cách vẽ ô token.
func JS() string { return js }
