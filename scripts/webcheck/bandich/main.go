// Lệnh bandich dựng phần JavaScript của mọi bản dịch hai trang nhúng sẵn, để run.sh bắt trình
// thông dịch đọc nó: các bản ấy chỉ có lúc chạy, nên một bản dịch làm hỏng cú pháp không lộ
// ra ở tệp nguồn.
package main

import (
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
)

func main() {
	đọc := func(tên string) string {
		b, err := os.ReadFile(tên)
		if err != nil {
			log.Fatal(err)
		}
		return string(b)
	}
	khối := regexp.MustCompile(`(?s)<script>(.*?)</script>`)
	chung := đọc("internal/webshared/shared.js")
	for tên, tệp := range map[string]string{"admin": "internal/web/admin.html", "portal": "internal/portal/portal.html"} {
		trang := strings.Replace(đọc(tệp), "/*__SHARED__*/", chung, 1)
		trang = strings.Replace(trang, "/*__ERRCODES__*/{}", "{}", 1)
		for _, ngữ := range ngonngu.ThứTiếng[1:] {
			var mã []string
			for _, m := range khối.FindAllStringSubmatch(ngonngu.Trang(ngữ, trang), -1) {
				mã = append(mã, m[1])
			}
			if err := os.WriteFile(filepath.Join(os.Args[1], tên+"."+ngữ+".js"), []byte(strings.Join(mã, "\n;\n")), 0o600); err != nil {
				log.Fatal(err)
			}
		}
	}
}
