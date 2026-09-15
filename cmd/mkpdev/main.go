// mkpdev: máy chủ tạm để soi giao diện bằng trình duyệt, trên BẢN SAO dữ liệu.
//
// Vì sao cần: `internal/web/admin.html` và `internal/portal/portal.html` là mã
// nguồn thật, được nhúng vào thư viện. Không có cách nào xem chúng vẽ ra gì mà
// không dựng một máy chủ. Trước đây harness này sống trong `/tmp` và mất theo
// một lần mất điện, nên nay nó nằm trong kho mã.
//
// Bốn luật an toàn, giống tinh thần của scripts/shadow:
//   - Từ chối mọi đường dẫn dưới /root/cliproxyapi, tức bản thật.
//   - Chỉ nghe 127.0.0.1, không bao giờ nghe ra ngoài.
//   - Bỏ qua khoá quản trị, nên CHỈ được nghe loopback.
//   - Không có vòng đồng bộ giá, không gọi ra mạng, không đụng credential.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// hostResponse là khuôn máy chủ CPA trả về cho lời gọi HTTP của plugin. Ở đây
// mkpdev đóng vai máy chủ, nên nó tự mở gói ấy ra rồi viết lại thành phản hồi
// HTTP thật cho trình duyệt.
type hostResponse struct {
	StatusCode int                 `json:"StatusCode"`
	Headers    map[string][]string `json:"Headers"`
	Body       []byte              `json:"Body"`
}

const (
	adminAddr  = "127.0.0.1:18317"
	portalAddr = "127.0.0.1:18788"
)

func main() {
	dbPath := flag.String("db", "", "bản sao cơ sở dữ liệu, KHÔNG phải bản thật")
	flag.Parse()
	if *dbPath == "" || strings.HasPrefix(*dbPath, "/root/cliproxyapi") {
		fmt.Fprintln(os.Stderr, "từ chối chạy: -db phải là một BẢN SAO, không phải"+
			" đường dẫn dưới /root/cliproxyapi")
		os.Exit(1)
	}
	db, err := store.Open(*dbPath)
	if err != nil {
		log.Fatal(err)
	}
	if st, errRatio := request.MeasureRatios(db); errRatio != nil {
		log.Printf("đo tỷ lệ: %v", errRatio)
	} else {
		fmt.Printf("tỷ lệ: vào %.3f, ra %.3f, %d model riêng, %d định dạng riêng\n",
			st.Global.Input, st.Global.Output, len(st.ByModel), len(st.ByFormat))
	}
	// Bí mật cố định: chỉ dùng để ký phiên của chính mkpdev trên loopback.
	secret := []byte("mkpdev-secret-0123456789abcdef01")
	app := &api.App{DB: db, Secret: secret, StartedAt: store.Now()}
	if _, err := portal.StartWith(db, portal.Config{Listen: portalAddr, Secret: secret}); err != nil {
		log.Fatal(err)
	}
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/plugins/manager-key-pro") {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		raw, err := app.Dispatch(r.Method, r.URL.RequestURI(), body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var env api.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !env.OK {
			http.Error(w, env.Error.Message, http.StatusInternalServerError)
			return
		}
		var hr hostResponse
		if err := json.Unmarshal(env.Result, &hr); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for k, vs := range hr.Headers {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(hr.StatusCode)
		_, _ = w.Write(hr.Body)
	})
	fmt.Printf("mkpdev: quản trị %s, cổng người dùng %s\n", adminAddr, portalAddr)
	log.Fatal(http.ListenAndServe(adminAddr, nil))
}
