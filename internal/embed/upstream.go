package embed

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
)

// callResult là kết quả MỘT lần gọi nhà cung cấp.
type callResult struct {
	// status là mã HTTP của nhà cung cấp; 0 khi không tới được nhà cung cấp.
	status int
	// body là thân trả khách khi thành công, đã theo khuôn OpenAI.
	body    []byte
	vectors int
	dims    int
	tokens  int64
	usage   bool
	// message là câu lỗi của nhà cung cấp, hoặc của bước gọi.
	message    string
	retryAfter time.Duration
	// note là phần thêm vào ghi chú phản hồi của log, ví dụ số điểm ảnh.
	note string
	// pointsAway: request của khách trỏ tới một tệp ở chỗ khác, xem extraprov.VerdictOf.
	pointsAway bool
	// local: plugin từ chối trước khi gửi vì giao thức không chở được request.
	local bool
}

func cannotCarry(message string) callResult {
	return callResult{status: http.StatusBadRequest, message: message, local: true}
}

func (r callResult) ok() bool { return r.status == http.StatusOK && r.vectors > 0 }

// caller là bộ gọi của một giao thức.
type caller func(context.Context, *http.Client, string, catalog.ConfigCredential, target, embedRequest) callResult

var callers = map[string]caller{
	ProtocolOpenAI:     callOpenAI,
	ProtocolGemini:     callGemini,
	ProtocolMultimodal: callMultimodal,
	ProtocolContextual: callContextual,
}

// invoke gọi một credential cho một request, bằng một giao thức.
func (s *Service) invoke(ctx context.Context, c catalog.ConfigCredential, globalProxy string,
	t target, protocol string, req embedRequest) callResult {
	call := callers[protocol]
	if call == nil {
		return callResult{message: "giao thức không biết: " + protocol}
	}
	endpoint := endpointOf(c, protocol, t.Upstream)
	if endpoint == "" {
		return callResult{message: "loại credential này không có đường embeddings nào"}
	}
	res := call(ctx, s.clients.For(c.ProxyURL, globalProxy), endpoint, c, t, req)
	res.pointsAway = req.hasFileURLs()
	return res
}

// post gửi một thân JSON và đọc phản hồi có trần.
func post(ctx context.Context, client *http.Client, endpoint string, headers map[string]string,
	body []byte) (int, http.Header, []byte, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, err
	}
	if len(raw) > maxResponseBytes {
		return resp.StatusCode, resp.Header, nil, fmt.Errorf("phản hồi vượt %d MB", maxResponseBytes>>20)
	}
	return resp.StatusCode, resp.Header, raw, nil
}

