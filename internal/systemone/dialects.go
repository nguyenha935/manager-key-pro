package systemone

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// KHUÔN THÂN CỦA TỪNG NHÀ CUNG CẤP. Khách luôn gọi bằng khuôn System One và
// luôn nhận lại khuôn System One; plugin dịch ở hai đầu cho nhà nào dùng khuôn
// khác. Nguồn tra (tài liệu chính chủ, ngày 2026-11-24):
//
//	System One   api.typesafe.ai/openapi.json; Microsoft Foundry
//	             (learn.microsoft.com, use-foundry-models-microsoft-decision);
//	             ScaleDown (docs.scaledown.ai/api-reference/decisions)
//	Cloudflare   developers.cloudflare.com/ai/models/typesafe/jev và
//	             ai-gateway/usage/rest-api: POST /ai/run, thân
//	             {"model", "input": {state, questions, assets}}
//	Google       aistudio.google.com/api-reference/decisions/create-decision:
//	             POST /v1beta/decisions, input thay cho state, tiêu chí noul là
//	             {true_description, false_description}, usage là
//	             total_input_tokens/total_output_tokens, không có model
//	OpenAI       developers.openai.com/api/reference/resources/decisions:
//	             POST /v1/decisions, input, questions là MẢNG có name,
//	             predicate/choice/score với choices[{value,description}] và
//	             levels[{label}], câu trả lời là mảng, có thể là refusal
const (
	KindSystemOne  = "systemone"
	KindCloudflare = "cloudflare"
	KindGoogle     = "google"
	KindOpenAI     = "openai"
)

// Kiểu gửi khoá.
const (
	AuthBearer  = "bearer"
	AuthAPIKey  = "api-key"
	AuthXAPIKey = "x-api-key"
	AuthGoogle  = "x-goog-api-key"
)

// authStyles là thứ tự thử kiểu gửi khoá khi dò.
var authStyles = []string{AuthBearer, AuthAPIKey, AuthXAPIKey, AuthGoogle}

// setAuth đặt khoá vào tiêu đề theo kiểu.
func setAuth(h http.Header, style, key string) {
	if key == "" {
		return
	}
	switch style {
	case AuthAPIKey:
		h.Set("api-key", key)
	case AuthXAPIKey:
		h.Set("x-api-key", key)
	case AuthGoogle:
		h.Set("x-goog-api-key", key)
	default:
		h.Set("Authorization", "Bearer "+key)
	}
}

// localError là request khách hợp lệ theo System One nhưng khuôn của nhà cung
// cấp không chở được (ảnh cho OpenAI, câu box cho Google). Plugin trả 400 mà
// không gọi nhà cung cấp.
type localError struct{ message string }

func (e *localError) Error() string { return e.message }

// encode dựng thân gửi một nhà cung cấp theo khuôn của đường gọi.
func encode(kind string, req decideRequest, upstreamModel, endpoint string) (payload, error) {
	switch kind {
	case KindCloudflare:
		return encodeCloudflare(req, upstreamModel)
	case KindGoogle:
		return encodeGoogle(req, upstreamModel)
	case KindOpenAI:
		return encodeOpenAI(req, upstreamModel)
	}
	model := upstreamModel
	if strings.Contains(endpoint, modelSlot) {
		// Cloudflare đặt id đầy đủ trên đường dẫn và đòi tên ngắn trong thân
		// (schema của @cf/cloudflare/clef: model khớp ^(clef|clef-flash)$).
		model = upstreamModel[strings.LastIndex(upstreamModel, "/")+1:]
	}
	return requestBody(req, model)
}

// decode đọc thân 200 của nhà cung cấp về khuôn System One. Chưa đặt lại tên
// model và chưa bỏ trường riêng: việc ấy của sanitize.
func decode(kind string, data []byte, req decideRequest) ([]byte, error) {
	data = unwrapResult(data)
	switch kind {
	case KindGoogle:
		return decodeGoogle(data)
	case KindOpenAI:
		return decodeOpenAI(data, req)
	}
	return data, nil
}

