package pricing

import "testing"

func TestParseProviderModelsPerMillion(t *testing.T) {
	raw := []byte(`{"data":[
		{"id":"gemini-3.8-flash","pricing":{"input":0.16275,"output":0.81375,"cache_read":0.016275,"cache_write":0.16275,"currency":"USD","unit":"per_1m_tokens"}},
		{"id":"khong-gia","object":"model"},
		{"id":"tien-la","pricing":{"input":1,"output":2,"currency":"VND"}}
	]}`)
	rows, err := parseProviderModels(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Model != "gemini-3.8-flash" {
		t.Fatalf("mong đúng một hàng có giá USD, có %+v", rows)
	}
	if *rows[0].InputPerMtok != 0.16275 || *rows[0].OutputPerMtok != 0.81375 || *rows[0].CachedPerMtok != 0.016275 {
		t.Fatalf("giá đọc sai: %+v", rows[0])
	}
	if !rows[0].IsPublisher {
		t.Fatal("hàng từ chính endpoint phải mang cờ nhà phát hành")
	}
}

func TestParseProviderModelsPerToken(t *testing.T) {
	raw := []byte(`{"data":[{"id":"x/y","pricing":{"prompt":"0.000001","completion":"0.000002"}}]}`)
	rows, err := parseProviderModels(raw)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if *rows[0].InputPerMtok != 1 || *rows[0].OutputPerMtok != 2 {
		t.Fatalf("quy đổi mỗi token sang mỗi triệu sai: %+v", rows[0])
	}
}

// TestProviderBeatsPublicSources canh thứ tự đã chốt: admin > chính nhà cung
// cấp > danh mục công khai.
func TestProviderBeatsPublicSources(t *testing.T) {
	if !better(true, "provider:api.example", true, "models.dev") {
		t.Fatal("nguồn nhà cung cấp phải thắng nhà phát hành ở danh mục công khai")
	}
	if better(true, "litellm", true, "provider:api.example") {
		t.Fatal("danh mục công khai không được thắng nguồn nhà cung cấp")
	}
}
