package systemone

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// THÂN REQUEST CỦA KHÁCH, theo đúng hợp đồng của API chính chủ TypeSafe
// (docs.typesafe.ai/api/errors.md mục Compression, images.md, openapi.json; tra
// ngày 2026-11-24), để khách đổi TYPESAFE_BASE_URL sang plugin mà không phải
// đổi gì khác:
//
//   - Content-Encoding gzip, x-gzip hoặc zstd, đúng một lớp, cửa sổ zstd tối đa
//     8 MiB. Trần thân áp cho cả thân nén lẫn thân đã giải. Kiểu khác hoặc hai
//     lớp: 415. Thân nén hỏng: 400. SDK chính chủ nén mọi thân từ 1.024 byte
//     bằng zstd (Node có zstdCompress, Python 3.14 hoặc gói phụ zstd) và KHÔNG
//     lùi về thân không nén khi gặp lỗi.
//   - multipart/form-data: phần đầu tên request là JSON, các phần sau là ảnh,
//     asset trỏ tới ảnh bằng "part". SDK gửi mọi ảnh theo kiểu này, không có
//     ngưỡng. Thân đi tiếp nhà cung cấp vẫn là multipart, vì đổi ảnh sang
//     base64 làm thân to thêm một phần ba và vượt trần 32 MiB của chính
//     TypeSafe ở những thân multipart hợp lệ.
//   - Hai tiêu đề bật tính năng TypeSafe-Danger-Zone-Images (ảnh, câu box) và
//     TypeSafe-Danger-Zone-Long-Context (ngữ cảnh 262k). SDK không tự đặt; khách
//     đặt thì plugin chuyển tiếp.

// zstdMaxWindow là cửa sổ zstd lớn nhất được nhận, như TypeSafe.
const zstdMaxWindow = 8 << 20

// dangerZoneHeaders là các tiêu đề bật tính năng của TypeSafe. Giá trị duy
// nhất OpenAPI nhận là "true".
var dangerZoneHeaders = []string{"TypeSafe-Danger-Zone-Images", "TypeSafe-Danger-Zone-Long-Context"}

// wireError là lỗi đọc thân khách, mang sẵn mã HTTP trả khách.
type wireError struct {
	status  int
	code    string
	message string
}

func (e *wireError) Error() string { return e.message }

func badBody(format string, args ...any) *wireError {
	return &wireError{http.StatusBadRequest, "invalid_request", fmt.Sprintf(format, args...)}
}

func tooLarge() *wireError {
	return &wireError{http.StatusRequestEntityTooLarge, "request_too_large",
		fmt.Sprintf("thân request vượt %d MB, tính cả sau khi giải nén", maxRequestBytes>>20)}
}

// part là một phần ảnh của thân multipart, giữ nguyên tiêu đề để dựng lại.
type part struct {
	header textproto.MIMEHeader
	data   []byte
}

// readBody đọc thân khách và giải nén nếu có. Kết quả là thân như khách viết
// trước khi nén: JSON, hoặc multipart.
//
// Bung nén là chỗ duy nhất vài KB của khách thành hàng chục MB ở đây, nên số
// thân đã bung nằm trong bộ nhớ cùng lúc có trần. Người gọi giữ chỗ tới khi cổng
// nhận trả lời rồi mới gọi xong: trả chỗ ngay sau khi bung thì thân 31 MB vẫn
// còn sống qua các bước phân tích và đo, và 60 gói 3,5 KB từ một key ĐÃ KHOÁ
// chiếm 3,5 GB trong một giây. Chờ tới lượt chứ không từ chối: thân thật qua
// đoạn này trong vài mili giây. Khách bỏ đi thì thôi chờ. Chỗ chỉ lấy SAU khi
// nhận trọn thân, nên một khách gửi chậm không giữ chỗ của ai.
func readBody(w http.ResponseWriter, r *http.Request) (body []byte, xong func(), werr *wireError) {
	xong = func() {}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			return nil, xong, tooLarge()
		}
		return nil, xong, badBody("không đọc được thân request")
	}
	enc, werr := contentEncoding(r.Header)
	if werr != nil || enc == "" {
		return raw, xong, werr
	}
	select {
	case bung <- struct{}{}:
		xong = sync.OnceFunc(func() { <-bung })
	case <-r.Context().Done():
		return nil, xong, badBody("khách đóng kết nối")
	}
	body, werr = decompress(enc, raw)
	return body, xong, werr
}

// bung giữ số thân đã bung nén nằm trong bộ nhớ cùng lúc.
var bung = make(chan struct{}, 4)

// contentEncoding trả lớp nén của thân: "", "gzip" hoặc "zstd".
func contentEncoding(h http.Header) (string, *wireError) {
	var layers []string
	for _, v := range h.Values("Content-Encoding") {
		for _, t := range strings.Split(v, ",") {
			if t = strings.ToLower(strings.TrimSpace(t)); t != "" && t != "identity" {
				layers = append(layers, t)
			}
		}
	}
	if len(layers) == 0 {
		return "", nil
	}
	if len(layers) > 1 {
		return "", &wireError{http.StatusUnsupportedMediaType, "unsupported_media_type",
			"chỉ nhận một lớp nén, thân này có " + strings.Join(layers, ", ")}
	}
	switch layers[0] {
	case "gzip", "x-gzip":
		return "gzip", nil
	case "zstd":
		return "zstd", nil
	}
	return "", &wireError{http.StatusUnsupportedMediaType, "unsupported_media_type",
		fmt.Sprintf("Content-Encoding %q không được nhận, dùng gzip hoặc zstd", layers[0])}
}