// unwrapResult gỡ phong bì {"result": ..., "success": true} của Cloudflare.
// Tài liệu không nói đường /ai/run có bọc hay không, còn đường cũ thì có.
func unwrapResult(data []byte) []byte {
	var top map[string]json.RawMessage
	if json.Unmarshal(data, &top) != nil || top["answers"] != nil || top["result"] == nil {
		return data
	}
	if r := bytes.TrimSpace(top["result"]); len(r) > 0 && r[0] == '{' {
		return r
	}
	return data
}

// ---- Cloudflare ----

func encodeCloudflare(req decideRequest, upstreamModel string) (payload, error) {
	input := map[string]json.RawMessage{}
	for k, v := range req.raw {
		if k != "model" {
			input[k] = v
		}
	}
	if req.multipart {
		assets, err := inlineAssets(req.raw["assets"], req.parts)
		if err != nil {
			return payload{}, err
		}
		input["assets"] = assets
	}
	in, err := json.Marshal(input)
	if err != nil {
		return payload{}, err
	}
	body, err := json.Marshal(map[string]json.RawMessage{"model": mustJSON(upstreamModel), "input": in})
	return payload{body: body, contentType: "application/json"}, err
}

// inlineAssets đổi asset trỏ tới phần multipart thành data_base64, cho nhà cung
// cấp chỉ nhận JSON. Định dạng đọc từ byte ảnh như TypeSafe.
func inlineAssets(raw json.RawMessage, parts []part) (json.RawMessage, error) {
	var assets map[string]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &assets); err != nil {
		return nil, &localError{"thân multipart không có assets đọc được"}
	}
	byName := map[string]part{}
	for _, p := range parts {
		byName[formName(p)] = p
	}
	for name, a := range assets {
		var ref string
		if json.Unmarshal(a["part"], &ref) != nil || ref == "" {
			continue
		}
		p, ok := byName[ref]
		if !ok {
			return nil, &localError{fmt.Sprintf("asset %s trỏ tới phần %q không có trong thân", name, ref)}
		}
		format := imageFormat(p.data)
		if format == "" {
			return nil, &localError{fmt.Sprintf("phần %q không phải ảnh PNG hay JPEG", ref)}
		}
		delete(a, "part")
		a["format"] = mustJSON(format)
		a["data_base64"] = mustJSON(base64.StdEncoding.EncodeToString(p.data))
	}
	return json.Marshal(assets)
}

func formName(p part) string {
	_, params, _ := mime.ParseMediaType(p.header.Get("Content-Disposition"))
	return params["name"]
}

func imageFormat(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "jpg"
	}
	return ""
}

// ---- Google ----

// noImages từ chối thứ khuôn đích không chở được: ảnh (assets có mục, thân
// multipart) và câu box.
func noImages(req decideRequest, who string) error {
	var assets map[string]json.RawMessage
	broken := len(req.raw["assets"]) > 0 && json.Unmarshal(req.raw["assets"], &assets) != nil
	if req.multipart || broken || len(assets) > 0 {
		return &localError{who + " không nhận ảnh theo khuôn System One (assets)"}
	}
	for name, q := range questionsOf(req) {
		if q.Type == "box" {
			return &localError{fmt.Sprintf("%s không có câu hỏi box (câu %s)", who, name)}
		}
	}
	return nil
}

type question struct {
	Type         string          `json:"type"`
	Instructions json.RawMessage `json:"instructions"`
	Criteria     json.RawMessage `json:"criteria"`
}

func questionsOf(req decideRequest) map[string]question {
	var qs map[string]question
	_ = json.Unmarshal(req.raw["questions"], &qs)
	return qs
}

// asText đổi một giá trị System One (chuỗi, object, mảng) thành chữ: chuỗi giữ
// nguyên, còn lại là JSON của nó. Google và OpenAI chỉ nhận chữ ở các chỗ này;
// tài liệu Google dặn tự chuyển state dạng object thành chuỗi JSON.
func asText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(bytes.TrimSpace(raw))
}

