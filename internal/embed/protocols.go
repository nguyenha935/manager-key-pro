package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
)

// Bốn giao thức gọi. Giao thức là KHUÔN của một đường gọi, không phải một hãng:
// openai và gemini là hai khuôn gần như mọi hãng embeddings nói; multimodal và
// contextual là hai đường riêng mà Voyage đặt model đa phương thức và model
// theo ngữ cảnh (MongoDB Atlas phục vụ đúng hai khuôn ấy), vì /embeddings của
// họ trả 400 "Model … is not supported" cho các model đó.
const (
	ProtocolOpenAI     = DialectOpenAI
	ProtocolGemini     = DialectGemini
	ProtocolMultimodal = "multimodal"
	ProtocolContextual = "contextual"
)

// protocolsOf trả các giao thức lượt gọi thử thử cho một loại credential, theo
// thứ tự ưu tiên. Credential kiểu OpenAI có thể ở sau bất kỳ khuôn nào trong
// ba khuôn dùng base URL và khoá Bearer; lượt gọi thử nói khuôn nào trả lời.
func protocolsOf(dialect string) []string {
	switch dialect {
	case DialectOpenAI:
		return []string{ProtocolOpenAI, ProtocolMultimodal, ProtocolContextual}
	case DialectGemini:
		return []string{ProtocolGemini}
	}
	return nil
}

// protocolsAt là các giao thức của dialect mà địa chỉ của credential c thật
// sự có: không gọi thử, không dò qua đường mà nhà ấy không mở.
func protocolsAt(dialect string, c catalog.ConfigCredential) []string {
	var out []string
	for _, p := range protocolsOf(dialect) {
		if endpointOf(c, p, "m") != "" {
			out = append(out, p)
		}
	}
	return out
}

