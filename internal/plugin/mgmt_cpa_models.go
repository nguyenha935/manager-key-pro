package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// Danh sách model CPA ĐANG PHỤC VỤ, hỏi chính host.
//
// host.auth.list cho biết host có credential nào, nhưng KHÔNG mang theo model —
// registry của host mới biết. Callback ABI không có method nào trả model, và
// endpoint quản trị `/v0/management/auth-files/models` cần management key mà
// config.yaml chỉ lưu bản băm bcrypt.
//
// Đường còn lại là chính endpoint công khai của host: GET /v1/models, gọi qua
// loopback bằng một inbound api-key trong config.yaml. Key đó chỉ tồn tại trong
// biến local của lần gọi: không lưu DB, không ghi log, không trả ra API — cùng
// một quy tắc như cpa_authid.go đang áp cho api-key của provider.

// hostServeConfig là hai field duy nhất cần đọc thêm từ config.yaml của host.
type hostServeConfig struct {
	Port    int      `yaml:"port"`
	APIKeys []string `yaml:"api-keys"`
}

// hostModel là một model host khai đang phục vụ.
type hostModel struct {
	ID      string `json:"id"`
	OwnedBy string `json:"owned_by"`
}

// fetchHostServedModels đọc /v1/models của chính host này.
func fetchHostServedModels(configPath string) ([]hostModel, error) {
	raw, errRead := os.ReadFile(configPath)
	if errRead != nil {
		return nil, fmt.Errorf("đọc config host: %w", errRead)
	}
	var cfg hostServeConfig
	if errParse := yaml.Unmarshal(raw, &cfg); errParse != nil {
		return nil, fmt.Errorf("parse config host: %w", errParse)
	}
	if len(cfg.APIKeys) == 0 {
		return nil, fmt.Errorf("config host không khai api-keys nào — không gọi được /v1/models")
	}
	port := cfg.Port
	if port == 0 {
		port = 8317
	}
	// Loopback: request không bao giờ ra khỏi máy, và api-key không đi đâu khác.
	url := fmt.Sprintf("http://127.0.0.1:%d/v1/models", port)
	req, errReq := http.NewRequest(http.MethodGet, url, nil)
	if errReq != nil {
		return nil, errReq
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKeys[0]))
	client := &http.Client{Timeout: 8 * time.Second}
	resp, errDo := client.Do(req)
	if errDo != nil {
		return nil, fmt.Errorf("gọi /v1/models: %w", errDo)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("/v1/models trả %d", resp.StatusCode)
	}
	var body struct {
		Data []hostModel `json:"data"`
	}
	if errDecode := json.NewDecoder(resp.Body).Decode(&body); errDecode != nil {
		return nil, fmt.Errorf("decode /v1/models: %w", errDecode)
	}
	return body.Data, nil
}

// ownedByToProvider map owned_by của /v1/models về provider key mà scheduler
// dùng. Hai không gian tên khác nhau: owned_by là "ai làm ra model"
// (anthropic, google), provider là "credential loại nào" (claude, antigravity).
// Ánh xạ chỉ dùng để GỢI Ý nhóm trên UI, không dùng để chặn.
func ownedByToProvider(ownedBy string, known map[string]bool) string {
	o := strings.ToLower(strings.TrimSpace(ownedBy))
	if known[o] {
		return o
	}
	switch o {
	case "anthropic":
		if known["claude"] {
			return "claude"
		}
	case "google", "google-ai", "googleai":
		if known["gemini"] {
			return "gemini"
		}
		if known["antigravity"] {
			return "antigravity"
		}
	case "openai":
		if known["codex"] {
			return "codex"
		}
	}
	return o
}

// mgmtCPAModels phục vụ GET /cpa/models: model host đang phục vụ, kèm provider
// suy ra và các credential của provider đó. Đây là nguồn cho picker "Models cho
// phép" trong trang key và cho bộ lọc của bảng giá.
func mgmtCPAModels() ([]byte, error) {
	type modelView struct {
		Model    string `json:"model"`
		OwnedBy  string `json:"owned_by"`
		Provider string `json:"provider"`
		Source   string `json:"source"`
		// Priced: model này có giá ở BẤT KỲ nguồn nào chưa (admin, đã đồng bộ, builtin).
		//
		// Đây là thông tin duy nhất có nghĩa cạnh một model lúc admin CHỌN nó: chưa có
		// giá thì cổng nhận chặn bằng model_unpriced, nên tick vào là chọn một model
		// sẽ bị từ chối. Khác hẳn owned_by — trường đó chỉ ra MỘT credential trong khi
		// một model được nhiều credential phục vụ, nên nó sai về bản chất.
		Priced bool `json:"priced"`
	}

	// Provider thật của host, để ánh xạ owned_by và để đánh dấu model chỉ có
	// trong catalog.
	known := map[string]bool{}
	catalogModels := map[string]string{} // model -> provider
	if accounts, errList := app.db.UpstreamAccounts().List(); errList == nil {
		for _, acc := range accounts {
			known[strings.ToLower(acc.Provider)] = true
			for _, m := range acc.Models {
				if _, seen := catalogModels[m]; !seen {
					catalogModels[m] = acc.Provider
				}
			}
		}
	}

	out := make([]modelView, 0, 32)
	seen := map[string]bool{}
	hostErr := ""
	served, errServed := fetchHostServedModels(app.portalCfg.CPAConfigPath)
	if errServed != nil {
		hostErr = errServed.Error()
	}
	for _, m := range served {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		_, errPrice := pricing.Resolve(app.db, id)
		out = append(out, modelView{
			Model: id, OwnedBy: m.OwnedBy,
			Provider: ownedByToProvider(m.OwnedBy, known),
			Source:   "host",
			Priced:   errPrice == nil,
		})
	}
	// Model chỉ có trong catalog (credential khai trong config, host chưa route
	// tới): vẫn hiện để admin chọn được, nhưng đánh dấu nguồn khác.
	for model, provider := range catalogModels {
		if seen[model] {
			continue
		}
		seen[model] = true
		_, errPrice := pricing.Resolve(app.db, model)
		out = append(out, modelView{
			Model: model, OwnedBy: "", Provider: provider, Source: "catalog",
			Priced: errPrice == nil,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].Model < out[j].Model
	})

	return mgmtJSON(http.StatusOK, map[string]any{
		"models":         out,
		"host_reachable": errServed == nil,
		"host_error":     hostErr,
		"served_count":   len(served),
	})
}
