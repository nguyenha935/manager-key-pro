package systemone

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestListURLsThuCaDuongCuaOpenCode(t *testing.T) {
	got := listURLs("https://opencode.ai/inference/systemone/v1/")
	want := []string{"https://opencode.ai/inference/systemone/v1/models", "https://opencode.ai/inference/v1/models"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("OpenCode: %v", got)
	}
	if got := listURLs("https://api.typesafe.ai/v1"); !reflect.DeepEqual(got, []string{"https://api.typesafe.ai/v1/models"}) {
		t.Errorf("không có đoạn systemone: %v", got)
	}
}

func entries(t *testing.T, raw string) []map[string]json.RawMessage {
	t.Helper()
	var out []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func ids(list []map[string]json.RawMessage) []string {
	var out []string
	for _, e := range list {
		out = append(out, listedModel(e).ID)
	}
	return out
}

func TestLocDanhSachTheoThongTinNhaCungCapCho(t *testing.T) {
	// Khuôn OpenCode: có api, chỉ mục mang api.systemone được giữ, kể cả khi
	// một model chat cũng mang type decision nhầm.
	f, kept := filterSystemOne(entries(t, `[
		{"id":"jev-1.14","type":"decision","api":{"systemone":{"base_url":"x"}},"cost":{"text":{"input":{"price":0.042},"output":{"price":0}}}},
		{"id":"gpt-6-luna","type":"chat","api":{"responses":{}}},
		{"id":"la","type":"decision","api":{"chat-completions":{}}}]`))
	if f != FilterSystemOne || !reflect.DeepEqual(ids(kept), []string{"jev-1.14"}) {
		t.Errorf("api: %s %v", f, ids(kept))
	}
	m := listedModel(kept[0])
	if m.InputPrice == nil || *m.InputPrice != 0.042 || m.OutputPrice == nil || *m.OutputPrice != 0 {
		t.Errorf("giá niêm yết: %+v", m)
	}
	f, kept = filterSystemOne(entries(t, `[{"id":"jev","type":"decision"},{"id":"chat","type":"chat"}]`))
	if f != FilterDecision || !reflect.DeepEqual(ids(kept), []string{"jev"}) {
		t.Errorf("type: %s %v", f, ids(kept))
	}
	f, kept = filterSystemOne(entries(t, `[{"id":"a","object":"model"},{"id":"b","object":"model"}]`))
	if f != FilterNone || len(kept) != 2 {
		t.Errorf("trơn: %s %v", f, ids(kept))
	}
	if m := listedModel(entries(t, `[{"id":"x"}]`)[0]); m.InputPrice != nil {
		t.Errorf("không nêu giá mà có giá: %+v", m)
	}
}