func encodeGoogle(req decideRequest, upstreamModel string) (payload, error) {
	if err := noImages(req, "Google Decisions"); err != nil {
		return payload{}, err
	}
	qs := map[string]any{}
	for name, q := range questionsOf(req) {
		out := map[string]any{"type": q.Type, "instructions": asText(q.Instructions)}
		switch q.Type {
		case "noul":
			var c map[string]json.RawMessage
			if json.Unmarshal(q.Criteria, &c) == nil && c != nil {
				gc := map[string]string{}
				if v, ok := c["true"]; ok && string(v) != "null" {
					gc["true_description"] = asText(v)
				}
				if v, ok := c["false"]; ok && string(v) != "null" {
					gc["false_description"] = asText(v)
				}
				if len(gc) > 0 {
					out["criteria"] = gc
				}
			}
		case "choice":
			var c map[string]json.RawMessage
			_ = json.Unmarshal(q.Criteria, &c)
			gc := map[string]string{}
			for k, v := range c {
				gc[k] = asText(v)
			}
			out["criteria"] = gc
		case "score":
			var c []json.RawMessage
			_ = json.Unmarshal(q.Criteria, &c)
			levels := make([]string, len(c))
			for i, v := range c {
				levels[i] = asText(v)
			}
			out["criteria"] = levels
		default:
			return payload{}, &localError{fmt.Sprintf("Google Decisions không có câu hỏi kiểu %q", q.Type)}
		}
		qs[name] = out
	}
	body, err := json.Marshal(map[string]any{
		"model": upstreamModel, "input": asText(req.raw["state"]), "questions": qs,
	})
	return payload{body: body, contentType: "application/json"}, err
}

// decodeGoogle: câu trả lời đã khoá theo mã câu hỏi như System One; chỉ đổi
// usage và bỏ confidence của câu noul (System One không có).
func decodeGoogle(data []byte) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	var answers map[string]map[string]json.RawMessage
	if err := json.Unmarshal(top["answers"], &answers); err != nil {
		return nil, err
	}
	for _, a := range answers {
		if string(a["type"]) == `"noul"` {
			delete(a, "confidence")
		}
	}
	var u map[string]json.RawMessage
	_ = json.Unmarshal(top["usage"], &u)
	usage := map[string]json.RawMessage{}
	if v, ok := u["total_input_tokens"]; ok {
		usage["input_tokens"] = v
	}
	if v, ok := u["total_output_tokens"]; ok {
		usage["output_tokens"] = v
	}
	out := map[string]any{"answers": answers, "usage": usage, "model": ""}
	return json.Marshal(out)
}

// ---- OpenAI ----

func encodeOpenAI(req decideRequest, upstreamModel string) (payload, error) {
	if err := noImages(req, "OpenAI Decisions"); err != nil {
		return payload{}, err
	}
	qs := questionsOf(req)
	names := make([]string, 0, len(qs))
	for n := range qs {
		names = append(names, n)
	}
	sort.Strings(names)
	list := make([]map[string]any, 0, len(qs))
	for _, name := range names {
		q := qs[name]
		instr := asText(q.Instructions)
		out := map[string]any{"name": name}
		switch q.Type {
		case "noul":
			// Predicate không có ô tiêu chí: ghép tiêu chí đúng/sai vào câu.
			var c map[string]json.RawMessage
			if json.Unmarshal(q.Criteria, &c) == nil {
				if v, ok := c["true"]; ok && string(v) != "null" {
					instr += "\nTrue means: " + asText(v)
				}
				if v, ok := c["false"]; ok && string(v) != "null" {
					instr += "\nFalse means: " + asText(v)
				}
			}
			out["type"] = "predicate"
		case "choice":
			var c map[string]json.RawMessage
			_ = json.Unmarshal(q.Criteria, &c)
			keys := make([]string, 0, len(c))
			for k := range c {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			choices := make([]map[string]any, 0, len(keys))
			for _, k := range keys {
				ch := map[string]any{"value": k}
				if d := asText(c[k]); d != "" && d != "null" {
					ch["description"] = d
				}
				choices = append(choices, ch)
			}
			out["type"], out["choices"] = "choice", choices
		case "score":
			var c []json.RawMessage
			_ = json.Unmarshal(q.Criteria, &c)
			levels := make([]map[string]string, len(c))
			for i, v := range c {
				levels[i] = map[string]string{"label": asText(v)}
			}
			out["type"], out["levels"] = "score", levels
		default:
			return payload{}, &localError{fmt.Sprintf("OpenAI Decisions không có câu hỏi kiểu %q", q.Type)}
		}
		out["instructions"] = instr
		list = append(list, out)
	}
	body, err := json.Marshal(map[string]any{
		"model": upstreamModel, "input": openAIInput(req.raw["state"]), "questions": list,
	})
	return payload{body: body, contentType: "application/json"}, err
}

// openAIInput: object hay mảng object đi bằng phần input_json (giới hạn của
// OpenAI: object hoặc mảng object); chữ và mọi thứ khác đi bằng chữ.
func openAIInput(state json.RawMessage) any {
	var obj map[string]json.RawMessage
	var objs []map[string]json.RawMessage
	if json.Unmarshal(state, &obj) == nil || (json.Unmarshal(state, &objs) == nil && len(objs) > 0) {
		return []any{map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "input_json", "data": json.RawMessage(state)},
		}}}
	}
	return asText(state)
}

