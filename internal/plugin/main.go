// Package plugin implements the CPA plugin ABI. This is the main entry point the
// host calls — all other packages are wired together here.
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
)

const abiVersion uint32 = 1

var app *App // set by plugin.register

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
		writeResponse(response, errorEnvelope("plugin_error", errHandle.Error()))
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
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if errUnmarshal := json.Unmarshal(raw, &env); errUnmarshal != nil {
		return nil, fmt.Errorf("decode %s envelope: %w", method, errUnmarshal)
	}
	if !env.OK {
		if env.Error != nil {
			return nil, fmt.Errorf("host %s: %s: %s", method, env.Error.Code, env.Error.Message)
		}
		return nil, fmt.Errorf("host %s returned not-ok", method)
	}
	return env.Result, nil
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, size C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
	_ = size
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	if app != nil {
		if errClose := app.Close(); errClose != nil {
			log.Printf("[mkp] shutdown: %v", errClose)
		}
	}
}

func handleMethod(method string, payload []byte) ([]byte, error) {
	switch method {
	case "plugin.register":
		return handleRegister(payload)
	case "plugin.reconfigure":
		return handleReconfigure(payload)
	case "frontend_auth.identifier":
		return okEnvelopeJSON(`{"identifier":"manager-key-pro"}`)
	case "frontend_auth.authenticate":
		return handleAuthenticate(payload)
	case "request.intercept_before":
		return handleInterceptBefore(payload)
	case "request.intercept_after":
		return handleInterceptAfter(payload)
	case "management.register":
		return managementRegister()
	case "management.handle":
		return handleManagement(payload)
	case "scheduler.pick":
		return handleSchedulerPick(payload)
	case "usage.handle":
		return handleUsage(payload)
	case "request.complete":
		return handleComplete(payload)
	case "response.intercept_after":
		return handleResponseAfter(payload)
	case "response.intercept_stream_chunk":
		return handleStreamChunk(payload)
	default:
		return errorEnvelope("unknown_method", "unknown method: "+method), nil
	}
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

func handleRegister(payload []byte) ([]byte, error) {
	log.Printf("[mkp] handleRegister called")
	var req struct {
		SchemaVersion int    `json:"schema_version"`
		ConfigYAML    string `json:"config_yaml"`
	}
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return nil, fmt.Errorf("unmarshal register: %w", errUnmarshal)
	}
	// Parse the config YAML delivered by CPA and boot once.
	if app == nil {
		log.Printf("[mkp] booting app...")
		// KHÔNG IN CẤU HÌNH RA LOG. Dòng cũ ("dump the raw YAML once for debugging")
		// in nguyên khối cấu hình CPA gửi, mà khối đó mang `encryption_key` — khoá
		// dùng để giải mã MỌI key khách hàng trong DB. Nó đi thẳng vào journal của
		// systemd: lưu trên đĩa, giữ theo chính sách rotate của hệ, và ai đọc được
		// journal thì đọc được khoá. Chỉ in ĐỘ DÀI, đủ để biết host có gửi cấu hình
		// hay không — đó là toàn bộ việc mà dòng gỡ lỗi kia thật sự cần làm.
		log.Printf("[mkp] config_yaml len=%d", len(req.ConfigYAML))
		cfg, errCfg := parseConfigYAML(req.ConfigYAML)
		if errCfg != nil {
			log.Printf("[mkp] parse config error: %v", errCfg)
			return nil, fmt.Errorf("parse config: %w", errCfg)
		}
		log.Printf("[mkp] config parsed: db=%s log_mode=%s", cfg.DBPath, cfg.LogMode)
		var errBoot error
		app, errBoot = Boot(Config{
			DBPath:           cfg.DBPath,
			SecretKey:        cfg.EncryptionKey,
			PortalListen:     cfg.PortalListen,
			PortalBaseURL:    cfg.PortalBaseURL,
			PortalPublicURL:  cfg.PortalPublicURL,
			PortalPath:       cfg.PortalPath,
			TunnelMode:       cfg.TunnelMode,
			TunnelBinary:     cfg.TunnelBinary,
			TelegramBotToken: cfg.TelegramBotToken,
			WebhookSecret:    cfg.TelegramWebhookSecret,
			RegistrationOpen: cfg.RegistrationOpen,
			RequireApproval:  cfg.RequireApproval,
			MinPasswordLen:   cfg.MinPasswordLen,
			LoginLockAfter:   cfg.LoginLockAfter,
			SessionTTLDays:   cfg.SessionTTLDays,
			CPAConfigPath:    cfg.CPAConfigPath,
		})
		if errBoot != nil {
			return nil, fmt.Errorf("boot: %w", errBoot)
		}
		log.Printf("[mkp] boot complete: db=%s log_mode=%s", cfg.DBPath, cfg.LogMode)
	}
	meta := registrationMetadata()
	reg := map[string]any{
		// CPA 7.2.151 dùng schema 5: plugin này không đọc HistoryChunks,
		// OriginalRequest hay RequestBody trên payload chunk, nên khai đúng bậc
		// mới để host không phải clone tối đa 1MiB lịch sử + cả request cho mỗi
		// khung SSE chỉ vì một plugin legacy khác.
		"schema_version": 5,
		"metadata":       meta,
		"capabilities": map[string]any{
			"frontend_auth_provider":      true,
			"scheduler":                   true,
			"request_interceptor":         true,
			"response_interceptor":        true,
			"response_stream_interceptor": true,
			"usage_plugin":                true,
			"request_lifecycle_plugin":    true,
			"management_api":              true,
		},
	}
	raw, errMarshal := json.Marshal(reg)
	if errMarshal != nil {
		return nil, fmt.Errorf("marshal registration: %w", errMarshal)
	}
	return okEnvelopeJSON(string(raw))
}

func handleReconfigure(payload []byte) ([]byte, error) {
	// Reconfiguration must return the full registration envelope again
	// (same as plugin.register). The PoC proved an empty result makes the host
	// drop the capabilities (invalid metadata or no capabilities) and none of
	// the hooks get called after that.
	return handleRegister(payload)
}
