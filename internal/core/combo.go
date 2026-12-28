package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/combo"
	"github.com/nguyenha935/manager-key-pro/internal/plugin"
	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// pluginOwner là owned_by CPA ghi cho combo mà plugin này đăng ký.
const pluginOwner = "manager-key-pro"

// comboNguồn gộp hai nguồn combo cho đường tính tiền: kho của MKP trước, rồi tới plugin
// model-router khi máy chạy cả hai.
type comboNguồn struct {
	kho    *combo.Store
	router *combo.Router
}

func (c comboNguồn) Targets(model string) []string {
	if c.kho.Owns(model) {
		return c.kho.Targets(model)
	}
	return c.router.Targets(model)
}

func (c comboNguồn) Owns(model string) bool { return c.kho.Owns(model) }

// comboĐãGỡ nói tên này còn nằm trong danh sách model của CPA chỉ vì một combo đã tắt hoặc đã xoá:
// CPA chỉ hỏi lại danh sách của plugin khi nạp lại cấu hình. Combo cùng tên của model-router vẫn
// đang phục vụ thì tên ấy còn dùng được. owner là owned_by của tên ấy trong danh sách.
func (a *App) comboĐãGỡ(model, owner string) bool {
	if owner != pluginOwner || a.Combo.Owns(model) {
		return false
	}
	return len(a.comboRouter.Targets(combo.BaseName(model))) == 0
}

// chờLuồngCombo là thời gian tối đa lúc tắt hẳn chờ các luồng combo dừng.
const chờLuồngCombo = 5 * time.Second

// hostCombo gọi ngược CPA cho đúng một lượt gọi của khách.
type hostCombo struct {
	call       func(method string, request any) ([]byte, error)
	callbackID string
	streamID   string
	// bịHuỷ nói lượt gọi đích gần nhất hỏng vì bị huỷ, xem Gone.
	bịHuỷ bool
}

// lỗiHost giữ nguyên câu chữ và mã HTTP của CPA: bộ chạy combo quyết định theo hai thứ ấy, và
// khách nhận đúng câu ấy.
func lỗiHost(err error) error {
	var h *plugin.HostError
	if errors.As(err, &h) {
		return &combo.Error{Status: h.HTTPStatus, Code: h.Code, Message: strings.TrimSpace(h.Message)}
	}
	return &combo.Error{Message: err.Error()}
}

func gọiHost[T any](h *hostCombo, method string, request any) (T, error) {
	var out T
	raw, err := h.call(method, request)
	if err != nil {
		err = lỗiHost(err)
		var e *combo.Error
		h.bịHuỷ = errors.As(err, &e) && e.Status == 499 || strings.Contains(err.Error(), "context canceled")
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, &combo.Error{Message: fmt.Sprintf("decode %s response: %v", method, err)}
	}
	return out, nil
}

type callKèmMã struct {
	combo.Call
	HostCallbackID string `json:"host_callback_id"`
}

func (h *hostCombo) Execute(c combo.Call) (combo.Reply, error) {
	return gọiHost[combo.Reply](h, "host.model.execute", callKèmMã{c, h.callbackID})
}

func (h *hostCombo) StartStream(c combo.Call) (combo.Stream, error) {
	return gọiHost[combo.Stream](h, "host.model.execute_stream", callKèmMã{c, h.callbackID})
}

func (h *hostCombo) ReadStream(id string) (combo.Chunk, error) {
	return gọiHost[combo.Chunk](h, "host.model.stream_read", map[string]string{"stream_id": id})
}

// đãĐóng nói CPA đã tự dọn lượt gọi này: khách bỏ, hoặc CPA đang tắt.
func đãĐóng(err error) bool { return strings.Contains(err.Error(), "is closed") }

func (h *hostCombo) CloseStream(id string) {
	if _, err := h.call("host.model.stream_close", map[string]string{"stream_id": id}); err != nil && !đãĐóng(err) {
		log.Printf("[mkp] combo: đóng luồng của model: %v", err)
	}
}

