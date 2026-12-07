package hostcfg

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type khoa struct {
	APIKey   string            `yaml:"api-key"`
	BaseURL  string            `yaml:"base-url"`
	ProxyURL string            `yaml:"proxy-url"`
	Prefix   string            `yaml:"prefix"`
	Headers  map[string]string `yaml:"headers"`
}

type nhomTuongThich struct {
	Name     string `yaml:"name"`
	Disabled bool   `yaml:"disabled"`
	BaseURL  string `yaml:"base-url"`
	Entries  []khoa `yaml:"api-key-entries"`
}

type cauHinh struct {
	Port             int              `yaml:"port"`
	ForceModelPrefix bool             `yaml:"force-model-prefix"`
	APIKeys          []string         `yaml:"api-keys"`
	Claude           []khoa           `yaml:"claude-api-key"`
	Codex            []khoa           `yaml:"codex-api-key"`
	Compat           []nhomTuongThich `yaml:"openai-compatibility"`
}

func docTep(t *testing.T, dong ...string) cauHinh {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(strings.Join(dong, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	var cfg cauHinh
	if err := Read(path, &cfg); err != nil {
		t.Fatalf("đọc: %v", err)
	}
	return cfg
}

// TestKhuonCuDiQuaNguyenVen: tệp khuôn cũ phải ra đúng như giải thẳng, vì đó là
// khuôn mọi bản cài đang chạy.
func TestKhuonCuDiQuaNguyenVen(t *testing.T) {
	raw := strings.Join([]string{
		"port: 8317",
		"api-keys:",
		"  - khoa-client",
		"claude-api-key:",
		"  - api-key: khoa-claude",
		"    base-url: https://a.example",
		"    headers: {X-A: '1'}",
		"openai-compatibility:",
		"  - name: nhom",
		"    base-url: https://b.example/v1",
		"    api-key-entries:",
		"      - api-key: khoa-nhom",
	}, "\n")
	var want cauHinh
	if err := yaml.Unmarshal([]byte(raw), &want); err != nil {
		t.Fatal(err)
	}
	if got := docTep(t, raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("khuôn cũ bị đổi:\n có  %+v\n muốn %+v", got, want)
	}
}

// TestKhuonMoiVeKhuonCu chép đúng các luật dàn nhóm của máy chủ: trường của
// nhóm đi vào từng khoá, trường của khoá đè lên, trường khoá mang null thì bỏ
// qua; nhóm openai-compatibility giữ nguyên khối và đổi keys thành
// api-key-entries.
func TestKhuonMoiVeKhuonCu(t *testing.T) {
	got := docTep(t,
		"config-version: 8",
		"server:",
		"  port: 8400",
		"access:",
		"  api-keys:",
		"    - khoa-client",
		"api-keys:",
		"  claude:",
		"    - name: claude-1",
		"      base-url: https://a.example",
		"      prefix: chung",
		"      headers: {X-A: '1'}",
		"      keys:",
		"        - api-key: khoa-1",
		"        - api-key: khoa-2",
		"          prefix: rieng",
		"        - api-key: khoa-3",
		"          prefix: null",
		"  openai-compatibility:",
		"    - name: nhom",
		"      disabled: true",
		"      base-url: https://b.example/v1",
		"      keys:",
		"        - api-key: khoa-nhom",
	)
	h := map[string]string{"X-A": "1"}
	want := cauHinh{
		Port:    8400,
		APIKeys: []string{"khoa-client"},
		Claude: []khoa{
			{APIKey: "khoa-1", BaseURL: "https://a.example", Prefix: "chung", Headers: h},
			{APIKey: "khoa-2", BaseURL: "https://a.example", Prefix: "rieng", Headers: h},
			{APIKey: "khoa-3", BaseURL: "https://a.example", Prefix: "chung", Headers: h},
		},
		Compat: []nhomTuongThich{{Name: "nhom", Disabled: true, BaseURL: "https://b.example/v1",
			Entries: []khoa{{APIKey: "khoa-nhom"}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("khuôn mới dàn sai:\n có  %+v\n muốn %+v", got, want)
	}
}

// TestKhuonMoiThangKhuonCu: tệp chuyển dở mang cả hai khuôn thì khuôn mới
// thắng, như máy chủ xét theo sự có mặt.
func TestKhuonMoiThangKhuonCu(t *testing.T) {
	got := docTep(t,
		"port: 1",
		"claude-api-key:",
		"  - api-key: khoa-cu",
		"codex-api-key:",
		"  - api-key: khoa-codex-cu",
		"server:",
		"  port: 2",
		"api-keys:",
		"  claude:",
		"    - name: claude-1",
		"      keys:",
		"        - api-key: khoa-moi",
	)
	if got.Port != 2 {
		t.Errorf("cổng = %d, muốn 2 (server.port thắng port)", got.Port)
	}
	if len(got.Claude) != 1 || got.Claude[0].APIKey != "khoa-moi" {
		t.Errorf("claude = %+v, muốn đúng khoá của api-keys.claude", got.Claude)
	}
	if len(got.Codex) != 1 || got.Codex[0].APIKey != "khoa-codex-cu" {
		t.Errorf("codex = %+v, họ không có ở khuôn mới phải giữ nguyên khối cũ", got.Codex)
	}
}

func TestNhomSaiHinhBaoLoi(t *testing.T) {
	for ten, dong := range map[string][]string{
		"họ không phải danh sách": {"api-keys:", "  claude: {name: x}"},
		"thiếu keys":              {"api-keys:", "  claude:", "    - name: x"},
		"khoá không phải ánh xạ":  {"api-keys:", "  claude:", "    - name: x", "      keys: [khoa]"},
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(strings.Join(dong, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		var cfg cauHinh
		if err := Read(path, &cfg); err == nil {
			t.Errorf("%s: muốn lỗi, nhận %+v", ten, cfg)
		}
	}
}

// TestReadForceModelPrefix kiểm ánh xạ force-model-prefix ở cả khuôn cũ,
// khuôn v8 (routing.force-model-prefix), và ưu tiên khuôn v8 khi có cả hai.
func TestReadForceModelPrefix(t *testing.T) {
	if got := docTep(t, "force-model-prefix: true"); !got.ForceModelPrefix {
		t.Fatal("khuôn cũ force-model-prefix: true không đọc được")
	}
	if got := docTep(t, "routing:", "  force-model-prefix: true"); !got.ForceModelPrefix {
		t.Fatal("khuôn v8 routing.force-model-prefix: true không đọc được")
	}
	if got := docTep(t, "force-model-prefix: true", "routing:", "  force-model-prefix: false"); got.ForceModelPrefix {
		t.Fatal("khi có cả hai khuôn, routing.force-model-prefix phải thắng khuôn cũ")
	}
	if got := docTep(t, "force-model-prefix: false", "routing:", "  force-model-prefix: true"); !got.ForceModelPrefix {
		t.Fatal("khi có cả hai khuôn, routing.force-model-prefix: true phải thắng false cũ")
	}
}
