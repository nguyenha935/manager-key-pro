package live

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Versions là các phiên bản API mà đường Live nhận. Google mở đường này ở cả
// v1beta lẫn v1alpha; v1alpha còn có BidiGenerateContentConstrained cho token
// tạm thời, thứ plugin chưa phát hành nên không nhận.
var Versions = []string{"v1beta", "v1alpha"}

// Path là đường khách gọi cho một phiên bản, đúng đường của Google.
func Path(version string) string {
	return "/ws/google.ai.generativelanguage." + version + ".GenerativeService.BidiGenerateContent"
}

// Routes là mọi đường cổng người dùng phải nhận: đúng đường của Google, cả
// dạng có tiền tố phiên bản mà thư viện Gemini dựng khi base URL của nó kết
// bằng /v1beta.
func Routes() []string {
	out := make([]string, 0, 2*len(Versions))
	for _, v := range Versions {
		out = append(out, Path(v), "/"+v+Path(v))
	}
	return out
}

// versionOf đọc phiên bản API từ đường dẫn, false khi không phải đường Live.
func versionOf(path string) (string, bool) {
	for _, v := range Versions {
		if strings.HasSuffix(path, Path(v)) {
			return v, true
		}
	}
	return "", false
}

// endpoint dựng địa chỉ WebSocket của nhà cung cấp từ base-url của khối.
func endpoint(base, version string) (string, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		base = defaultBase
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("base-url %q không đọc được", base)
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("base-url %q không phải http hay https", base)
	}
	u.Path = strings.TrimRight(u.Path, "/") + Path(version)
	u.RawQuery = ""
	return u.String(), nil
}

// setupMsg là khung đầu tiên khách gửi.
type setupMsg struct {
	// raw giữ nguyên mọi trường của setup để viết lại đúng một trường model.
	raw map[string]json.RawMessage
	// model là tên khách gọi, đã bỏ tiền tố "models/".
	model string
	// handle là handle nối lại phiên khách gửi, rỗng khi phiên mới.
	handle string
}

// parseSetup đọc khung setup. Khung đầu không phải setup, hay setup không có
// model, là lỗi của khách.
func parseSetup(data []byte) (setupMsg, error) {
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(data, &outer); err != nil {
		return setupMsg{}, errors.New("khung đầu tiên phải là JSON")
	}
	body, ok := outer["setup"]
	if !ok {
		return setupMsg{}, errors.New("khung đầu tiên phải là setup")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		return setupMsg{}, errors.New("setup phải là một đối tượng")
	}
	var model string
	if err := json.Unmarshal(raw["model"], &model); err != nil {
		return setupMsg{}, errors.New("setup thiếu model")
	}
	model = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(model), "models/"))
	if model == "" {
		return setupMsg{}, errors.New("setup thiếu model")
	}
	var resume struct {
		Handle string `json:"handle"`
	}
	for _, k := range []string{"sessionResumption", "session_resumption"} {
		if r, ok := raw[k]; ok {
			_ = json.Unmarshal(r, &resume)
		}
	}
	return setupMsg{raw: raw, model: model, handle: strings.TrimSpace(resume.Handle)}, nil
}

// pointsAway nói setup trỏ tới một thứ có sẵn trong tài khoản Google nào đó: tệp, bộ nhớ
// đệm, hay phiên cũ. Khi ấy câu "permission denied" có khi nói về thứ đó chứ không về
// khoá, xem extraprov.VerdictOf.
func (m setupMsg) pointsAway() bool {
	if m.handle != "" {
		return true
	}
	for _, v := range m.raw {
		if bytes.Contains(v, []byte(`"fileUri"`)) || bytes.Contains(v, []byte(`"file_uri"`)) {
			return true
		}
	}
	return m.raw["cachedContent"] != nil || m.raw["cached_content"] != nil
}

// forUpstream viết lại setup với tên gửi nhà cung cấp. Chỉ trường model đổi.
func (m setupMsg) forUpstream(upstream string) ([]byte, error) {
	raw := make(map[string]json.RawMessage, len(m.raw))
	for k, v := range m.raw {
		raw[k] = v
	}
	name, err := json.Marshal("models/" + upstream)
	if err != nil {
		return nil, err
	}
	raw["model"] = name
	return json.Marshal(map[string]any{"setup": raw})
}

