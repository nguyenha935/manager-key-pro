package plugin

import (
	"encoding/json"
	"testing"
)

// withServedModels đặt bộ đệm model cho một test rồi trả nguyên trạng.
func withServedModels(t *testing.T, models ...string) {
	t.Helper()
	prev := servedModels
	replacement := &servedModelCache{models: map[string]bool{}}
	replacement.replace(models, 1)
	servedModels = replacement
	t.Cleanup(func() { servedModels = prev })
}

// HOOK PHẢI THẬT SỰ GỌI CỔNG CHẶN.
//
// Phép chứng minh bằng đột biến 2026-09-07 cho thấy vế này thiếu: thay
// servedModels.Allows bằng nil trong handleInterceptBefore (tức tắt hẳn cổng) mà mọi
// test vẫn xanh. Test đơn vị của policy.CheckModelServed chỉ chứng minh HÀM đúng, nó
// không chứng minh hook có gọi hàm đó.
func TestInterceptBeforeBlocksModelHostDoesNotServe(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_ns", "u_ns")
	// Host chỉ phục vụ một model khác hẳn model mà request xin.
	withServedModels(t, "gpt-6-astra")

	const reqID = "req-not-served"
	raw, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, reqID, plaintext, "/v1/messages"))
	if errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	var envelope struct {
		Result struct {
			Terminate    bool   `json:"Terminate"`
			StatusCode   int    `json:"StatusCode"`
			ResponseBody []byte `json:"ResponseBody"`
		} `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &envelope); errUnmarshal != nil {
		t.Fatalf("unmarshal envelope: %v", errUnmarshal)
	}
	if !envelope.Result.Terminate {
		t.Fatalf("KHÔNG terminate: request xin model host không phục vụ vẫn đi ra ngoài (%s)", raw)
	}
	if envelope.Result.StatusCode != 404 {
		t.Errorf("status = %d, muốn 404", envelope.Result.StatusCode)
	}
	var body struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if errUnmarshal := json.Unmarshal(envelope.Result.ResponseBody, &body); errUnmarshal != nil {
		t.Fatalf("unmarshal body: %v", errUnmarshal)
	}
	if body.Error.Type != "model_not_served" {
		t.Errorf("mã = %q, muốn model_not_served", body.Error.Type)
	}
}

// Model host ĐANG phục vụ thì phải đi qua cổng, không bị chặn oan.
func TestInterceptBeforeAllowsServedModel(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_s", "u_s")
	withServedModels(t, "claude-opus-5")

	raw, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, "req-served", plaintext, "/v1/messages"))
	if errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	var envelope struct {
		Result struct {
			Terminate    bool   `json:"Terminate"`
			ResponseBody []byte `json:"ResponseBody"`
		} `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &envelope); errUnmarshal != nil {
		t.Fatalf("unmarshal envelope: %v", errUnmarshal)
	}
	if envelope.Result.Terminate {
		var body struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		_ = json.Unmarshal(envelope.Result.ResponseBody, &body)
		if body.Error.Type == "model_not_served" {
			t.Fatalf("chặn oan một model host đang phục vụ")
		}
	}
}

// BỘ ĐỆM RỖNG: hook phải CHO QUA, không chặn. Đây là vế fail-open đi hết đường —
// từ bộ đệm, qua cổng, tới envelope trả về host.
func TestInterceptBeforeFailsOpenWithEmptyServedCache(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	plaintext := seedRealKey(t, db, "k_fo", "u_fo")
	prev := servedModels
	servedModels = &servedModelCache{models: map[string]bool{}} // chưa đọc được gì
	t.Cleanup(func() { servedModels = prev })

	raw, errBefore := handleInterceptBefore(
		interceptPayloadForKey(t, "req-failopen", plaintext, "/v1/messages"))
	if errBefore != nil {
		t.Fatalf("intercept_before: %v", errBefore)
	}
	var envelope struct {
		Result struct {
			Terminate    bool   `json:"Terminate"`
			ResponseBody []byte `json:"ResponseBody"`
		} `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &envelope); errUnmarshal != nil {
		t.Fatalf("unmarshal envelope: %v", errUnmarshal)
	}
	if envelope.Result.Terminate {
		var body struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		_ = json.Unmarshal(envelope.Result.ResponseBody, &body)
		if body.Error.Type == "model_not_served" {
			t.Fatalf("chặn khi bộ đệm chưa đọc được gì — một lỗi đọc loopback thành" +
				" mất toàn bộ lưu lượng")
		}
	}
}
