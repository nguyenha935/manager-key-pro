package upstreamhttp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// kháchBỏ là lúc khách trên máy thật thôi chờ, đo ngày 2026-12-22.
const kháchBỏ = 9700 * time.Millisecond

// máyH2 là một nhà cung cấp HTTP/2 đứng sau một trạm chuyển TCP. Gọi nuốt() thì mọi đường nối
// đã mở im bặt mà không đóng, như khi NAT quên phiên; đường mở sau đó vẫn chạy.
func máyH2(t *testing.T, xử http.HandlerFunc) (c *http.Client, địaChỉ string, nuốt func()) {
	t.Helper()
	srv := httptest.NewUnstartedServer(xử)
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.CloseClientConnections)
	đíchURL, _ := url.Parse(srv.URL)
	trạm, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = trạm.Close() })
	var đời atomic.Int64
	go func() {
		for {
			khách, err := trạm.Accept()
			if err != nil {
				return
			}
			máy, err := net.Dial("tcp", đíchURL.Host)
			if err != nil {
				_ = khách.Close()
				return
			}
			sinh := đời.Load()
			chuyển := func(tới, từ net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := từ.Read(buf)
					if n > 0 && đời.Load() == sinh {
						_, _ = tới.Write(buf[:n])
					}
					if err != nil {
						return
					}
				}
			}
			go chuyển(máy, khách)
			go chuyển(khách, máy)
		}
	}()
	c = new(Clients).For("")
	gốc := x509.NewCertPool()
	gốc.AddCert(srv.Certificate())
	c.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: gốc}
	return c, "https://" + trạm.Addr().String(), func() { đời.Add(1) }
}

func gọi(c *http.Client, địaChỉ string, hạn time.Duration) (string, error) {
	ctx, huỷ := context.WithTimeout(context.Background(), hạn)
	defer huỷ()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, địaChỉ, strings.NewReader("{}"))
	if err != nil {
		return "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	return resp.Proto + " " + string(b), err
}

// TestDuongNoiChetKhongGiuKhach: đường nối HTTP/2 chết mà không đóng thì lượt đang chờ biết
// trước khi khách bỏ đi, và lượt sau đi đường mới. Trước đây mọi lượt sau đều treo.
func TestDuongNoiChetKhongGiuKhach(t *testing.T) {
	t.Parallel()
	c, địaChỉ, nuốt := máyH2(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	if got, err := gọi(c, địaChỉ, kháchBỏ); err != nil || got != "HTTP/2.0 ok" {
		t.Fatalf("tiền đề sai: %q %v", got, err)
	}
	nuốt()
	lúc := time.Now()
	_, err := gọi(c, địaChỉ, kháchBỏ)
	if mất := time.Since(lúc); err == nil || mất > kháchBỏ-time.Second {
		t.Errorf("lượt trên đường chết kết thúc sau %s (%v), muốn lỗi trước khi khách bỏ đi một giây", mất, err)
	}
	for i := range 3 {
		if got, err := gọi(c, địaChỉ, kháchBỏ); err != nil {
			t.Fatalf("lượt %d sau đó vẫn treo: %q %v", i+1, got, err)
		}
	}
}

// TestTraLoiChamKhongBiCat: nhà cung cấp im lặng lâu hơn mọi hạn hỏi thăm mà vẫn sống thì
// câu trả lời tới nguyên vẹn.
func TestTraLoiChamKhongBiCat(t *testing.T) {
	t.Parallel()
	c, địaChỉ, _ := máyH2(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(pingAfter + pingWait + 2*time.Second)
		_, _ = w.Write([]byte("chậm mà đủ"))
	})
	if got, err := gọi(c, địaChỉ, 30*time.Second); err != nil || got != "HTTP/2.0 chậm mà đủ" {
		t.Errorf("nhận %q %v", got, err)
	}
}

// TestKhoaKhongTheoChuyenHuong: nhà cung cấp chuyển hướng sang máy khác thì khoá ở lại, và lỗi
// nói rõ vì sao. Chuyển hướng trong cùng máy chủ vẫn đi được.
func TestKhoaKhongTheoChuyenHuong(t *testing.T) {
	var lộ atomic.Int64
	lạ := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { lộ.Add(1) }))
	defer lạ.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ra-ngoai":
			http.Redirect(w, r, lạ.URL+"/nhan", http.StatusTemporaryRedirect)
		case "/trong-nha":
			http.Redirect(w, r, "/dich", http.StatusTemporaryRedirect)
		default:
			_, _ = w.Write([]byte(r.Header.Get("X-Goog-Api-Key")))
		}
	}))
	defer srv.Close()
	thử := func(đường string) (string, error) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+đường, strings.NewReader("nội dung của khách"))
		req.Header.Set("X-Goog-Api-Key", "khoa-thu")
		resp, err := new(Clients).For().Do(req)
		if err != nil {
			return "", err
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return string(b), nil
	}
	if _, err := thử("/ra-ngoai"); err == nil || !strings.Contains(err.Error(), "chuyển hướng sang máy khác") {
		t.Errorf("lỗi không nói vì sao: %v", err)
	}
	if n := lộ.Load(); n != 0 {
		t.Errorf("máy lạ nhận %d lượt gọi kèm khoá", n)
	}
	if got, err := thử("/trong-nha"); err != nil || got != "khoa-thu" {
		t.Errorf("chuyển hướng trong cùng máy chủ: %q %v", got, err)
	}
}

// TestProxyDungThuTu: proxy riêng thắng proxy chung, cùng proxy dùng chung kết nối, proxy hỏng
// thì gọi thẳng.
func TestProxyDungThuTu(t *testing.T) {
	var c Clients
	req := httptest.NewRequest(http.MethodGet, "https://nha-cung-cap.test/v1", nil)
	qua := func(proxies ...string) string {
		tr := c.For(proxies...).Transport.(*http.Transport)
		if tr.Proxy == nil {
			return ""
		}
		u, err := tr.Proxy(req)
		if err != nil {
			t.Fatal(err)
		}
		return u.Host
	}
	if got := qua(" http://rieng:1 ", "http://chung:2"); got != "rieng:1" {
		t.Errorf("proxy riêng: %q", got)
	}
	if got := qua("", "http://chung:2"); got != "chung:2" {
		t.Errorf("proxy chung: %q", got)
	}
	if got := qua("khong-phai-dia-chi"); got != "" {
		t.Errorf("proxy hỏng: %q, muốn gọi thẳng", got)
	}
	if c.For("", "http://chung:2").Transport != c.For("http://chung:2").Transport {
		t.Error("cùng một proxy mà dựng hai bộ kết nối")
	}
}
