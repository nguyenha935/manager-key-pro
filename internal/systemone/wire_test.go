package systemone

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
	"runtime"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return buf.Bytes()
}

func zstded(t *testing.T, b []byte, opts ...zstd.EOption) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil, opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = enc.Close() }()
	return enc.EncodeAll(b, nil)
}

func readWith(t *testing.T, body []byte, enc ...string) ([]byte, *wireError) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/v1/systemone", bytes.NewReader(body))
	for _, e := range enc {
		r.Header.Add("Content-Encoding", e)
	}
	body, xong, werr := readBody(httptest.NewRecorder(), r)
	xong()
	return body, werr
}

func TestDocThanNen(t *testing.T) {
	js := []byte(`{"model":"jev-latest","state":"x","questions":{"a":{"type":"noul"}}}`)
	// Thân lớn với cửa sổ 2 MiB, như libzstd mức mặc định chọn cho thân trên
	// 256 KiB: thân 20 MiB vẫn được nhận.
	lớn := bytes.Repeat([]byte(`{"x":"thân lớn"}`), (20<<20)/18)
	if got, werr := readWith(t, zstded(t, lớn, zstd.WithWindowSize(2<<20)), "zstd"); werr != nil || !bytes.Equal(got, lớn) {
		t.Errorf("thân lớn: lỗi %v, %d byte", werr, len(got))
	}
	for name, tc := range map[string]struct {
		body []byte
		enc  []string
	}{
		"không nén":         {js, nil},
		"identity":          {js, []string{"identity"}},
		"gzip":              {gzipped(t, js), []string{"gzip"}},
		"x-gzip chữ hoa":    {gzipped(t, js), []string{"X-GZIP"}},
		"zstd":              {zstded(t, js), []string{"zstd"}},
		"zstd kèm identity": {zstded(t, js), []string{"identity, zstd"}},
	} {
		got, werr := readWith(t, tc.body, tc.enc...)
		if werr != nil || !bytes.Equal(got, js) {
			t.Errorf("%s: lỗi %v, thân %q", name, werr, got)
		}
	}
}

func TestThanNenSaiTraDungMa(t *testing.T) {
	js := []byte(`{"model":"m"}`)
	big := bytes.Repeat([]byte("a"), maxRequestBytes+1)
	for name, tc := range map[string]struct {
		body   []byte
		enc    []string
		status int
	}{
		"br":                    {js, []string{"br"}, 415},
		"hai lớp một dòng":      {js, []string{"gzip, zstd"}, 415},
		"hai lớp hai dòng":      {js, []string{"gzip", "zstd"}, 415},
		"gzip hỏng":             {[]byte("không phải gzip"), []string{"gzip"}, 400},
		"zstd hỏng":             {[]byte("không phải zstd"), []string{"zstd"}, 400},
		"gzip giải ra quá trần": {gzipped(t, big), []string{"gzip"}, 413},
		"zstd giải ra quá trần": {zstded(t, big), []string{"zstd"}, 413},
		"thân thô quá trần":     {big, nil, 413},
		// Thân 9 MiB nén một khung một đoạn: cửa sổ bằng cỡ khung, vượt 8 MiB.
		"zstd một đoạn cửa sổ quá 8 MiB": {zstded(t, bytes.Repeat([]byte("b"), 9<<20),
			zstd.WithWindowSize(16<<20), zstd.WithSingleSegment(true)), []string{"zstd"}, 400},
		"zstd cửa sổ 16 MiB": {zstded(t, bytes.Repeat([]byte("b"), 9<<20),
			zstd.WithWindowSize(16<<20), zstd.WithSingleSegment(false)), []string{"zstd"}, 400},
	} {
		_, werr := readWith(t, tc.body, tc.enc...)
		if werr == nil || werr.status != tc.status {
			t.Errorf("%s: muốn %d, có %+v", name, tc.status, werr)
		}
	}
}

// buildMultipart dựng thân y như SDK chính chủ: phần request rồi từng ảnh.
func buildMultipart(t *testing.T, js string, images map[string][]byte, order []string) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="request"`)
	h.Set("Content-Type", "application/json")
	pw, _ := mw.CreatePart(h)
	_, _ = io.WriteString(pw, js)
	for _, name := range order {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="`+name+`"; filename="`+name+`"`)
		h.Set("Content-Type", "image/png")
		pw, _ := mw.CreatePart(h)
		_, _ = pw.Write(images[name])
	}
	_ = mw.Close()
	return mw.FormDataContentType(), buf.Bytes()
}

