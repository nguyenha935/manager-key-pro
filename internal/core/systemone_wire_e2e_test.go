package core

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// postRaw gửi thân tuỳ ý với tiêu đề tuỳ ý, như SDK chính chủ của TypeSafe.
func (h *systemoneHarness) postRaw(body []byte, headers map[string]string) *httptest.ResponseRecorder {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/systemone", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.svc.ServeHTTP(rec, req)
	return rec
}

func (h *systemoneHarness) nguồnOpenCode() systemone.Source {
	h.attachCredit(1_000_000_000)
	return h.addSource(systemone.SourceInput{Name: "OpenCode", KeyFrom: h.cpaCred,
		Models: []catalog.ConfigModel{{Name: "jev-1.13-free"}}})
}

// Thân SDK nén bằng zstd hoặc gzip tới tay nhà cung cấp là JSON đã giải, và
// được tính tiền như thân thường.
func TestSystemOneNhanThanNen(t *testing.T) {
	for _, enc := range []string{"zstd", "gzip"} {
		t.Run(enc, func(t *testing.T) {
			h := newSystemOneHarness(t)
			h.nguồnOpenCode()
			var body []byte
			if enc == "zstd" {
				zw, _ := zstd.NewWriter(nil)
				body = zw.EncodeAll([]byte(thânJev), nil)
				_ = zw.Close()
			} else {
				var buf bytes.Buffer
				gw := gzip.NewWriter(&buf)
				_, _ = gw.Write([]byte(thânJev))
				_ = gw.Close()
				body = buf.Bytes()
			}
			rec := h.postRaw(body, map[string]string{"Content-Encoding": enc})
			if rec.Code != 200 {
				t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
			}
			calls := h.up.gọi()
			if len(calls) != 1 || calls[0].Body["state"] == nil || calls[0].Headers.Get("Content-Encoding") != "" {
				t.Fatalf("nhà cung cấp nhận: %+v", calls)
			}
			id, kind, outcome, _, _, _ := h.lastRequest()
			if kind != "decide" || outcome != "ok" {
				t.Errorf("hàng request %s: %s %s", id, kind, outcome)
			}
			if s, ok := h.settlement(id, "served"); !ok || s.CostMicro != 290+2*23 {
				t.Errorf("dòng chốt: %+v", s)
			}
		})
	}
}

// Thân nén sai bị từ chối trước cổng nhận: không có hàng request, không gọi
// nhà cung cấp.
func TestSystemOneThanNenSaiKhongToiNhaCungCap(t *testing.T) {
	h := newSystemOneHarness(t)
	h.nguồnOpenCode()
	for enc, want := range map[string]int{"br": 415, "zstd": 400} {
		rec := h.postRaw([]byte(thânJev), map[string]string{"Content-Encoding": enc})
		if rec.Code != want {
			t.Errorf("%s: mã %d, thân %s", enc, rec.Code, rec.Body.String())
		}
	}
	var n int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM requests`).Scan(&n)
	if n != 0 || len(h.up.gọi()) != 0 {
		t.Errorf("thân sai vẫn đi tiếp: %d hàng request, %d lượt gọi", n, len(h.up.gọi()))
	}
}

// Thân multipart có ảnh đi tới nhà cung cấp vẫn là multipart, tên model đã
// đổi, ảnh giữ nguyên từng byte.
func TestSystemOneChuyenTiepMultipartCoAnh(t *testing.T) {
	h := newSystemOneHarness(t)
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		if c.Path != "/inference/systemone/v1/systemone" {
			return 404, `{}`
		}
		return 200, `{"model":"jev-1.13.0","answers":{"b":{"type":"noul","noul":0.9}},"usage":{"input_tokens":700,"output_tokens":1}}`
	}
	h.attachCredit(1_000_000_000)
	h.addSource(systemone.SourceInput{Name: "OpenCode", KeyFrom: h.cpaCred,
		Models: []catalog.ConfigModel{{Name: "jev-1.13-free", Alias: "jev-anh"}}})

	ảnh := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0, 0xff, 7}, 400)...)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hd := textproto.MIMEHeader{}
	hd.Set("Content-Disposition", `form-data; name="request"`)
	hd.Set("Content-Type", "application/json")
	pw, _ := mw.CreatePart(hd)
	_, _ = io.WriteString(pw, `{"model":"jev-anh","state":"photo","questions":{"b":{"type":"noul","instructions":"Có hình chữ nhật đỏ không?"}},"assets":{"photo":{"type":"image","part":"asset-0"}}}`)
	hd = textproto.MIMEHeader{}
	hd.Set("Content-Disposition", `form-data; name="asset-0"; filename="asset-0"`)
	hd.Set("Content-Type", "image/png")
	pw, _ = mw.CreatePart(hd)
	_, _ = pw.Write(ảnh)
	_ = mw.Close()

	rec := h.postRaw(buf.Bytes(), map[string]string{"Content-Type": mw.FormDataContentType()})
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	calls := h.up.gọi()
	if len(calls) != 1 {
		t.Fatalf("muốn 1 lượt gọi, có %d", len(calls))
	}
	mt, params, _ := mime.ParseMediaType(calls[0].Headers.Get("Content-Type"))
	if mt != "multipart/form-data" {
		t.Fatalf("kiểu thân nhà cung cấp nhận %q", calls[0].Headers.Get("Content-Type"))
	}
	mr := multipart.NewReader(bytes.NewReader(calls[0].Raw), params["boundary"])
	p, _ := mr.NextPart()
	var sent map[string]any
	if p.FormName() != "request" || json.NewDecoder(p).Decode(&sent) != nil || sent["model"] != "jev-1.13-free" {
		t.Fatalf("phần request nhà cung cấp nhận: %s %v", p.FormName(), sent)
	}
	p, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(p)
	if p.FormName() != "asset-0" || !bytes.Equal(got, ảnh) {
		t.Errorf("ảnh nhà cung cấp nhận: %s, %d byte (gửi %d)", p.FormName(), len(got), len(ảnh))
	}
	if out := rec.Body.String(); !strings.Contains(out, `"model":"jev-anh"`) {
		t.Errorf("câu trả khách: %s", out)
	}
}

// Tiêu đề bật tính năng của khách tới nhà cung cấp; tiêu đề lạ thì không. Mã
// request trả khách trùng hàng request.
func TestSystemOneChuyenTiepTieuDeVaTraMaRequest(t *testing.T) {
	h := newSystemOneHarness(t)
	h.nguồnOpenCode()
	rec := h.postRaw([]byte(thânJev), map[string]string{
		"TypeSafe-Danger-Zone-Images":       "true",
		"TypeSafe-Danger-Zone-Long-Context": "true",
		"X-Rieng-Cua-Khach":                 "bi-mat",
	})
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	c := h.up.gọi()[0]
	if c.Headers.Get("TypeSafe-Danger-Zone-Images") != "true" ||
		c.Headers.Get("TypeSafe-Danger-Zone-Long-Context") != "true" || c.Headers.Get("X-Rieng-Cua-Khach") != "" {
		t.Errorf("tiêu đề nhà cung cấp nhận: %v", c.Headers)
	}
	id, _, _, _, _, _ := h.lastRequest()
	if got := rec.Header().Get("X-TypeSafe-Request-Id"); got == "" || got != id {
		t.Errorf("X-TypeSafe-Request-Id = %q, hàng request %q", got, id)
	}
}
