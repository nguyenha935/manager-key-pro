package plugin

import (
	"encoding/json"
	"strings"
	"testing"
)

// Endpoint nhãn credential: đặt → đọc lại được; xoá (chuỗi rỗng) → biến mất.
// Nhãn chỉ là tên hiển thị — không được phép chứa api-key thật.
func TestUpstreamLabelsRoundTrip(t *testing.T) {
	bootTestApp(t)

	setBody, _ := json.Marshal(map[string]map[string]string{
		"labels": {"claude:apikey:47615d85c637": "Gorouter dự phòng"},
	})
	raw, errHandle := mgmtSetUpstreamLabels(setBody)
	if errHandle != nil {
		t.Fatalf("set: %v", errHandle)
	}
	var env struct {
		OK     bool               `json:"ok"`
		Result managementResponse `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(raw, &env); errUnmarshal != nil || !env.OK {
		t.Fatalf("envelope: %v ok=%v", errUnmarshal, env.OK)
	}
	if env.Result.StatusCode != 200 {
		t.Fatalf("status %d: %s", env.Result.StatusCode, env.Result.Body)
	}

	rawList, errList := mgmtUpstreamLabels()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	var listEnv struct {
		OK     bool               `json:"ok"`
		Result managementResponse `json:"result"`
	}
	if errUnmarshal := json.Unmarshal(rawList, &listEnv); errUnmarshal != nil {
		t.Fatalf("list envelope: %v", errUnmarshal)
	}
	var body struct {
		Labels map[string]string `json:"labels"`
	}
	if errDecode := json.Unmarshal(listEnv.Result.Body, &body); errDecode != nil {
		t.Fatalf("decode: %v", errDecode)
	}
	if body.Labels["claude:apikey:47615d85c637"] != "Gorouter dự phòng" {
		t.Fatalf("nhãn không lưu: %+v", body.Labels)
	}

	// Xoá bằng chuỗi rỗng.
	delBody, _ := json.Marshal(map[string]map[string]string{
		"labels": {"claude:apikey:47615d85c637": ""},
	})
	raw2, errDel := mgmtSetUpstreamLabels(delBody)
	if errDel != nil {
		t.Fatalf("delete: %v", errDel)
	}
	_ = raw2
	rawList2, _ := mgmtUpstreamLabels()
	var listEnv2 struct {
		Result managementResponse `json:"result"`
	}
	_ = json.Unmarshal(rawList2, &listEnv2)
	var body2 struct {
		Labels map[string]string `json:"labels"`
	}
	_ = json.Unmarshal(listEnv2.Result.Body, &body2)
	if _, still := body2.Labels["claude:apikey:47615d85c637"]; still {
		t.Fatalf("nhãn chưa bị xoá: %+v", body2.Labels)
	}

	// Nhãn KHÔNG được chứa api-key thật: giá trị chỉ là text hiển thị, và id là
	// băm — chuỗi key thô không bao giờ đi vào settings qua endpoint này.
	if strings.Contains(string(listEnv.Result.Body), "sk-") && !strings.Contains(string(setBody), "sk-") {
		t.Fatal("endpoint phản chiếu api-key vào phản hồi")
	}
}