func decompress(enc string, raw []byte) ([]byte, *wireError) {
	var src io.Reader
	switch enc {
	case "gzip":
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, badBody("thân gzip hỏng")
		}
		defer func() { _ = zr.Close() }()
		src = zr
	default:
		// Đọc tiêu đề khung trước: thư viện báo khung một đoạn có cửa sổ quá
		// lớn là "vượt cỡ", trùng câu với thân giải ra quá trần. Khung một
		// đoạn không khai cửa sổ; cửa sổ của nó là cỡ cả khung.
		var hd zstd.Header
		if hd.Decode(raw) == nil {
			window := hd.WindowSize
			if hd.SingleSegment {
				window = hd.FrameContentSize
			}
			switch {
			case hd.HasFCS && hd.FrameContentSize > maxRequestBytes:
				return nil, tooLarge()
			case window > zstdMaxWindow:
				return nil, badBody("cửa sổ zstd vượt %d MiB", zstdMaxWindow>>20)
			}
		}
		zr, err := zstd.NewReader(bytes.NewReader(raw), zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderMaxWindow(zstdMaxWindow), zstd.WithDecoderMaxMemory(maxRequestBytes))
		if err != nil {
			return nil, badBody("thân zstd hỏng")
		}
		defer zr.Close()
		src = zr
	}
	out, err := io.ReadAll(io.LimitReader(src, maxRequestBytes+1))
	switch {
	case len(out) > maxRequestBytes, errors.Is(err, zstd.ErrDecoderSizeExceeded):
		return nil, tooLarge()
	case errors.Is(err, zstd.ErrWindowSizeExceeded):
		return nil, badBody("cửa sổ zstd vượt %d MiB", zstdMaxWindow>>20)
	case err != nil:
		return nil, badBody("thân %s hỏng", enc)
	}
	return out, nil
}

// splitMultipart tách thân multipart thành JSON của phần request và các phần
// ảnh theo đúng thứ tự. Thân không phải multipart thì trả nguyên. Luật còn lại
// của TypeSafe (tên phần duy nhất, kiểu ảnh, mỗi ảnh đúng một asset) để nhà
// cung cấp kiểm: nó trả 400 kèm lý do, và lý do ấy đi thẳng về khách.
func splitMultipart(contentType string, body []byte) ([]byte, []part, bool, *wireError) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || mt != "multipart/form-data" {
		return body, nil, false, nil
	}
	if params["boundary"] == "" {
		return nil, nil, true, badBody("thân multipart thiếu boundary")
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	var js []byte
	var parts []part
	for first := true; ; first = false {
		p, err := mr.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, true, badBody("thân multipart hỏng")
		}
		data, err := io.ReadAll(p)
		if err != nil {
			return nil, nil, true, badBody("thân multipart hỏng")
		}
		if first {
			if p.FormName() != "request" {
				return nil, nil, true, badBody("phần đầu của thân multipart phải tên request")
			}
			js = data
			continue
		}
		parts = append(parts, part{header: p.Header, data: data})
	}
	if js == nil {
		return nil, nil, true, badBody("thân multipart không có phần request")
	}
	return js, parts, true, nil
}

// optionalHeaders đọc các tiêu đề bật tính năng khách gửi.
func optionalHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for _, k := range dangerZoneHeaders {
		if strings.EqualFold(strings.TrimSpace(h.Get(k)), "true") {
			out[k] = "true"
		}
	}
	return out
}

// payload là thân đã dựng để gửi một nhà cung cấp.
type payload struct {
	body        []byte
	contentType string
	headers     map[string]string
}

// requestBody dựng thân gửi đi: thân khách, chỉ thay tên model bằng tên gửi
// đi; khách gửi multipart thì dựng lại multipart với các phần ảnh như cũ.
func requestBody(req decideRequest, upstreamModel string) (payload, error) {
	out := make(map[string]json.RawMessage, len(req.raw))
	for k, v := range req.raw {
		out[k] = v
	}
	out["model"], _ = json.Marshal(upstreamModel)
	js, err := json.Marshal(out)
	if err != nil {
		return payload{}, err
	}
	if !req.multipart {
		return payload{body: js, contentType: "application/json", headers: req.headers}, nil
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="request"`)
	h.Set("Content-Type", "application/json")
	pw, err := mw.CreatePart(h)
	if err == nil {
		_, err = pw.Write(js)
	}
	for _, p := range req.parts {
		if err != nil {
			break
		}
		if pw, err = mw.CreatePart(p.header); err == nil {
			_, err = pw.Write(p.data)
		}
	}
	if err == nil {
		err = mw.Close()
	}
	if err != nil {
		return payload{}, err
	}
	return payload{body: buf.Bytes(), contentType: mw.FormDataContentType(), headers: req.headers}, nil
}
