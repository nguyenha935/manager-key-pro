package embed

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// MỘT KHUÔN KHÁCH GỬI CHO MỌI GIAO THỨC GỌI.
//
// Khách luôn gọi /v1/embeddings theo khuôn OpenAI. Trường input nhận mọi dạng
// của OpenAI (chuỗi, mảng chuỗi, mảng token) và thêm hai dạng OpenAI không có:
//
//	[[phần, …], …]       mỗi mảng phần nội dung cho MỘT vector; phần viết đúng
//	                     khuôn phần nội dung của Chat Completions (text,
//	                     image_url, input_audio, file) hoặc của Voyage
//	                     (image_base64, video_url, video_base64).
//	                     {"content": […]} của Voyage và Cohere cùng nghĩa.
//	[["đoạn", …], …]     mỗi mảng chuỗi là MỘT tài liệu đã chia đoạn; mỗi
//	                     đoạn cho một vector mang ngữ cảnh của cả tài liệu.
//
// Mảng lồng chuỗi không lẫn với mảng token của OpenAI ([[1,2],[3]]): một bên
// là chữ, một bên là số. Giao thức OpenAI chuyển nguyên thân khách nên nhà
// cung cấp tự quyết nó nhận dạng nào; các giao thức khác dựng thân của mình
// từ khuôn chung này.

// Loại của một phần tệp.
const (
	kindImage = "image"
	kindVideo = "video"
	kindAudio = "audio"
	kindFile  = "file"
)

// part là một phần của một mục: chữ, hoặc một tệp.
type part struct {
	text string
	// kind là loại tệp, rỗng với phần chữ.
	kind string
	// Tệp đi bằng url, HOẶC bằng data (base64, không kèm tiền tố data:).
	url  string
	data string
	// mime là kiểu MIME của tệp: lấy từ data URI, từ chữ ký đầu tệp, hoặc
	// đoán theo đuôi đường dẫn. Rỗng khi không biết.
	mime string
}

func (p part) isFile() bool { return p.kind != "" }

// item là các phần cho MỘT vector.
type item []part

// embedRequest là thân request khách gửi, đã đọc về khuôn chung.
type embedRequest struct {
	// raw giữ trọn thân để đường OpenAI chuyển tiếp nguyên vẹn mọi trường
	// riêng của từng hãng (input_type của Voyage, task của Jina...).
	raw   map[string]json.RawMessage
	model string
	// items là các mục, mỗi mục một vector; nil khi input là mảng token số
	// hoặc tài liệu chia đoạn.
	items []item
	// docs là các tài liệu đã chia đoạn; khác nil chỉ khi input là mảng lồng
	// chuỗi.
	docs [][]string
	// count là số vector khách nhận: số mục, số đoạn, hoặc số mảng token.
	count  int
	dims   int
	base64 bool
}

// parseEmbedRequest đọc thân request. Lỗi trả về là câu nói cho khách.
func parseEmbedRequest(body []byte) (embedRequest, error) {
	var req embedRequest
	if err := json.Unmarshal(body, &req.raw); err != nil || req.raw == nil {
		return req, errors.New("thân request phải là một đối tượng JSON")
	}
	if err := json.Unmarshal(req.raw["model"], &req.model); err != nil || strings.TrimSpace(req.model) == "" {
		return req, errors.New("thiếu trường model")
	}
	req.model = strings.TrimSpace(req.model)
	input, ok := req.raw["input"]
	if !ok {
		return req, errors.New("thiếu trường input")
	}
	if err := req.readInput(input); err != nil {
		return req, err
	}
	if req.count > maxInputs {
		return req, fmt.Errorf("input cho %d vector, tối đa %d", req.count, maxInputs)
	}
	if raw, ok := req.raw["dimensions"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &req.dims); err != nil || req.dims <= 0 {
			return req, errors.New("dimensions phải là số nguyên dương")
		}
	}
	if raw, ok := req.raw["encoding_format"]; ok && string(raw) != "null" {
		var f string
		_ = json.Unmarshal(raw, &f)
		switch f {
		case "float", "":
		case "base64":
			req.base64 = true
		default:
			return req, errors.New(`encoding_format chỉ nhận "float" hoặc "base64"`)
		}
	}
	return req, nil
}

var errInputShape = errors.New("input phải là chuỗi, mảng chuỗi, mảng token, mảng mục nội dung, hoặc mảng tài liệu chia đoạn")