// headersOf trộn tiêu đề khối khai với tiêu đề xác thực. Tiêu đề xác thực
// thắng: một khối khai đè Authorization là khai sai chứ không phải ý đồ.
func headersOf(c catalog.ConfigCredential, auth map[string]string) map[string]string {
	out := make(map[string]string, len(c.Headers)+len(auth))
	for k, v := range c.Headers {
		out[k] = v
	}
	for k, v := range auth {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// callOpenAI chuyển tiếp nguyên thân khách, chỉ thay tên model.
func callOpenAI(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	t target, req embedRequest) callResult {
	out := make(map[string]json.RawMessage, len(req.raw))
	for k, v := range req.raw {
		out[k] = v
	}
	out["model"], _ = json.Marshal(t.Upstream)
	body, err := json.Marshal(out)
	if err != nil {
		return callResult{message: scrub.ScrubError(err.Error())}
	}
	auth := map[string]string{}
	if c.APIKey != "" {
		auth["Authorization"] = "Bearer " + c.APIKey
	}
	status, header, raw, err := post(ctx, client, endpoint, headersOf(c, auth), body)
	if err != nil {
		return callResult{status: status, message: scrub.ScrubError(err.Error())}
	}
	if status != http.StatusOK {
		return refusedResult(status, header, raw)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return callResult{status: status, message: "phản hồi không phải JSON"}
	}
	var data []struct {
		Embedding json.RawMessage `json:"embedding"`
	}
	if err := json.Unmarshal(doc["data"], &data); err != nil || len(data) == 0 {
		return callResult{status: status, message: "phản hồi không có vector nào"}
	}
	res := callResult{status: status, vectors: len(data), dims: dimsOf(data[0].Embedding)}
	// Dựng lại câu trả lời từ các trường của khuôn OpenAI: nguồn là một cổng trung gian thì
	// thân của nó còn mang tên nhà cung cấp phía sau và giá gốc.
	reply := map[string]any{"data": doc["data"], "model": t.Model}
	if object, ok := doc["object"]; ok {
		reply["object"] = object
	}
	var usage struct {
		Prompt *int64 `json:"prompt_tokens,omitempty"`
		Total  *int64 `json:"total_tokens,omitempty"`
	}
	if u, ok := doc["usage"]; ok && json.Unmarshal(u, &usage) == nil {
		// prompt_tokens là lời khai chuẩn; vài hãng (Jina, Voyage) chỉ khai
		// total_tokens, và với embeddings hai số ấy là một.
		switch {
		case usage.Prompt != nil && *usage.Prompt > 0:
			res.tokens, res.usage = *usage.Prompt, true
		case usage.Total != nil && *usage.Total > 0:
			res.tokens, res.usage = *usage.Total, true
		}
		if usage.Prompt != nil || usage.Total != nil {
			reply["usage"] = usage
		}
	}
	res.body, _ = json.Marshal(reply)
	return res
}

// dimsOf đếm số chiều của một vector, dạng mảng số hoặc chuỗi base64 float32.
func dimsOf(raw json.RawMessage) int {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return 0
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return 0
		}
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return 0
		}
		return len(b) / 4
	}
	var v []json.RawMessage
	if json.Unmarshal(raw, &v) != nil {
		return 0
	}
	return len(v)
}