// Ba loại khung khách gửi sau setup.
const (
	clientOther = iota
	// clientInput là nội dung mở hoặc tiếp một lượt.
	clientInput
	// clientSetup là setup thứ hai: một phiên chỉ có một setup, và setup thứ
	// hai đổi được model giữa phiên, tức lách được giá và danh sách model của
	// key.
	clientSetup
)

// clientFrame đọc các khoá cấp trên của một khung khách, nil khi không đọc được.
//
// JSON của protobuf nhận cả clientContent lẫn client_content, nên hai lối viết
// được quy về một ở đây. Chỉ đọc một lối thì đổi tên khoá là phần chữ khách gửi
// không ai đếm.
func clientFrame(data []byte) map[string]json.RawMessage {
	var outer map[string]json.RawMessage
	if json.Unmarshal(data, &outer) != nil {
		return nil
	}
	for snake, camel := range map[string]string{
		"client_content": "clientContent", "realtime_input": "realtimeInput", "tool_response": "toolResponse",
	} {
		if v, ok := outer[snake]; ok {
			outer[camel] = v
		}
	}
	return outer
}

// classifyClient phân loại một khung của khách theo khoá cấp trên của nó.
// Khung không đọc được để nhà cung cấp tự trả lời.
func classifyClient(data []byte) int {
	outer := clientFrame(data)
	if _, ok := outer["setup"]; ok {
		return clientSetup
	}
	for _, k := range []string{"clientContent", "realtimeInput", "toolResponse"} {
		if _, ok := outer[k]; ok {
			return clientInput
		}
	}
	return clientOther
}

// inputBody là thân ghi vào hàng request của một lượt mở bằng nội dung của
// khách. Âm thanh và hình ảnh không lưu: base64 vô nghĩa với người đọc log.
func inputBody(data []byte) []byte {
	if _, ok := clientFrame(data)["realtimeInput"]; ok {
		return []byte(`{"realtimeInput":"âm thanh hoặc hình ảnh trực tiếp, không lưu"}`)
	}
	return data
}