// readInput đọc trường input về items, docs, hoặc chỉ số mảng token.
func (req *embedRequest) readInput(input json.RawMessage) error {
	var one string
	if json.Unmarshal(input, &one) == nil {
		req.items, req.count = []item{{{text: one}}}, 1
		return nil
	}
	var list []json.RawMessage
	if json.Unmarshal(input, &list) != nil {
		return errInputShape
	}
	if len(list) == 0 {
		return errors.New("input không được rỗng")
	}
	if shapeOf(list[0]) == '0' {
		// [1,2,3]: MỘT câu viết bằng token.
		for _, v := range list {
			if shapeOf(v) != '0' {
				return errInputShape
			}
		}
		req.count = 1
		return nil
	}
	tokenLists := 0
	for i, v := range list {
		switch shapeOf(v) {
		case '"':
			var s string
			_ = json.Unmarshal(v, &s)
			req.items = append(req.items, item{{text: s}})
		case '{':
			it, err := readItemObject(v)
			if err != nil {
				return fmt.Errorf("mục %d: %w", i, err)
			}
			req.items = append(req.items, it)
		case '[':
			var inner []json.RawMessage
			if json.Unmarshal(v, &inner) != nil || len(inner) == 0 {
				return fmt.Errorf("mục %d: mảng rỗng hoặc hỏng", i)
			}
			switch shapeOf(inner[0]) {
			case '0':
				for _, x := range inner {
					if shapeOf(x) != '0' {
						return fmt.Errorf("mục %d: mảng token chỉ chứa số", i)
					}
				}
				tokenLists++
			case '"':
				var chunks []string
				if json.Unmarshal(v, &chunks) != nil {
					return fmt.Errorf("mục %d: đoạn của tài liệu phải là chuỗi", i)
				}
				req.docs = append(req.docs, chunks)
				req.count += len(chunks)
			case '{':
				it, err := readParts(inner)
				if err != nil {
					return fmt.Errorf("mục %d: %w", i, err)
				}
				req.items = append(req.items, it)
			default:
				return fmt.Errorf("mục %d: %w", i, errInputShape)
			}
		default:
			return errInputShape
		}
	}
	shapes := 0
	for _, has := range []bool{req.items != nil, req.docs != nil, tokenLists > 0} {
		if has {
			shapes++
		}
	}
	if shapes > 1 {
		return errors.New("input không được trộn mảng token, tài liệu chia đoạn và mục nội dung")
	}
	switch {
	case req.items != nil:
		req.count = len(req.items)
	case tokenLists > 0:
		req.count = tokenLists
	}
	return nil
}

// shapeOf trả ký tự mở đầu một giá trị JSON; mọi số trả '0'.
func shapeOf(raw json.RawMessage) byte {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return 0
	}
	switch c := raw[0]; {
	case c == '-' || (c >= '0' && c <= '9'):
		return '0'
	default:
		return c
	}
}

// readItemObject đọc một mục viết bằng đối tượng: {"content": [phần…]} của
// Voyage và Cohere, hoặc chính một phần.
func readItemObject(raw json.RawMessage) (item, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, errInputShape
	}
	if content, ok := obj["content"]; ok {
		var parts []json.RawMessage
		if json.Unmarshal(content, &parts) != nil || len(parts) == 0 {
			return nil, errors.New("content phải là mảng phần không rỗng")
		}
		return readParts(parts)
	}
	p, err := readPart(obj)
	if err != nil {
		return nil, err
	}
	return item{p}, nil
}

func readParts(raws []json.RawMessage) (item, error) {
	it := make(item, 0, len(raws))
	for j, raw := range raws {
		var obj map[string]json.RawMessage
		if shapeOf(raw) != '{' || json.Unmarshal(raw, &obj) != nil {
			return nil, fmt.Errorf("phần %d phải là đối tượng", j)
		}
		p, err := readPart(obj)
		if err != nil {
			return nil, fmt.Errorf("phần %d: %w", j, err)
		}
		it = append(it, p)
	}
	return it, nil
}

// readPart đọc một phần theo trường type. Không có type là khuôn của Jina:
// {"text": …} hoặc {"image": …}.
func readPart(obj map[string]json.RawMessage) (part, error) {
	var typ string
	_ = json.Unmarshal(obj["type"], &typ)
	str := func(key string) (string, bool) {
		var s string
		return s, json.Unmarshal(obj[key], &s) == nil
	}
	switch typ {
	case "text", "input_text":
		s, ok := str("text")
		if !ok {
			return part{}, errors.New("phần text thiếu chuỗi text")
		}
		return part{text: s}, nil
	case "image_url", "input_image":
		return filePart(kindImage, sourceOf(obj["image_url"]))
	case "image_base64":
		s, _ := str("image_base64")
		return filePart(kindImage, s)
	case "video_url":
		return filePart(kindVideo, sourceOf(obj["video_url"]))
	case "video_base64":
		s, _ := str("video_base64")
		return filePart(kindVideo, s)
	case "input_audio":
		var a struct {
			Data   string `json:"data"`
			Format string `json:"format"`
		}
		if json.Unmarshal(obj["input_audio"], &a) != nil || a.Data == "" {
			return part{}, errors.New("phần input_audio thiếu data")
		}
		p, err := filePart(kindAudio, a.Data)
		if err == nil && p.mime == "" {
			p.mime = audioMIME(a.Format)
		}
		return p, err
	case "file", "input_file":
		var f struct {
			FileData string `json:"file_data"`
		}
		if raw, ok := obj["file"]; ok {
			_ = json.Unmarshal(raw, &f)
		} else {
			f.FileData, _ = str("file_data")
		}
		return filePart(kindFile, f.FileData)
	case "":
		if s, ok := str("text"); ok {
			return part{text: s}, nil
		}
		if s, ok := str("image"); ok {
			return filePart(kindImage, s)
		}
		return part{}, errors.New("phần thiếu trường type")
	}
	return part{}, fmt.Errorf("phần loại %q không hỗ trợ", typ)
}