func (h *hostCombo) Emit(payload []byte) error {
	_, err := h.call("host.stream.emit", map[string]any{"stream_id": h.streamID, "payload": payload})
	if err != nil {
		return lỗiHost(err)
	}
	return nil
}

func (h *hostCombo) CloseOut(message string) {
	if _, err := h.call("host.stream.close", map[string]string{"stream_id": h.streamID, "error": message}); err != nil && !đãĐóng(err) {
		log.Printf("[mkp] combo: đóng luồng của khách: %v", err)
	}
}

// Gone hỏi CPA khách còn đó không. Nhóm lời gọi đã bị đóng là khách đã đi. CPA quá cũ để biết câu
// hỏi này thì chỉ còn dấu của lượt gọi vừa bị huỷ.
func (h *hostCombo) Gone() bool {
	raw, err := h.call("host.context.done", map[string]string{"host_callback_id": h.callbackID})
	if err != nil {
		return đãĐóng(err) || h.bịHuỷ
	}
	var out struct {
		Done bool `json:"done"`
	}
	return json.Unmarshal(raw, &out) == nil && out.Done
}

// executorCall là thân của executor.execute và executor.execute_stream.
type executorCall struct {
	Model           string
	Format          string
	SourceFormat    string
	Alt             string
	Headers         http.Header
	Query           url.Values
	OriginalRequest []byte
	Payload         []byte
	Metadata        map[string]any
	StreamID        string `json:"stream_id"`
	HostCallbackID  string `json:"host_callback_id"`
}

// request dựng lượt gọi combo từ thân CPA gửi. Lấy thân GỐC của khách: Payload đã bị CPA áp luật
// payload và mức suy luận theo tên combo, mà lượt gọi đích sẽ áp lại lần nữa.
func (c executorCall) request() combo.Request {
	body, protocol := c.OriginalRequest, combo.Protocol(c.SourceFormat)
	if len(body) == 0 {
		body = c.Payload
		if f := combo.Protocol(c.Format); f != "" {
			protocol = f
		}
	}
	if protocol == "" {
		if protocol = combo.ProtocolOf(body); protocol == "" {
			protocol = "openai"
		}
	}
	exit := combo.Protocol(c.SourceFormat)
	if exit == "" {
		exit = protocol
	}
	return combo.Request{Model: c.tênKháchGọi(), Body: body, EntryProtocol: protocol, ExitProtocol: exit,
		Headers: c.Headers, Query: c.Query, Alt: c.Alt, CallerScope: chuỗi(c.Metadata, "caller_scope")}
}

// mãRequest là mã của request gốc: vé phạm vi do cổng nhận ký thắng, thiếu vé thì lấy mã CPA gửi.
func (c executorCall) mãRequest() string {
	if vé, ok := request.ParseScope(c.Headers); ok {
		return vé.RequestID
	}
	return chuỗi(c.Metadata, "request_id")
}

