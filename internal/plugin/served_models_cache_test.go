package plugin

import (
	"testing"
)

// BỘ ĐỆM RỖNG PHẢI CHO QUA, không phải chặn hết.
//
// Đây là vế fail-open ở tầng bộ đệm. Bộ đệm chưa đọc được gì thì mọi model đều trả
// "chưa có bằng chứng", và cổng ở intercept_before cho qua.
func TestServedCacheWithoutDataHasNoEvidence(t *testing.T) {
	c := &servedModelCache{models: map[string]bool{}}
	allowed, haveEvidence := c.Allows("bat-ky-model-nao")
	if !allowed || haveEvidence {
		t.Fatalf("bộ đệm rỗng: allowed=%v haveEvidence=%v, muốn true/false", allowed, haveEvidence)
	}
}

func TestServedCacheAnswersFromData(t *testing.T) {
	c := &servedModelCache{models: map[string]bool{}}
	c.replace([]string{"claude-opus-5", "GPT-6-Astra"}, 1000)

	if allowed, have := c.Allows("claude-opus-5"); !allowed || !have {
		t.Errorf("model có trong danh sách: allowed=%v have=%v", allowed, have)
	}
	// Tên chuẩn hoá về chữ thường ở CẢ hai phía: host có thể khai hoa/thường tuỳ ý.
	if allowed, have := c.Allows("gpt-6-astra"); !allowed || !have {
		t.Errorf("hoa/thường phải khớp: allowed=%v have=%v", allowed, have)
	}
	if allowed, have := c.Allows("model-la"); allowed || !have {
		t.Errorf("model không có trong danh sách: allowed=%v have=%v, muốn false/true", allowed, have)
	}
}

// DANH SÁCH RỖNG KHÔNG ĐƯỢC GHI ĐÈ BẢN CŨ.
//
// /v1/models trả 200 với data rỗng là hình dạng của một host vừa khởi động chưa nạp
// xong registry. Coi nó là "không model nào khả dụng" thì cổng chặn sạch lưu lượng.
func TestServedCacheEmptyReplaceKeepsPreviousList(t *testing.T) {
	c := &servedModelCache{models: map[string]bool{}}
	c.replace([]string{"claude-opus-5"}, 1000)
	c.replace(nil, 2000)

	if allowed, have := c.Allows("claude-opus-5"); !allowed || !have {
		t.Fatalf("danh sách rỗng đã xoá bản cũ: allowed=%v have=%v", allowed, have)
	}
	if allowed, have := c.Allows("model-la"); allowed || !have {
		t.Errorf("bản cũ phải còn nguyên hiệu lực: allowed=%v have=%v", allowed, have)
	}
	_, fetched, ok := c.Snapshot()
	if !ok || fetched != 1000 {
		t.Errorf("mốc đọc = %d ok=%v, muốn giữ mốc của lần đọc THÀNH CÔNG (1000)", fetched, ok)
	}
}

// Tên rỗng: không kết luận. Một request không khai model thì cổng không có gì để so.
func TestServedCacheEmptyNameHasNoEvidence(t *testing.T) {
	c := &servedModelCache{models: map[string]bool{}}
	c.replace([]string{"claude-opus-5"}, 1000)
	if allowed, have := c.Allows(""); !allowed || have {
		t.Fatalf("tên rỗng: allowed=%v have=%v, muốn true/false", allowed, have)
	}
}
