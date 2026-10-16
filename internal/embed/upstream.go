package embed

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// embedRequest là thân request khách gửi, theo khuôn OpenAI.
type embedRequest struct {
	// raw giữ trọn thân để đường OpenAI chuyển tiếp nguyên vẹn mọi trường
	// riêng của từng hãng (input_type của Voyage, task của Jina...).
	raw   map[string]json.RawMessage
	model string
	// texts là các câu; nil khi khách gửi mảng token số.
	texts []string
	// count là số câu, đúng cả khi input là mảng token.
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
	var one string
	var many []string
	var tokens []json.RawMessage
	switch {
	case json.Unmarshal(input, &one) == nil:
		req.texts = []string{one}
	case json.Unmarshal(input, &many) == nil:
		req.texts = many
	case json.Unmarshal(input, &tokens) == nil:
		// Mảng token số: [1,2,3] là MỘT câu, [[1,2],[3]] là nhiều câu.
		req.count = 1
		if len(tokens) > 0 && bytes.HasPrefix(bytes.TrimSpace(tokens[0]), []byte("[")) {
			req.count = len(tokens)
		}
	default:
		return req, errors.New("input phải là chuỗi, mảng chuỗi, hoặc mảng token")
	}
	if req.texts != nil {
		req.count = len(req.texts)
	}
	if req.count == 0 {
		return req, errors.New("input không được rỗng")
	}
	if req.count > maxInputs {
		return req, fmt.Errorf("input có %d câu, tối đa %d", req.count, maxInputs)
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
}

func (r callResult) ok() bool { return r.status == http.StatusOK && r.vectors > 0 }

// invoke gọi một credential cho một request.
func (s *Service) invoke(ctx context.Context, c catalog.ConfigCredential, globalProxy string,
	t target, req embedRequest) callResult {
	endpoint := endpointOf(c, t.Dialect, t.Upstream)
	if endpoint == "" {
		return callResult{message: "loại credential này không có đường embeddings nào"}
	}
	client := s.client(c.ProxyURL, globalProxy)
	switch t.Dialect {
	case DialectGemini:
		return callGemini(ctx, client, endpoint, c, t, req)
	case DialectOpenAI:
		return callOpenAI(ctx, client, endpoint, c, t, req)
	}
	return callResult{message: "giao thức không biết: " + t.Dialect}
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
		return callResult{message: err.Error()}
	}
	auth := map[string]string{}
	if c.APIKey != "" {
		auth["Authorization"] = "Bearer " + c.APIKey
	}
	status, header, raw, err := post(ctx, client, endpoint, headersOf(c, auth), body)
	if err != nil {
		return callResult{status: status, message: err.Error()}
	}
	if status != http.StatusOK {
		return callResult{status: status, message: errorMessage(raw), retryAfter: retryAfter(header, raw)}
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
	var usage struct {
		Prompt *int64 `json:"prompt_tokens"`
		Total  *int64 `json:"total_tokens"`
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
	}
	doc["model"], _ = json.Marshal(t.Model)
	res.body, _ = json.Marshal(doc)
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

// callGemini gọi batchEmbedContents, mỗi lần tối đa geminiBatch câu, rồi dựng
// lại câu trả lời theo khuôn OpenAI kèm số token.
func callGemini(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	t target, req embedRequest) callResult {
	if req.texts == nil {
		return callResult{status: http.StatusBadRequest,
			message: "model này chỉ nhận input là chữ, không nhận mảng token"}
	}
	type part struct {
		Text string `json:"text"`
	}
	type item struct {
		Model   string `json:"model"`
		Content struct {
			Parts []part `json:"parts"`
		} `json:"content"`
		OutputDimensionality int `json:"outputDimensionality,omitempty"`
	}
	headers := headersOf(c, map[string]string{"x-goog-api-key": c.APIKey})
	data := make([]map[string]any, 0, len(req.texts))
	res := callResult{status: http.StatusOK, usage: true}
	for start := 0; start < len(req.texts); start += geminiBatch {
		end := min(start+geminiBatch, len(req.texts))
		items := make([]item, 0, end-start)
		for _, text := range req.texts[start:end] {
			it := item{Model: "models/" + t.Upstream, OutputDimensionality: req.dims}
			it.Content.Parts = []part{{Text: text}}
			items = append(items, it)
		}
		body, _ := json.Marshal(map[string]any{"requests": items})
		status, header, raw, err := post(ctx, client, endpoint, headers, body)
		if err != nil {
			return callResult{status: status, message: err.Error()}
		}
		if status != http.StatusOK {
			return callResult{status: status, message: errorMessage(raw), retryAfter: retryAfter(header, raw)}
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
					return callResult{status: status, message: errEnc.Error()}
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
			return strings.TrimSpace(obj.Message)
		}
		var str string
		if json.Unmarshal(doc.Error, &str) == nil && str != "" {
			return str
		}
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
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
