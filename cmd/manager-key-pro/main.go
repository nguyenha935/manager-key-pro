// Manager Key Pro là plugin quản lý key, ví, gói và tính tiền theo token cho
// CLIProxyAPI.
//
// Tệp này chỉ nối dây. Cổng ABI mang cgo và không biết gì về nghiệp vụ; phần
// lõi mang nghiệp vụ và không biết gì về cgo. Chúng gặp nhau ở đây.
package main

import "C"

import (
	"log"
	"os"

	"github.com/nguyenha935/manager-key-pro/internal/core"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/plugin"
)

func init() {
	log.SetOutput(ngonngu.GhiNhậtKý{Ra: os.Stderr})
	h := core.New()
	// Callback về máy chủ phải tiêm từ đây: gói lõi không nhập cổng ABI cho
	// việc này để phép kiểm thử của nó không phải kéo theo cgo.
	h.App.HostAuths = core.HostAuths
	plugin.SetHandlers(h)
}

func main() {}