// callGemini gọi batchEmbedContents, mỗi lần tối đa geminiBatch mục, rồi dựng
// lại câu trả lời theo khuôn OpenAI kèm số token.
//
// Mỗi mục là MỘT content, và mọi phần của nó gộp thành một vector. Tệp đi bằng
// inlineData (base64) hoặc fileData (đường dẫn, Google tự tải). Đo ngày
// 2026-10-18 trên gemini-embedding-2: một ảnh PNG 8×8 khai 258 token theo cả
// hai lối, chữ kèm ảnh trong một content cho 1 vector 261 token, hai content
// cho 2 vector, và thiếu mimeType thì bị từ chối 400.
func callGemini(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	t target, req embedRequest) callResult {
	if req.items == nil {
		return cannotCarry("model này chỉ nhận chữ và tệp, không nhận mảng token hay tài liệu chia đoạn")
	}
	headers := headersOf(c, map[string]string{"x-goog-api-key": c.APIKey})
	data := make([]map[string]any, 0, len(req.items))
	res := callResult{status: http.StatusOK, usage: true}
	for start := 0; start < len(req.items); start += geminiBatch {
		end := min(start+geminiBatch, len(req.items))
		reqs := make([]map[string]any, 0, end-start)
		for _, it := range req.items[start:end] {
			parts := make([]map[string]any, 0, len(it))
			for _, p := range it {
				parts = append(parts, geminiPart(p))
			}
			r := map[string]any{"model": "models/" + t.Upstream, "content": map[string]any{"parts": parts}}
			if req.dims > 0 {
				r["outputDimensionality"] = req.dims
			}
			reqs = append(reqs, r)
		}
		body, _ := json.Marshal(map[string]any{"requests": reqs})
		status, header, raw, err := post(ctx, client, endpoint, headers, body)
		if err != nil {
			return callResult{status: status, message: scrub.ScrubError(err.Error())}
		}
		if status != http.StatusOK {
			return refusedResult(status, header, raw)
		}
		var doc struct {
			Embeddings []struct {
				Values json.RawMessage `json:"values"`
			} `json:"embeddings"`
			Usage *struct {
				Prompt int64 `json:"promptTokenCount"`
			} `json:"usageMetadata"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Embeddings) != end-start {
			return callResult{status: status, message: "phản hồi thiếu vector"}
		}
		if doc.Usage == nil || doc.Usage.Prompt <= 0 {
			res.usage = false
		} else {
			res.tokens += doc.Usage.Prompt
		}
		for i, e := range doc.Embeddings {
			vec := any(e.Values)
			if req.base64 {
				enc, errEnc := floatsToBase64(e.Values)
				if errEnc != nil {
					return callResult{status: status, message: scrub.ScrubError(errEnc.Error())}
				}
				vec = enc
			}
			data = append(data, map[string]any{"object": "embedding", "index": start + i, "embedding": vec})
		}
		if start == 0 && len(doc.Embeddings) > 0 {
			res.dims = dimsOf(doc.Embeddings[0].Values)
		}
	}
	if !res.usage {
		res.tokens = 0
	}
	out := map[string]any{"object": "list", "data": data, "model": t.Model}
	if res.usage {
		out["usage"] = map[string]int64{"prompt_tokens": res.tokens, "total_tokens": res.tokens}
	}
	res.vectors = len(data)
	res.body, _ = json.Marshal(out)
	return res
}

// geminiPart dựng một phần của content theo khuôn Gemini.
func geminiPart(p part) map[string]any {
	if !p.isFile() {
		return map[string]any{"text": p.text}
	}
	mime := p.mime
	if mime == "" {
		mime = defaultMIME(p.kind)
	}
	if p.url != "" {
		return map[string]any{"fileData": map[string]string{"mimeType": mime, "fileUri": p.url}}
	}
	return map[string]any{"inlineData": map[string]string{"mimeType": mime, "data": p.data}}
}

// floatsToBase64 đổi một mảng số JSON sang chuỗi base64 float32 little-endian,
// đúng khuôn encoding_format=base64 của OpenAI.
func floatsToBase64(raw json.RawMessage) (string, error) {
	var vals []float64
	if err := json.Unmarshal(raw, &vals); err != nil {
		return "", fmt.Errorf("đọc vector: %w", err)
	}
	buf := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(float32(v)))
	}
	return base64.StdEncoding.EncodeToString(buf), nil
}

// refusedResult đọc câu trả lời lỗi của nhà cung cấp.
func refusedResult(status int, header http.Header, raw []byte) callResult {
	msg := errorMessage(raw)
	return callResult{status: extraprov.MemberStatus(status, msg), message: msg, retryAfter: retryAfter(header, raw)}
}

// errorMessage đọc câu lỗi từ thân phản hồi lỗi của nhà cung cấp. Cả OpenAI
// lẫn Google đặt nó ở error.message; không đọc được thì lấy đầu thân.
func errorMessage(raw []byte) string {
	var doc struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &doc) == nil && len(doc.Error) > 0 {
		var obj struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(doc.Error, &obj) == nil && obj.Message != "" {
			return scrub.ScrubError(obj.Message)
		}
		var str string
		if json.Unmarshal(doc.Error, &str) == nil && str != "" {
			return scrub.ScrubError(str)
		}
	}
	return scrub.ScrubError(string(raw))
}

// retryAfter đọc thời gian chờ nhà cung cấp đề nghị: tiêu đề Retry-After,
// hoặc RetryInfo.retryDelay trong thân lỗi của Google ("30s").
func retryAfter(h http.Header, raw []byte) time.Duration {
	if h != nil {
		if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
			if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
				return time.Duration(secs) * time.Second
			}
		}
	}
	var doc struct {
		Error struct {
			Details []struct {
				RetryDelay string `json:"retryDelay"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &doc) == nil {
		for _, d := range doc.Error.Details {
			if d.RetryDelay == "" {
				continue
			}
			if dur, err := time.ParseDuration(d.RetryDelay); err == nil && dur > 0 {
				return dur
			}
		}
	}
	return 0
}