func TestTachVaDungLaiMultipart(t *testing.T) {
	js := `{"model":"jev-latest","state":"photo","questions":{"b":{"type":"box","instructions":"x"}},"assets":{"photo":{"type":"image","part":"asset-0"},"logo":{"type":"image","part":"asset-1"}}}`
	images := map[string][]byte{"asset-0": []byte("\x89PNG anh mot \x00\xff"), "asset-1": []byte("\x89PNG anh hai")}
	ct, body := buildMultipart(t, js, images, []string{"asset-0", "asset-1"})

	got, parts, multi, werr := splitMultipart(ct, body)
	if werr != nil || !multi || string(got) != js || len(parts) != 2 {
		t.Fatalf("tách: lỗi %v multi=%v json=%s phần=%d", werr, multi, got, len(parts))
	}
	req, err := parseRequest(got)
	if err != nil {
		t.Fatal(err)
	}
	req.multipart, req.parts = true, parts
	p, err := requestBody(req, "jev-1.14.0")
	if err != nil {
		t.Fatal(err)
	}
	mt, params, _ := mime.ParseMediaType(p.contentType)
	if mt != "multipart/form-data" {
		t.Fatalf("kiểu thân gửi đi %q", p.contentType)
	}
	mr := multipart.NewReader(bytes.NewReader(p.body), params["boundary"])
	first, _ := mr.NextPart()
	var sent map[string]json.RawMessage
	if first.FormName() != "request" || json.NewDecoder(first).Decode(&sent) != nil ||
		string(sent["model"]) != `"jev-1.14.0"` || sent["assets"] == nil {
		t.Fatalf("phần request gửi đi: %s %v", first.FormName(), sent)
	}
	for _, want := range []string{"asset-0", "asset-1"} {
		p, err := mr.NextPart()
		if err != nil {
			t.Fatalf("thiếu phần %s: %v", want, err)
		}
		data, _ := io.ReadAll(p)
		if p.FormName() != want || p.Header.Get("Content-Type") != "image/png" || !bytes.Equal(data, images[want]) {
			t.Errorf("phần %s gửi đi: tên %s kiểu %s %d byte", want, p.FormName(), p.Header.Get("Content-Type"), len(data))
		}
	}
	if _, err := mr.NextPart(); err != io.EOF {
		t.Errorf("thừa phần: %v", err)
	}
}

func TestMultipartSaiKhuon(t *testing.T) {
	ct, body := buildMultipart(t, `{}`, nil, nil)
	if js, _, multi, werr := splitMultipart("application/json", []byte(`{"a":1}`)); werr != nil || multi || string(js) != `{"a":1}` {
		t.Errorf("thân JSON phải đi nguyên: %s %v %v", js, multi, werr)
	}
	if _, _, _, werr := splitMultipart("multipart/form-data", body); werr == nil || werr.status != 400 {
		t.Errorf("thiếu boundary: %+v", werr)
	}
	if _, _, _, werr := splitMultipart(ct, []byte("rác")); werr == nil {
		t.Error("thân multipart hỏng phải bị từ chối")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	pw, _ := mw.CreateFormFile("asset-0", "asset-0")
	_, _ = pw.Write([]byte("png"))
	_ = mw.Close()
	if _, _, _, werr := splitMultipart(mw.FormDataContentType(), buf.Bytes()); werr == nil || werr.status != 400 {
		t.Errorf("phần đầu không tên request: %+v", werr)
	}
}

func TestTieuDeBatTinhNang(t *testing.T) {
	h := http.Header{}
	h.Set("TypeSafe-Danger-Zone-Images", "TRUE")
	h.Set("TypeSafe-Danger-Zone-Long-Context", "false")
	h.Set("TypeSafe-Danger-Zone-Khac", "true")
	got := optionalHeaders(h)
	if len(got) != 1 || got["TypeSafe-Danger-Zone-Images"] != "true" {
		t.Errorf("tiêu đề chuyển tiếp: %v", got)
	}
}

// Bom nén: 512 MiB số không nén còn vài trăm KB. Phép đọc phải dừng ở trần,
// không giải hết vào bộ nhớ rồi mới từ chối.
func TestBomNenKhongGiaiHet(t *testing.T) {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zero := make([]byte, 1<<20)
	for i := 0; i < 512; i++ {
		_, _ = zw.Write(zero)
	}
	_ = zw.Close()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, werr := readWith(t, buf.Bytes(), "gzip")
	runtime.ReadMemStats(&after)
	if werr == nil || werr.status != 413 {
		t.Fatalf("muốn 413, có %+v", werr)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 4*maxRequestBytes {
		t.Errorf("đọc bom nén cấp phát %d MiB, trần %d MiB", got>>20, maxRequestBytes>>20)
	}
}