// sourceOf đọc nguồn của image_url/video_url: một chuỗi, hoặc {"url": …}.
func sourceOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(raw, &obj)
	return obj.URL
}

// filePart dựng một phần tệp từ nguồn khách gửi: data URI, đường dẫn http(s),
// hoặc base64 trần. MKP KHÔNG BAO GIỜ tự tải đường dẫn: nó đi thẳng tới nhà
// cung cấp, nên plugin không thành công cụ gọi ra một địa chỉ khách chọn.
func filePart(kind, src string) (part, error) {
	src = strings.TrimSpace(src)
	switch {
	case src == "":
		return part{}, fmt.Errorf("phần %s thiếu nguồn", kind)
	case strings.HasPrefix(src, "data:"):
		head, data, ok := strings.Cut(src[len("data:"):], ",")
		mime, isB64 := strings.CutSuffix(head, ";base64")
		if !ok || !isB64 || data == "" {
			return part{}, errors.New("data URI phải có dạng data:<kiểu>;base64,<dữ liệu>")
		}
		mime = strings.ToLower(strings.TrimSpace(mime))
		return part{kind: familyOf(mime, kind), data: data, mime: mime}, nil
	case strings.HasPrefix(src, "http://"), strings.HasPrefix(src, "https://"):
		u, err := url.Parse(src)
		if err != nil || u.Host == "" {
			return part{}, fmt.Errorf("đường dẫn %s không đọc được", kind)
		}
		return part{kind: kind, url: src, mime: mimeByExt(u.Path)}, nil
	}
	return part{kind: kind, data: src, mime: sniffMIME(src)}, nil
}

// familyOf trả loại tệp theo kiểu MIME; kiểu lạ giữ loại khách khai.
func familyOf(mime, declared string) string {
	for _, k := range []string{kindImage, kindVideo, kindAudio} {
		if strings.HasPrefix(mime, k+"/") {
			return k
		}
	}
	if mime != "" {
		return kindFile
	}
	return declared
}

func audioMIME(format string) string {
	switch f := strings.ToLower(strings.TrimSpace(format)); f {
	case "":
		return ""
	case "mp3":
		return "audio/mpeg"
	default:
		return "audio/" + f
	}
}

// mimeByExt đoán kiểu MIME theo đuôi đường dẫn. Đo ngày 2026-10-18 trên
// Gemini: fileData thiếu mimeType bị từ chối 400, còn kiểu lệch trong cùng
// một họ (image/jpeg cho một tệp PNG) vẫn được nhận.
func mimeByExt(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".mp4":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".pdf":
		return "application/pdf"
	}
	return ""
}

// sniffMIME đọc kiểu tệp từ chữ ký ở đầu một khối base64 trần.
func sniffMIME(b64 string) string {
	head := b64[:min(len(b64), 16)]
	raw, err := base64.StdEncoding.DecodeString(head[:len(head)/4*4])
	if err != nil {
		return ""
	}
	switch {
	case bytes.HasPrefix(raw, []byte("\x89PNG")):
		return "image/png"
	case bytes.HasPrefix(raw, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(raw, []byte("GIF8")):
		return "image/gif"
	case len(raw) >= 12 && bytes.HasPrefix(raw, []byte("RIFF")) && string(raw[8:12]) == "WEBP":
		return "image/webp"
	case bytes.HasPrefix(raw, []byte("%PDF")):
		return "application/pdf"
	case len(raw) >= 8 && string(raw[4:8]) == "ftyp":
		return "video/mp4"
	}
	return ""
}

// defaultMIME là kiểu gửi đi khi không biết kiểu thật của một tệp ở đường
// dẫn: nhà cung cấp đòi trường ấy khác rỗng, và chấp nhận kiểu lệch trong họ.
func defaultMIME(kind string) string {
	switch kind {
	case kindImage:
		return "image/jpeg"
	case kindVideo:
		return "video/mp4"
	case kindAudio:
		return "audio/mpeg"
	}
	return "application/pdf"
}
