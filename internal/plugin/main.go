// Package plugin là cổng ABI của CPA. Nó chỉ làm một việc: nhận lời gọi từ
// host qua cgo, giải mã tên phương thức, rồi chuyển tiếp sang Handlers do phần
// lõi cài đặt. Không có nghiệp vụ nào nằm ở đây.
package plugin

/*
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_host_free_fn)(void*, size_t);

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	cliproxy_host_call_fn call;
	cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

extern int cliproxyPluginCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void cliproxyPluginFree(void*, size_t);
extern void cliproxyPluginShutdown(void);

static const cliproxy_host_api* stored_host;

static void store_host_api(const cliproxy_host_api* host) {
	stored_host = host;
}

// host_call forwards one RPC to the host. Returns non-zero when the host API is
// missing (plugin loaded without a host, i.e. tests) or the call itself failed.
static int host_call(const char* method, const uint8_t* req, size_t len, cliproxy_buffer* out) {
	if (stored_host == NULL || stored_host->call == NULL) {
		return 1;
	}
	return stored_host->call(stored_host->host_ctx, method, req, len, out);
}

static void host_release(void* ptr, size_t len) {
	if (stored_host != NULL && stored_host->free_buffer != NULL) {
		stored_host->free_buffer(ptr, len);
	}
}

static int host_available(void) {
	return (stored_host != NULL && stored_host->call != NULL) ? 1 : 0;
}
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"log"
	"unsafe"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
)

const abiVersion uint32 = 1

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil {
		return 1
	}
	C.store_host_api(host)
	plugin.abi_version = C.uint32_t(abiVersion)
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, requestLen C.size_t, response *C.cliproxy_buffer) C.int {
	if response != nil {
		response.ptr = nil
		response.len = 0
	}
	// Panicking here would take the whole host down, so recover and log.
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[mkp] panic in %s: %v", C.GoString(method), rec)
			writeResponse(response, errorEnvelope("plugin_error", "internal error"))
		}
	}()
	if method == nil {
		writeResponse(response, errorEnvelope("invalid_method", "method is required"))
		return 1
	}
	var payload []byte
	if request != nil && requestLen > 0 {
		payload = C.GoBytes(unsafe.Pointer(request), C.int(requestLen))
	}
	raw, errHandle := handleMethod(C.GoString(method), payload)
	if errHandle != nil {
		writeResponse(response, errorEnvelope("plugin_error", ngonngu.NhậtKý(errHandle.Error())))
		return 1
	}
	writeResponse(response, raw)
	return 0
}

// hostAvailable reports whether the host handed us a callable API. Unit tests load
// the package without a host, so every caller must tolerate false.
func hostAvailable() bool { return C.host_available() != 0 }

// hostRPC calls one host method and returns the raw result JSON out of the RPC
// envelope. The host owns the response buffer, so it is copied and released
// before returning — keeping the C memory alive past this call would leak on
// every panel refresh.
func hostRPC(method string, request any) ([]byte, error) {
	if !hostAvailable() {
		return nil, fmt.Errorf("host api unavailable")
	}
	payload := []byte("{}")
	if request != nil {
		encoded, errMarshal := json.Marshal(request)
		if errMarshal != nil {
			return nil, fmt.Errorf("marshal %s request: %w", method, errMarshal)
		}
		payload = encoded
	}
	cMethod := C.CString(method)
	defer C.free(unsafe.Pointer(cMethod))

	var out C.cliproxy_buffer
	rc := C.host_call(cMethod, (*C.uint8_t)(unsafe.Pointer(&payload[0])), C.size_t(len(payload)), &out)
	var raw []byte
	if out.ptr != nil {
		raw = C.GoBytes(out.ptr, C.int(out.len))
		C.host_release(out.ptr, out.len)
	}
	if rc != 0 {
		return nil, fmt.Errorf("host call %s failed (rc=%d)", method, int(rc))
	}
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			HTTPStatus int    `json:"http_status"`
		} `json:"error"`
	}
	if errUnmarshal := json.Unmarshal(raw, &env); errUnmarshal != nil {
		return nil, fmt.Errorf("decode %s envelope: %w", method, errUnmarshal)
	}
	if !env.OK {
		if env.Error != nil {
			return nil, &HostError{Method: method, Code: env.Error.Code,
				Message: env.Error.Message, HTTPStatus: env.Error.HTTPStatus}
		}
		return nil, fmt.Errorf("host %s returned not-ok", method)
	}
	return env.Result, nil
}

// HostError là lỗi host trả cho một lời gọi ngược, giữ nguyên câu chữ và mã HTTP của nó.
type HostError struct {
	Method, Code, Message string
	HTTPStatus            int
}

func (e *HostError) Error() string {
	return "host " + e.Method + ": " + e.Code + ": " + e.Message
}

// HostRPC là hostRPC mở ra cho phần lõi gọi ngược về host: "host.auth.list" cho
// danh mục, "host.auth.get" và "host.http.do" cho phép dò hạn mức, "host.model.*" và
// "host.stream.*" cho combo.
func HostRPC(method string, request any) ([]byte, error) { return hostRPC(method, request) }

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, size C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
	_ = size
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	if handlers == nil {
		return
	}
	if errClose := handlers.Shutdown(); errClose != nil {
		log.Printf("[mkp] shutdown: %v", errClose)
	}
}

// dispatch là bảng tra tên phương thức của host sang một phương thức của
// Handlers. Bảng dựng một lần lúc nạp gói, không dựng lại mỗi lời gọi:
// request.intercept_before chạy trên mọi request nên đây là đường nóng.
var dispatch = map[string]func(Handlers, []byte) ([]byte, error){
	"plugin.register": func(h Handlers, payload []byte) ([]byte, error) { return h.Register(payload) },
	// plugin.reconfigure PHẢI trả lại TRỌN VẸN envelope đăng ký y như
	// plugin.register. Đã chứng minh trên máy thật: trả kết quả rỗng làm host bỏ
	// toàn bộ capabilities (metadata không hợp lệ / không có capabilities) và từ
	// đó không hook nào được gọi nữa. Phần lõi cài Reconfigure bằng cách gọi lại
	// chính đường của Register, dùng RegistrationEnvelope dưới đây.
	"plugin.reconfigure":              func(h Handlers, payload []byte) ([]byte, error) { return h.Reconfigure(payload) },
	"plugin.quiesce":                  func(h Handlers, _ []byte) ([]byte, error) { return h.Quiesce() },
	"frontend_auth.authenticate":      func(h Handlers, payload []byte) ([]byte, error) { return h.Authenticate(payload) },
	"request.intercept_before":        func(h Handlers, payload []byte) ([]byte, error) { return h.InterceptBefore(payload) },
	"request.intercept_after":         func(h Handlers, payload []byte) ([]byte, error) { return h.InterceptAfter(payload) },
	"response.intercept_stream_chunk": func(h Handlers, payload []byte) ([]byte, error) { return h.StreamChunk(payload) },
	"response.intercept_after":        func(h Handlers, payload []byte) ([]byte, error) { return h.ResponseAfter(payload) },
	"request.complete":                func(h Handlers, payload []byte) ([]byte, error) { return h.Complete(payload) },
	"usage.handle":                    func(h Handlers, payload []byte) ([]byte, error) { return h.Usage(payload) },
	"scheduler.pick":                  func(h Handlers, payload []byte) ([]byte, error) { return h.SchedulerPick(payload) },
	"model.register":                  func(h Handlers, _ []byte) ([]byte, error) { return h.ModelRegister() },
	"model.route":                     func(h Handlers, payload []byte) ([]byte, error) { return h.ModelRoute(payload) },
	"executor.execute":                func(h Handlers, payload []byte) ([]byte, error) { return h.ExecutorExecute(payload) },
	"executor.execute_stream":         func(h Handlers, payload []byte) ([]byte, error) { return h.ExecutorExecuteStream(payload) },
	"executor.count_tokens":           func(h Handlers, _ []byte) ([]byte, error) { return h.ExecutorCountTokens() },
	"management.register":             func(h Handlers, _ []byte) ([]byte, error) { return h.ManagementRegister() },
	"management.handle":               func(h Handlers, payload []byte) ([]byte, error) { return h.ManagementHandle(payload) },
}

func handleMethod(method string, payload []byte) ([]byte, error) {
	// Hai mã định danh là hằng số của ABI, không phải nghiệp vụ: chúng trả lời được
	// cả khi phần lõi chưa gắn, nên đứng trước mọi kiểm tra khác.
	switch method {
	case "frontend_auth.identifier", "executor.identifier":
		return okEnvelopeJSON(`{"identifier":"manager-key-pro"}`)
	case "executor.http_request":
		return errorEnvelope("unsupported_method", "executor.http_request is not supported by manager-key-pro"), nil
	}
	fn, known := dispatch[method]
	if !known {
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
	if handlers == nil {
		// Chưa gắn lõi thì phải nói thẳng ra. Hoảng loạn ở đây kéo sập host, còn
		// trả ok rỗng thì host coi như plugin đã đăng ký mà không có capability
		// nào — đúng cái lỗi im lặng đã làm mọi hook ngừng được gọi.
		return errorEnvelope("not_ready", "plugin core is not initialised"), nil
	}
	return fn(handlers, payload)
}

// comboFormats là mọi định dạng client CPA chuyển thẳng cho executor của plugin.
var comboFormats = []string{"openai", "openai-response", "claude", "gemini", "codex", "antigravity", "interactions"}

// RegistrationEnvelope dựng envelope đăng ký đầy đủ cho plugin.register VÀ
// plugin.reconfigure. Nó ở đây, cạnh cổng cgo, vì hai lý do: schema_version và
// danh sách capability là hợp đồng ABI chứ không phải nghiệp vụ, và
// scripts/build-plugin đọc dòng "schema_version" bên dưới bằng biểu thức chính
// quy trên chính tệp này. Phần lõi gọi hàm này thay vì tự dựng lại khối tương
// tự, để hai đường register và reconfigure không thể lệch nhau.
func RegistrationEnvelope(metadata any) ([]byte, error) {
	reg := map[string]any{
		// CPA 7.2.151 dùng schema 5: plugin này không đọc HistoryChunks,
		// OriginalRequest hay RequestBody trên payload chunk, nên khai đúng bậc
		// mới để host không phải clone tối đa 1MiB lịch sử + cả request cho mỗi
		// khung SSE chỉ vì một plugin legacy khác.
		"schema_version": 5,
		"metadata":       metadata,
		"capabilities": map[string]any{
			"frontend_auth_provider": true,
			"scheduler":              true,
			// Không khai cờ này thì máy chủ CHỈ đưa bậc ưu tiên cao nhất vào
			// danh sách ứng viên. Gói ghim một credential ở bậc thấp hơn sẽ
			// không bao giờ được nhìn thấy, và cổng chặn trả 403 mà không có
			// lỗi nào để đọc.
			"scheduler_across_priorities": true,
			"request_interceptor":         true,
			"response_interceptor":        true,
			"response_stream_interceptor": true,
			"usage_plugin":                true,
			"request_lifecycle_plugin":    true,
			"management_api":              true,
			// Combo: model.route nhận tên gọi, executor chạy nó qua host.model.execute. Phạm
			// vi static nghĩa là không cần credential nào của riêng plugin. Thiếu một định dạng
			// ở đây thì CPA bỏ lời nhận của model.route mà chỉ ghi một dòng cảnh báo.
			"model_registrar":         true,
			"model_router":            true,
			"executor":                true,
			"executor_model_scope":    "static",
			"executor_input_formats":  comboFormats,
			"executor_output_formats": comboFormats,
		},
	}
	raw, errMarshal := json.Marshal(reg)
	if errMarshal != nil {
		return nil, fmt.Errorf("marshal registration: %w", errMarshal)
	}
	return okEnvelopeJSON(string(raw))
}

type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *envelopeError  `json:"error,omitempty"`
}

type envelopeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// http_status là tên trường host đọc (sdk/pluginabi.Error). Có nó thì lỗi của
	// plugin tới client mang đúng mã trạng thái; thiếu nó host chỉ có một câu chữ.
	HTTPStatus int `json:"http_status,omitempty"`
}

func okEnvelopeJSON(result string) ([]byte, error) {
	return json.Marshal(envelope{OK: true, Result: json.RawMessage(result)})
}

func errorEnvelope(code, message string) []byte {
	raw, _ := json.Marshal(envelope{OK: false, Error: &envelopeError{Code: code, Message: message}})
	return raw
}

// errorEnvelopeStatus là errorEnvelope kèm mã HTTP. Dùng cho những hook mà "từ
// chối" là câu trả lời hợp lệ chứ không phải sự cố — scheduler.pick chặn provider
// là ví dụ: client phải thấy 403, không phải 500.
func errorEnvelopeStatus(code, message string, status int) []byte {
	raw, _ := json.Marshal(envelope{OK: false,
		Error: &envelopeError{Code: code, Message: message, HTTPStatus: status}})
	return raw
}

// OK gói một giá trị Go bất kỳ thành envelope thành công. Phần lõi dùng chung
// bốn hàm dưới đây để hình dạng envelope chỉ được định nghĩa một chỗ.
func OK(result any) ([]byte, error) {
	raw, errMarshal := json.Marshal(result)
	if errMarshal != nil {
		return nil, fmt.Errorf("marshal result: %w", errMarshal)
	}
	return okEnvelopeJSON(string(raw))
}

// OKRaw gói một chuỗi JSON đã dựng sẵn thành envelope thành công.
func OKRaw(result string) ([]byte, error) { return okEnvelopeJSON(result) }

// Err dựng envelope lỗi không kèm mã HTTP.
func Err(code, message string) []byte { return errorEnvelope(code, message) }

// ErrStatus dựng envelope lỗi kèm mã HTTP cho client.
func ErrStatus(code, message string, status int) []byte {
	return errorEnvelopeStatus(code, message, status)
}

func writeResponse(response *C.cliproxy_buffer, raw []byte) {
	if response == nil || len(raw) == 0 {
		return
	}
	ptr := C.CBytes(raw)
	if ptr == nil {
		return
	}
	response.ptr = ptr
	response.len = C.size_t(len(raw))
}