// inputChars đếm ký tự CHỮ khách gửi trong một khung: text là lời nhắn và chữ
// trực tiếp, tool là kết quả công cụ. Âm thanh và hình ảnh không đếm, vì Google
// chỉ tính phần có tiếng nói và plugin không biết phần ấy dài bao nhiêu.
func inputChars(data []byte) (text, tool int64) {
	outer := clientFrame(data)
	var content struct {
		Turns []struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"turns"`
	}
	var live struct {
		Text string `json:"text"`
	}
	// Khung lạ thì phần đọc được vẫn đếm, phần còn lại là 0.
	_ = json.Unmarshal(outer["clientContent"], &content)
	_ = json.Unmarshal(outer["realtimeInput"], &live)
	n := utf8.RuneCountInString(live.Text)
	for _, t := range content.Turns {
		for _, p := range t.Parts {
			n += utf8.RuneCountInString(p.Text)
		}
	}
	return int64(n), toolChars(outer["toolResponse"])
}

// toolChars đo lời gọi và kết quả công cụ như mọi thân request khác: tệp dán base64
// không phải chữ. Viết lại JSON trước khi đo, vì trình khách viết "\u00e0" cho "à" thì
// cùng một câu dài gấp đôi.
func toolChars(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || v == nil {
		return 0
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return 0
	}
	return tokens.MeasureBody(bytes.TrimSpace(b.Bytes())).Chars
}

// modalityCount là một dòng tách theo phương thức của usageMetadata.
type modalityCount struct {
	Modality   string `json:"modality"`
	TokenCount int64  `json:"tokenCount"`
}

// usageMetadata là lời khai của một lượt. Live gọi phần ra là
// responseTokenCount; candidatesTokenCount chỉ đọc khi không có nó.
type usageMetadata struct {
	PromptTokenCount        int64           `json:"promptTokenCount"`
	CachedContentTokenCount int64           `json:"cachedContentTokenCount"`
	ResponseTokenCount      int64           `json:"responseTokenCount"`
	CandidatesTokenCount    int64           `json:"candidatesTokenCount"`
	ToolUsePromptTokenCount int64           `json:"toolUsePromptTokenCount"`
	ThoughtsTokenCount      int64           `json:"thoughtsTokenCount"`
	TotalTokenCount         int64           `json:"totalTokenCount"`
	PromptTokensDetails     []modalityCount `json:"promptTokensDetails"`
	ResponseTokensDetails   []modalityCount `json:"responseTokensDetails"`
}

func (u usageMetadata) response() int64 {
	if u.ResponseTokenCount > 0 {
		return u.ResponseTokenCount
	}
	return u.CandidatesTokenCount
}

// serverMsg là những gì plugin cần đọc ở một khung của nhà cung cấp. Phần
// nội dung để thô: chỉ cần biết nó có mặt, không cần giải âm thanh.
type serverMsg struct {
	SetupComplete json.RawMessage `json:"setupComplete"`
	ServerContent *struct {
		ModelTurn           json.RawMessage `json:"modelTurn"`
		TurnComplete        bool            `json:"turnComplete"`
		OutputTranscription *struct {
			Text string `json:"text"`
		} `json:"outputTranscription"`
	} `json:"serverContent"`
	ToolCall                json.RawMessage `json:"toolCall"`
	UsageMetadata           *usageMetadata  `json:"usageMetadata"`
	SessionResumptionUpdate *struct {
		NewHandle string `json:"newHandle"`
		Resumable bool   `json:"resumable"`
	} `json:"sessionResumptionUpdate"`
}

func parseServer(data []byte) (serverMsg, bool) {
	var m serverMsg
	if err := json.Unmarshal(data, &m); err != nil {
		return serverMsg{}, false
	}
	return m, true
}

// startsTurn nói khung có thể MỞ một lượt của model: một phần câu trả lời hay
// một lời gọi công cụ. Chỉ khung ấy mới làm một lượt thành "khách đã nhận nội
// dung", tức có tiền.
//
// Lời đọc thì không: nó là bản chữ của âm thanh đã gửi và có thể tới sau
// turnComplete. Khách để mic mở thì gói âm thanh kế tiếp đã mở lượt mới, nên lời
// đọc muộn của lượt cũ rơi vào một lượt model chưa nói gì.
func (m serverMsg) startsTurn() bool {
	if t := bytes.TrimSpace(m.ToolCall); len(t) > 0 && !bytes.Equal(t, []byte("null")) {
		return true
	}
	if m.ServerContent == nil {
		return false
	}
	t := bytes.TrimSpace(m.ServerContent.ModelTurn)
	return len(t) > 0 && !bytes.Equal(t, []byte("null"))
}

func (m serverMsg) turnComplete() bool { return m.ServerContent != nil && m.ServerContent.TurnComplete }

// audioTokensPerSecond là số token Google tính cho một giây âm thanh của Live.
const audioTokensPerSecond = 25

// output đo phần model đã gửi trong khung: mili giây âm thanh và số ký tự chữ.
//
// Lời gọi công cụ và mã chạy được là chữ model sinh ra, nên cũng được đếm.
// Lời đọc (outputTranscription) không tính: nó là bản chữ của chính âm thanh ấy.
func (m serverMsg) output() (audioMs, chars int64) {
	chars = toolChars(m.ToolCall)
	if m.ServerContent == nil {
		return 0, chars
	}
	var turn struct {
		Parts []struct {
			Text       string `json:"text"`
			InlineData struct {
				MimeType string `json:"mimeType"`
				Data     string `json:"data"`
			} `json:"inlineData"`
			ExecutableCode struct {
				Code string `json:"code"`
			} `json:"executableCode"`
		} `json:"parts"`
	}
	if json.Unmarshal(m.ServerContent.ModelTurn, &turn) != nil {
		return 0, chars
	}
	for _, p := range turn.Parts {
		chars += int64(utf8.RuneCountInString(p.Text) + utf8.RuneCountInString(p.ExecutableCode.Code))
		if rate := pcmRate(p.InlineData.MimeType); rate > 0 {
			// PCM 16 bit một kênh: hai byte một mẫu.
			bytes := int64(base64.StdEncoding.DecodedLen(len(p.InlineData.Data)))
			audioMs += bytes * 1000 / (rate * 2)
		}
	}
	return audioMs, chars
}

// pcmRate đọc tần số lấy mẫu của "audio/pcm;rate=24000", 0 khi không phải PCM.
func pcmRate(mime string) int64 {
	kind, params, _ := strings.Cut(strings.ToLower(mime), ";")
	if strings.TrimSpace(kind) != "audio/pcm" {
		return 0
	}
	for _, p := range strings.Split(params, ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(p), "rate="); ok {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}
	return 24000
}

func (m serverMsg) transcript() string {
	if m.ServerContent == nil || m.ServerContent.OutputTranscription == nil {
		return ""
	}
	return m.ServerContent.OutputTranscription.Text
}

func (m serverMsg) resumeHandle() string {
	if u := m.SessionResumptionUpdate; u != nil && u.Resumable {
		return strings.TrimSpace(u.NewHandle)
	}
	return ""
}

// maxCloseReason là trần lý do của khung đóng: tải 125 byte trừ hai byte mã.
const maxCloseReason = 123

// trimReason cắt lý do đóng về trần của giao thức, không cắt giữa một ký tự.
func trimReason(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxCloseReason {
		return s
	}
	cut := maxCloseReason
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// closeOf đọc mã và lý do của một lần đóng. Kết nối đứt không có khung đóng
// thì mã là -1.
func closeOf(err error) (websocket.StatusCode, string) {
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		return ce.Code, ce.Reason
	}
	return -1, ""
}

// forwardable trả mã đóng gửi được cho bên kia: 1005 và 1006 chỉ để báo, giao
// thức cấm gửi chúng.
func forwardable(code websocket.StatusCode) websocket.StatusCode {
	switch {
	case code == websocket.StatusNoStatusRcvd:
		return websocket.StatusNormalClosure
	case code < websocket.StatusNormalClosure, code == websocket.StatusAbnormalClosure:
		return websocket.StatusInternalError
	}
	return code
}

// statusOfClose quy một mã đóng của nhà cung cấp về mã HTTP tương đương, để
// hàng request mang đúng mã lỗi như mọi lượt gọi hỏng khác.
func statusOfClose(code websocket.StatusCode) int {
	switch code {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway:
		return 502
	case websocket.StatusInvalidFramePayloadData:
		return 400
	case websocket.StatusPolicyViolation:
		return 403
	case websocket.StatusMessageTooBig:
		return 413
	case websocket.StatusTryAgainLater:
		return 503
	}
	return 502
}

// closeOfStatus là mã đóng gửi khách cho một lần từ chối mang mã HTTP.
func closeOfStatus(status int) websocket.StatusCode {
	switch {
	case status == 503 || status == 529:
		return websocket.StatusTryAgainLater
	case status == 400 || status == 422:
		return websocket.StatusInvalidFramePayloadData
	case status >= 400 && status < 500:
		return websocket.StatusPolicyViolation
	}
	return websocket.StatusInternalError
}

// modalities viết một bảng tách theo phương thức, ví dụ "TEXT 306 + AUDIO 222".
func modalities(list []modalityCount) string {
	parts := make([]string, 0, len(list))
	for _, m := range list {
		if m.TokenCount > 0 {
			parts = append(parts, m.Modality+" "+strconv.FormatInt(m.TokenCount, 10))
		}
	}
	return strings.Join(parts, " + ")
}

// usageNote là ghi chú đi vào dòng chốt của mỗi lượt: số token theo phương
// thức. Bảng giá hiện có MỘT giá vào và MỘT giá ra cho mỗi model, trong khi
// Google tính âm thanh đắt hơn chữ; ghi chú này để phần âm thanh nhìn thấy được
// trên sổ, không phải đoán.
func usageNote(u usageMetadata) string {
	in, out := modalities(u.PromptTokensDetails), modalities(u.ResponseTokensDetails)
	if in == "" && out == "" {
		return ""
	}
	note := "Gemini Live"
	if in != "" {
		note += ", vào " + in
	}
	if out != "" {
		note += ", ra " + out
	}
	return note
}