func chuỗi(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

// tênKháchGọi trả lại hậu tố mức suy luận mà CPA đã cắt khỏi Model của một tên đã đăng ký, và giải
// tên nguỵ trang.
func (c executorCall) tênKháchGọi() string {
	name, _ := request.Uncloak(strings.TrimSpace(c.Model))
	asked, _ := request.Uncloak(chuỗi(c.Metadata, "requested_model"))
	if base := combo.BaseName(asked); base != asked && strings.EqualFold(base, name) {
		return asked
	}
	return name
}

func (h *Handlers) hostCombo(c executorCall) *hostCombo {
	call := h.App.HostCall
	if call == nil {
		call = plugin.HostRPC
	}
	return &hostCombo{call: call, callbackID: c.HostCallbackID, streamID: c.StreamID}
}

// lỗiCombo dựng câu trả lời lỗi của executor.
func lỗiCombo(err error) []byte {
	e := &combo.Error{}
	if !errors.As(err, &e) {
		e.Message = err.Error()
	}
	code := e.Code
	if code == "" {
		code = "executor_error"
	}
	return fail(code, e.Message, e.Status)
}

func (h *Handlers) nhậnCombo(payload []byte) (executorCall, []byte) {
	var c executorCall
	if !h.ready() {
		return c, fail("not_ready", "manager-key-pro is not ready", http.StatusServiceUnavailable)
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return c, fail("executor_error", "decode executor request: "+err.Error(), http.StatusBadGateway)
	}
	// Thiếu mã này thì lượt gọi đích chạy ngoài lượt gọi của khách: khách ngắt không dừng được nó,
	// và bản ghi mức dùng của nó không ghép về đâu.
	if c.HostCallbackID == "" {
		return c, fail("executor_error", "host_callback_id is required", http.StatusBadGateway)
	}
	return c, nil
}

// ExecutorExecute chạy một combo cho lượt gọi không phải luồng.
func (h *Handlers) ExecutorExecute(payload []byte) ([]byte, error) {
	c, lỗi := h.nhậnCombo(payload)
	if lỗi != nil {
		return lỗi, nil
	}
	out, err := h.App.Combo.Execute(c.request(), h.hostCombo(c), h.App.Engine.ComboRun(c.mãRequest()))
	if err != nil {
		return lỗiCombo(err), nil
	}
	return ok(map[string]any{"Payload": out.Body, "Headers": out.Headers})
}

// ExecutorExecuteStream chạy một combo cho lượt gọi dạng luồng.
func (h *Handlers) ExecutorExecuteStream(payload []byte) ([]byte, error) {
	c, lỗi := h.nhậnCombo(payload)
	if lỗi != nil {
		return lỗi, nil
	}
	if strings.TrimSpace(c.StreamID) == "" {
		return fail("executor_error", "stream_id is required for executor.execute_stream", http.StatusBadGateway), nil
	}
	headers, err := h.App.Combo.Stream(&h.luồng, c.request(), h.hostCombo(c),
		h.App.Engine.ComboRun(c.mãRequest()))
	if err != nil {
		return lỗiCombo(err), nil
	}
	return ok(map[string]any{"headers": headers})
}

// ExecutorCountTokens từ chối đếm token cho một combo: CPA không có đường nào để đếm hộ theo đích.
func (h *Handlers) ExecutorCountTokens() ([]byte, error) {
	return fail("model_route_count_tokens_unsupported",
		"count_tokens is not supported for a combo", http.StatusNotImplemented), nil
}

// ModelRoute nhận những lượt gọi tên combo đang bật. CPA hỏi hàm này cho MỌI request, nên nó chỉ
// đọc tên model và ảnh chụp trong bộ nhớ.
func (h *Handlers) ModelRoute(payload []byte) ([]byte, error) {
	if h.ready() {
		name, _ := request.Uncloak(combo.RequestedModel(payload))
		if h.App.Combo.Owns(name) {
			return okRaw(`{"Handled":true,"TargetKind":"self","Reason":"manager-key-pro:combo"}`)
		}
	}
	return okRaw(`{"Handled":false}`)
}

// modelInfo là phần của pluginapi.ModelInfo cần khai cho một combo.
type modelInfo struct {
	ID, Object, OwnedBy, DisplayName, Name, Description string
	// UserDefined giữ nguyên mức suy luận khách gửi: thiếu nó CPA cắt đi vì tưởng model không có.
	UserDefined bool
}

// ModelRegister khai các combo đang bật để chúng có mặt trong mọi dạng danh sách model của CPA.
func (h *Handlers) ModelRegister() ([]byte, error) {
	models := []modelInfo{}
	if h.ready() {
		for _, c := range h.App.Combo.Book().All() {
			if c.Enabled {
				models = append(models, modelInfo{ID: c.Alias, Object: "model", OwnedBy: pluginOwner,
					DisplayName: c.Alias, Name: c.Alias, Description: "Manager Key Pro combo", UserDefined: true})
			}
		}
	}
	return ok(map[string]any{"Provider": pluginOwner, "Models": models})
}