// pickProtocol chọn giao thức cho một request trong các giao thức một cặp
// gọi được. Không giao thức nào hợp với dạng input thì trả giao thức đầu: bộ
// gọi của nó tự từ chối bằng một câu nói rõ vì sao, mà không gọi ra ngoài.
func pickProtocol(ok []string, req embedRequest) string {
	list := orderedProtocols(ok, req, false)
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

// orderedProtocols trả danh sách giao thức cần thử cho một request theo đúng
// thứ tự ưu tiên theo dạng input. Cặp đã có kết quả gọi thử thành công
// (probedOK=true) chỉ trả đúng 1 giao thức ưu tiên nhất; cặp đang StatePending
// (probedOK=false) trả đủ các giao thức phù hợp dạng input để lượt phục vụ đầu
// tiên tự dò qua /multimodalembeddings hoặc /contextualizedembeddings khi
// /embeddings từ chối model.
func orderedProtocols(avail []string, req embedRequest, probedOK bool) []string {
	if len(avail) == 0 {
		return nil
	}
	var want []string
	switch {
	case req.docs != nil || req.autoChunking():
		want = []string{ProtocolContextual, ProtocolOpenAI}
	case req.hasFiles():
		want = []string{ProtocolMultimodal, ProtocolGemini, ProtocolOpenAI}
	case req.items == nil:
		// Mảng token chỉ có nghĩa với khuôn OpenAI.
		want = []string{ProtocolOpenAI}
	default:
		want = []string{ProtocolOpenAI, ProtocolGemini, ProtocolMultimodal, ProtocolContextual}
	}
	var out []string
	for _, w := range want {
		if slices.Contains(avail, w) {
			out = append(out, w)
			if probedOK {
				return out
			}
		}
	}
	if len(out) == 0 {
		return []string{avail[0]}
	}
	return out
}

func (r embedRequest) hasFiles() bool {
	for _, it := range r.items {
		for _, p := range it {
			if p.isFile() {
				return true
			}
		}
	}
	return false
}

// hasFileURLs nói request trỏ tới tệp ở chỗ khác, thứ nhà cung cấp phải tự mở.
func (r embedRequest) hasFileURLs() bool {
	for _, it := range r.items {
		for _, p := range it {
			if p.url != "" {
				return true
			}
		}
	}
	return false
}

// autoChunking nói khách nhờ nhà cung cấp tự chia đoạn (enable_auto_chunking
// của Voyage): khi đó input là các tài liệu nguyên, không bọc thành tài liệu
// một đoạn.
func (r embedRequest) autoChunking() bool {
	var on bool
	return json.Unmarshal(r.raw["enable_auto_chunking"], &on) == nil && on
}

// mappedFields là các trường khuôn chung đã dịch sang tên của giao thức; mọi
// trường khác của khách (input_type, truncation, output_dtype...) đi thẳng.
// user là trường riêng của OpenAI.
var mappedFields = map[string]bool{"model": true, "input": true, "dimensions": true, "encoding_format": true, "user": true}

// voyageBody dựng thân của hai giao thức multimodal và contextual.
func voyageBody(t target, req embedRequest, inputs any) map[string]any {
	body := map[string]any{}
	for k, v := range req.raw {
		if !mappedFields[k] {
			body[k] = v
		}
	}
	body["model"] = t.Upstream
	body["inputs"] = inputs
	if req.dims > 0 {
		body["output_dimension"] = req.dims
	}
	return body
}

// Trần số mục một lần gọi của hai giao thức, theo tài liệu của Voyage: 1.000
// input mỗi request, và với contextual tổng số đoạn không quá 16.000.
const (
	voyageBatch       = 1000
	contextualChunks  = 16000
	errVoyageShapeMix = "giao thức đa phương thức không nhận đường dẫn và base64 lẫn trong một request"
)

// callMultimodal gọi /multimodalembeddings: mỗi mục là một input
// {content: [phần…]}, chữ thuần được bọc thành một phần text.
func callMultimodal(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	t target, req embedRequest) callResult {
	if req.items == nil {
		return callResult{status: http.StatusBadRequest,
			message: "model này chỉ nhận chữ, ảnh và video, không nhận mảng token hay tài liệu chia đoạn"}
	}
	var byURL, byData bool
	inputs := make([]map[string]any, 0, len(req.items))
	for _, it := range req.items {
		content := make([]map[string]string, 0, len(it))
		for _, p := range it {
			switch {
			case !p.isFile():
				content = append(content, map[string]string{"type": "text", "text": p.text})
			case p.kind != kindImage && p.kind != kindVideo:
				return callResult{status: http.StatusBadRequest,
					message: "giao thức đa phương thức chỉ chở chữ, ảnh và video, không chở " + p.kind}
			case p.url != "":
				byURL = true
				content = append(content, map[string]string{"type": p.kind + "_url", p.kind + "_url": p.url})
			default:
				byData = true
				mime := p.mime
				if mime == "" {
					mime = defaultMIME(p.kind)
				}
				content = append(content, map[string]string{"type": p.kind + "_base64",
					p.kind + "_base64": "data:" + mime + ";base64," + p.data})
			}
		}
		inputs = append(inputs, map[string]any{"content": content})
	}
	if byURL && byData {
		return callResult{status: http.StatusBadRequest, message: errVoyageShapeMix}
	}

	res := callResult{status: http.StatusOK, usage: true}
	data := make([]map[string]any, 0, len(inputs))
	var pixels, videoPixels int64
	for start := 0; start < len(inputs); start += voyageBatch {
		end := min(start+voyageBatch, len(inputs))
		var doc struct {
			Data []struct {
				Embedding json.RawMessage `json:"embedding"`
				Index     int             `json:"index"`
			} `json:"data"`
			Usage struct {
				Total  int64 `json:"total_tokens"`
				Pixels int64 `json:"image_pixels"`
				Video  int64 `json:"video_pixels"`
			} `json:"usage"`
		}
		if fail := postVoyage(ctx, client, endpoint, c, voyageBody(t, req, inputs[start:end]), &doc); fail != nil {
			return *fail
		}
		if len(doc.Data) != end-start {
			return callResult{status: http.StatusOK, message: "phản hồi thiếu vector"}
		}
		for i, d := range doc.Data {
			if d.Index != i {
				return callResult{status: http.StatusOK, message: "phản hồi trả vector lệch thứ tự"}
			}
			vec, err := encodeVector(d.Embedding, req.base64)
			if err != nil {
				return callResult{status: http.StatusOK, message: scrub.ScrubError(err.Error())}
			}
			data = append(data, map[string]any{"object": "embedding", "index": start + i, "embedding": vec})
		}
		if start == 0 && len(doc.Data) > 0 {
			res.dims = dimsOf(doc.Data[0].Embedding)
		}
		if doc.Usage.Total <= 0 {
			res.usage = false
		}
		res.tokens += doc.Usage.Total
		pixels += doc.Usage.Pixels
		videoPixels += doc.Usage.Video
	}
	usage := map[string]int64{}
	if res.usage {
		usage["prompt_tokens"], usage["total_tokens"] = res.tokens, res.tokens
	} else {
		res.tokens = 0
	}
	if pixels > 0 {
		usage["image_pixels"] = pixels
		res.note += fmt.Sprintf("; ảnh %d điểm ảnh", pixels)
	}
	if videoPixels > 0 {
		usage["video_pixels"] = videoPixels
		res.note += fmt.Sprintf("; video %d điểm ảnh", videoPixels)
	}
	return finishOpenAIShape(res, t, data, usage)
}

// callContextual gọi /contextualizedembeddings: mỗi tài liệu một input gồm các
// đoạn, và mỗi đoạn trả một vector mang ngữ cảnh của cả tài liệu. Mảng chuỗi
// phẳng thành mỗi chuỗi một tài liệu một đoạn, nên với khách nó y hệt
// /embeddings; trừ khi khách bật enable_auto_chunking, khi đó chuỗi là tài
// liệu nguyên để nhà cung cấp tự chia.
func callContextual(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	t target, req embedRequest) callResult {
	nested := req.docs != nil
	var docs []any
	switch {
	case nested:
		for _, d := range req.docs {
			docs = append(docs, d)
		}
	case req.items == nil:
		return callResult{status: http.StatusBadRequest, message: "model này chỉ nhận chữ, không nhận mảng token"}
	default:
		for _, it := range req.items {
			if len(it) != 1 || it[0].isFile() {
				return callResult{status: http.StatusBadRequest,
					message: "model theo ngữ cảnh chỉ nhận chữ: chuỗi, mảng chuỗi, hoặc tài liệu chia đoạn"}
			}
			if req.autoChunking() {
				docs = append(docs, it[0].text)
			} else {
				docs = append(docs, []string{it[0].text})
			}
		}
	}
	expand := nested || req.autoChunking()

	res := callResult{status: http.StatusOK, usage: true}
	var data []map[string]any
	for start := 0; start < len(docs); {
		end, chunks := start, 0
		for end < len(docs) && end-start < voyageBatch {
			n := 1
			if d, ok := docs[end].([]string); ok {
				n = len(d)
			}
			if end > start && chunks+n > contextualChunks {
				break
			}
			chunks += n
			end++
		}
		var doc struct {
			Data []struct {
				Data []struct {
					Embedding json.RawMessage `json:"embedding"`
					Text      *string         `json:"text"`
				} `json:"data"`
				Index int `json:"index"`
			} `json:"data"`
			Usage struct {
				Total int64 `json:"total_tokens"`
			} `json:"usage"`
		}
		if fail := postVoyage(ctx, client, endpoint, c, voyageBody(t, req, docs[start:end]), &doc); fail != nil {
			return *fail
		}
		if len(doc.Data) != end-start {
			return callResult{status: http.StatusOK, message: "phản hồi thiếu tài liệu"}
		}
		for i, d := range doc.Data {
			if d.Index != i {
				return callResult{status: http.StatusOK, message: "phản hồi trả tài liệu lệch thứ tự"}
			}
			if want, ok := docs[start+i].([]string); ok && len(d.Data) != len(want) {
				return callResult{status: http.StatusOK, message: "phản hồi thiếu vector của một đoạn"}
			}
			for j, e := range d.Data {
				vec, err := encodeVector(e.Embedding, req.base64)
				if err != nil {
					return callResult{status: http.StatusOK, message: scrub.ScrubError(err.Error())}
				}
				row := map[string]any{"object": "embedding", "index": len(data), "embedding": vec}
				if expand {
					row["document_index"], row["chunk_index"] = start+i, j
					if e.Text != nil {
						row["text"] = *e.Text
					}
				}
				data = append(data, row)
				if res.dims == 0 {
					res.dims = dimsOf(e.Embedding)
				}
			}
		}
		if doc.Usage.Total <= 0 {
			res.usage = false
		}
		res.tokens += doc.Usage.Total
		start = end
	}
	usage := map[string]int64{}
	if res.usage {
		usage["prompt_tokens"], usage["total_tokens"] = res.tokens, res.tokens
	} else {
		res.tokens = 0
	}
	if nested {
		res.note = fmt.Sprintf("; %d tài liệu", len(docs))
	}
	return finishOpenAIShape(res, t, data, usage)
}

// postVoyage gửi một thân của hai giao thức multimodal/contextual và đọc
// phản hồi thành công vào out. Lỗi trả về là kết quả gọi đã điền sẵn.
func postVoyage(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	body map[string]any, out any) *callResult {
	raw, err := json.Marshal(body)
	if err != nil {
		return &callResult{message: scrub.ScrubError(err.Error())}
	}
	auth := map[string]string{}
	if c.APIKey != "" {
		auth["Authorization"] = "Bearer " + c.APIKey
	}
	status, header, resp, err := post(ctx, client, endpoint, headersOf(c, auth), raw)
	if err != nil {
		return &callResult{status: status, message: scrub.ScrubError(err.Error())}
	}
	if status != http.StatusOK {
		return &callResult{status: status, message: errorMessage(resp), retryAfter: retryAfter(header, resp)}
	}
	if err := json.Unmarshal(resp, out); err != nil {
		return &callResult{status: status, message: "phản hồi không phải JSON"}
	}
	return nil
}

// encodeVector trả một vector theo khuôn khách xin. Nhà cung cấp đã trả
// chuỗi (khách tự xin output_encoding) thì giữ nguyên.
func encodeVector(raw json.RawMessage, b64 bool) (any, error) {
	raw = bytes.TrimSpace(raw)
	if !b64 || bytes.HasPrefix(raw, []byte(`"`)) {
		return raw, nil
	}
	return floatsToBase64(raw)
}

// finishOpenAIShape đóng câu trả lời theo khuôn /embeddings của OpenAI.
func finishOpenAIShape(res callResult, t target, data []map[string]any, usage map[string]int64) callResult {
	out := map[string]any{"object": "list", "data": data, "model": t.Model}
	if len(usage) > 0 {
		out["usage"] = usage
	}
	res.vectors = len(data)
	res.body, _ = json.Marshal(out)
	if res.vectors == 0 {
		res.message = "phản hồi không có vector nào"
	}
	return res
}