type openAIAnswer struct {
	Type          string          `json:"type"`
	Name          *string         `json:"name"`
	Probability   float64         `json:"probability"`
	Choice        json.RawMessage `json:"choice"`
	Score         float64         `json:"score"`
	Confidence    float64         `json:"confidence"`
	Probabilities []struct {
		Value       json.RawMessage `json:"value"`
		Label       string          `json:"label"`
		Probability float64         `json:"probability"`
	} `json:"probabilities"`
}

// decodeOpenAI đổi mảng câu trả lời về object khoá theo mã câu hỏi. Câu score
// lấy legend từ tiêu chí của chính request, như System One trả.
func decodeOpenAI(data []byte, req decideRequest) ([]byte, error) {
	var top struct {
		Answers []openAIAnswer             `json:"answers"`
		Usage   map[string]json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	qs := questionsOf(req)
	names := make([]string, 0, len(qs))
	for n := range qs {
		names = append(names, n)
	}
	sort.Strings(names)
	answers := map[string]any{}
	for i, a := range top.Answers {
		name := ""
		if a.Name != nil {
			name = *a.Name
		} else if i < len(names) {
			name = names[i]
		}
		switch a.Type {
		case "refusal":
			return nil, &refusalError{question: name}
		case "predicate":
			answers[name] = map[string]any{"type": "noul", "noul": a.Probability}
		case "choice":
			probs := map[string]float64{}
			for _, p := range a.Probabilities {
				probs[asText(p.Value)] = p.Probability
			}
			answers[name] = map[string]any{"type": "choice", "choice": asText(a.Choice),
				"confidence": a.Confidence, "probabilities": probs}
		case "score":
			var crit []json.RawMessage
			_ = json.Unmarshal(qs[name].Criteria, &crit)
			legend := map[string]json.RawMessage{}
			probs := map[string]float64{}
			for _, p := range a.Probabilities {
				k := asText(p.Value)
				probs[k] = p.Probability
				if idx, err := strconv.Atoi(k); err == nil && idx >= 0 && idx < len(crit) {
					legend[k] = crit[idx]
				} else {
					legend[k] = mustJSON(p.Label)
				}
			}
			answers[name] = map[string]any{"type": "score", "score": a.Score, "confidence": a.Confidence,
				"legend": legend, "probabilities": probs}
		default:
			return nil, fmt.Errorf("OpenAI trả câu trả lời kiểu %q", a.Type)
		}
	}
	usage := map[string]json.RawMessage{}
	for _, k := range []string{"input_tokens", "output_tokens"} {
		if v, ok := top.Usage[k]; ok {
			usage[k] = v
		}
	}
	return json.Marshal(map[string]any{"model": "", "answers": answers, "usage": usage})
}

// refusalError: model của OpenAI từ chối trả lời một câu. System One không có
// kiểu câu trả lời này, và trả nguyên thì SDK chính chủ đọc lỗi.
type refusalError struct{ question string }

func (e *refusalError) Error() string {
	return fmt.Sprintf("model từ chối trả lời câu %s", e.question)
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
