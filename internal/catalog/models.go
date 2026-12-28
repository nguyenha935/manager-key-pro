package catalog

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/hostcfg"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// DANH SÁCH MODEL PHẢI HỎI RIÊNG, và đây là vế bản trước thiếu.
//
// Đường lấy credential từ máy chủ cho biết máy chủ có credential nào nhưng
// KHÔNG mang theo model nào — chỉ sổ đăng ký của máy chủ mới biết. Giao diện
// gọi lại của plugin không có phương thức nào trả model, còn đầu mối quản trị
// trả model thì đòi khoá quản trị mà config.yaml chỉ lưu bản băm.
//
// Đường còn lại là chính đầu mối công khai của máy chủ: GET /v1/models, gọi
// qua loopback bằng một api-key vào khai trong config.yaml. Khoá đó chỉ tồn
// tại trong biến cục bộ của lần gọi: không lưu, không ghi nhật ký, không trả
// ra — cùng quy tắc áp cho api-key của nhà cung cấp trong cpa_authid.go.
//
// Hậu quả đo được của việc thiếu vế này ở bản trước: 147 trong 161 credential
// không có model nào, nên mọi bộ chọn model trên giao diện đều trống.

// modelFetchTimeout là hạn của lần gọi loopback. Đây là một lần gọi trong cùng
// máy; quá 8 giây nghĩa là máy chủ đang không trả lời, và chờ lâu hơn chỉ làm
// lần làm tươi đồng bộ giữ người gọi lâu hơn.
const modelFetchTimeout = 8 * time.Second

// defaultHostPort là cổng máy chủ dùng khi config.yaml không khai.
const defaultHostPort = 8317

// InternalSyncHeader đánh dấu lượt đồng bộ danh mục nội bộ gọi /v1/models qua
// loopback để hook lọc/hợp nhất model của chính plugin nhường nguyên bản, tránh
// tự mồi model nguồn riêng MKP vào bảng host_models của CPA.
const InternalSyncHeader = "X-MKP-Internal-Sync"

// Model là một model máy chủ đang phục vụ.
type Model struct {
	Model        string
	OwnedBy      string
	ProviderHint string
	SeenAt       int64
}

// hostServeConfig là những trường cần đọc thêm từ config.yaml, theo tên khoá của
// khuôn cũ mà hostcfg.Read đưa mọi tệp về.
type hostServeConfig struct {
	Host    string   `yaml:"host"`
	Port    int      `yaml:"port"`
	APIKeys []string `yaml:"api-keys"`
	TLS     struct {
		Enable bool `yaml:"enable"`
	} `yaml:"tls"`
}

// hostClient gọi chính máy chủ CPA, ở nơi nó đang nghe trên máy này. Lượt gọi mang khoá client
// của CPA nên không được đi qua HTTP_PROXY của máy: transport này không khai proxy nào. CPA tự
// bật HTTPS thì chứng chỉ của nó cấp cho tên miền công khai, nên không kiểm được tên.
var hostClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}

// hostModel là một mục trong câu trả lời /v1/models.
type hostModel struct {
	ID      string `json:"id"`
	OwnedBy string `json:"owned_by"`
}

// RefreshModels đọc /v1/models của chính máy chủ này và ghi lại bảng
// host_models. Trả về số model đang phục vụ và số model LẦN ĐẦU thấy.
//
// Chỉ ghi khi lần gọi TRÓT LỌT. Một lần gọi hỏng không được đụng tới bảng: nếu
// nó xoá bảng thì cổng kiểm model sẽ mất bằng chứng và chuyển sang cho qua tất
// cả, tức một lần máy chủ khởi động lại làm cổng ấy vô hiệu cho tới lần làm
// tươi sau.
func RefreshModels(ctx context.Context, db *store.DB, hostConfigPath string) (int, int, error) {
	if db == nil {
		return 0, 0, fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	served, errFetch := fetchServedModels(ctx, hostConfigPath)
	if errFetch != nil {
		return 0, 0, errFetch
	}

	hints, errHints := providerHints(db)
	if errHints != nil {
		return 0, 0, errHints
	}
	known, errKnown := knownModels(db)
	if errKnown != nil {
		return 0, 0, errKnown
	}

	now := store.Now()
	count, added := 0, 0
	errWrite := db.Tx(func(tx *sql.Tx) error {
		seen := make(map[string]bool, len(served))
		for _, m := range served {
			id := strings.TrimSpace(m.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			if !known[id] {
				added++
			}
			if _, errExec := tx.Exec(`
				INSERT INTO host_models (model, owned_by, provider_hint, seen_at)
				VALUES (?, ?, ?, ?)
				ON CONFLICT(model) DO UPDATE SET
					owned_by      = excluded.owned_by,
					provider_hint = excluded.provider_hint,
					seen_at       = excluded.seen_at`,
				id, m.OwnedBy, ownedByToProvider(m.OwnedBy, hints), now); errExec != nil {
				return fmt.Errorf("ghi model %s: %w", id, errExec)
			}
			count++
		}
		// Model không còn trong câu trả lời = máy chủ đã ngừng phục vụ nó. Xoá,
		// vì bảng này là câu trả lời cho "hệ có model đó không" và một hàng cũ ở
		// đây làm cổng kiểm model cho qua một model sẽ bị máy chủ từ chối.
		if _, errDel := tx.Exec(`DELETE FROM host_models WHERE seen_at < ?`, now); errDel != nil {
			return fmt.Errorf("dọn model không còn phục vụ: %w", errDel)
		}
		return nil
	})
	if errWrite != nil {
		return 0, 0, errWrite
	}
	return count, added, nil
}

// knownModels đọc tập model đã có trong bảng, để lần ghi kế biết model nào là
// mới. Lớp trên xin đồng bộ giá đúng lúc đó chứ không theo chu kỳ.
func knownModels(db *store.DB) (map[string]bool, error) {
	rows, errQuery := db.SQL().Query(`SELECT model FROM host_models`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc bảng model đang có: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var m string
		if errScan := rows.Scan(&m); errScan != nil {
			return nil, fmt.Errorf("đọc hàng model: %w", errScan)
		}
		out[m] = true
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt bảng model: %w", errRows)
	}
	return out, nil
}

// fetchServedModels gọi /v1/models qua loopback.
func fetchServedModels(ctx context.Context, hostConfigPath string) ([]hostModel, error) {
	var cfg hostServeConfig
	if errRead := hostcfg.Read(hostConfigPath, &cfg); errRead != nil {
		return nil, fmt.Errorf("đọc tệp cấu hình máy chủ: %w", errRead)
	}
	if len(cfg.APIKeys) == 0 {
		return nil, fmt.Errorf("tệp cấu hình máy chủ không khai api-keys nào, không gọi được /v1/models")
	}
	port := cfg.Port
	if port == 0 {
		port = defaultHostPort
	}

	callCtx, cancel := context.WithTimeout(ctx, modelFetchTimeout)
	defer cancel()

	scheme := "http"
	if cfg.TLS.Enable {
		scheme = "https"
	}
	url := scheme + "://" + hostcfg.LocalAddr(cfg.Host, port) + "/v1/models"
	req, errReq := http.NewRequestWithContext(callCtx, http.MethodGet, url, nil)
	if errReq != nil {
		return nil, errReq
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKeys[0]))
	req.Header.Set(InternalSyncHeader, "1")

	resp, errDo := hostClient.Do(req)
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
		return nil, fmt.Errorf("giải câu trả lời /v1/models: %w", errDecode)
	}
	return body.Data, nil
}

// providerHints đọc tập tên nhà cung cấp đang có trên CPA, để ownedByToProvider
// chỉ gợi ý những tên hệ này thật sự có.
func providerHints(db *store.DB) (map[string]bool, error) {
	rows, errQuery := db.SQL().Query(`SELECT DISTINCT provider FROM upstream_accounts WHERE ` + LiveSQL)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh sách nhà cung cấp: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := map[string]bool{}
	for rows.Next() {
		var provider string
		if errScan := rows.Scan(&provider); errScan != nil {
			return nil, fmt.Errorf("đọc tên nhà cung cấp: %w", errScan)
		}
		out[strings.ToLower(strings.TrimSpace(provider))] = true
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt nhà cung cấp: %w", errRows)
	}
	return out, nil
}

// ownedByToProvider ánh xạ owned_by của /v1/models về tên nhà cung cấp mà việc
// chọn credential dùng.
//
// HAI KHÔNG GIAN TÊN KHÁC NHAU: owned_by là "ai làm ra model" (anthropic,
// google), còn nhà cung cấp là "credential loại nào" (claude, antigravity).
// Ánh xạ này chỉ để GỢI Ý nhóm trên giao diện, KHÔNG dùng để chặn — dùng nó để
// chặn là chặn theo một câu trả lời cho câu hỏi khác.
func ownedByToProvider(ownedBy string, known map[string]bool) string {
	owner := strings.ToLower(strings.TrimSpace(ownedBy))
	if known[owner] {
		return owner
	}
	// Nhà cung cấp khai trong khối openai-compatibility của config: máy chủ
	// báo owned_by là tên khối ("RelayGate"), còn danh mục, hệ số và dòng
	// chốt gọi nó là "openai-compatible-relaygate". Thiếu phép ánh xạ này thì
	// cột nhà cung cấp của bảng giá dùng một hệ tên riêng, và không cách nào
	// đặt hệ số của một nhà cung cấp cạnh đúng giá của nó.
	if compat := "openai-compatible-" + owner; known[compat] {
		return compat
	}
	switch owner {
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
	return owner
}

// ProviderMapper dựng hàm đưa một model đang phục vụ về tên nhà cung cấp mà hệ
// số và dòng chốt dùng, theo danh sách nhà cung cấp ĐANG CÓ lúc gọi.
//
// Gợi ý đã lưu trong host_models thắng khi nó còn là một nhà cung cấp đang có;
// không thì ánh xạ lại từ owned_by. Cột ấy chỉ được viết lại ở lượt làm tươi
// model, nên một màn hình đọc thẳng nó sẽ mang tên cũ cho tới lượt làm tươi kế.
func ProviderMapper(db *store.DB) (func(ownedBy, hint string) string, error) {
	known, err := providerHints(db)
	if err != nil {
		return nil, err
	}
	return func(ownedBy, hint string) string {
		if known[strings.ToLower(strings.TrimSpace(hint))] {
			return hint
		}
		return ownedByToProvider(ownedBy, known)
	}, nil
}

// ServedModels đọc bảng host_models.
func ServedModels(db *store.DB) ([]Model, error) {
	if db == nil {
		return nil, fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	rows, errQuery := db.SQL().Query(
		`SELECT model, owned_by, provider_hint, seen_at FROM host_models ORDER BY model`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh sách model: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Model, 0, 32)
	for rows.Next() {
		var m Model
		if errScan := rows.Scan(&m.Model, &m.OwnedBy, &m.ProviderHint, &m.SeenAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng model: %w", errScan)
		}
		out = append(out, m)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt model: %w", errRows)
	}
	return out, nil
}

// ServedLookup dựng hàm tra cứu cho policy.CheckModelServed.
//
// Hàm trả về (cóPhụcVụ, cóBằngChứng). BẢNG RỖNG LÀ KHÔNG CÓ BẰNG CHỨNG, không
// phải "không phục vụ gì cả": chưa lần làm tươi nào chạy trót lọt thì cổng
// kiểm model phải cho qua, để một lần máy chủ khởi động lại không chặn sạch
// lưu lượng. Đọc lỗi cũng trả về không có bằng chứng, cùng lý do.
//
// Khi chưa có bằng chứng thì vế đầu trả TRUE, dù nó vô nghĩa theo hợp đồng.
// Đó là chiều an toàn: một người gọi lỡ bỏ vế thứ hai sẽ cho qua chứ không
// chặn sạch lưu lượng vì một bảng chưa kịp làm tươi.
func ServedLookup(db *store.DB) func(string) (bool, bool) {
	models, errList := ServedModels(db)
	if errList != nil || len(models) == 0 {
		return func(string) (bool, bool) { return true, false }
	}
	set := make(map[string]bool, len(models))
	for _, m := range models {
		set[strings.ToLower(strings.TrimSpace(m.Model))] = true
	}
	return func(name string) (bool, bool) {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			return true, false
		}
		if set[name] {
			return true, true
		}
		// "gpt-5.5(high)" là gpt-5.5 kèm mức suy luận: danh sách model của máy chủ
		// chỉ có tên gốc, và máy chủ tự cắt hậu tố ấy.
		base, _, _ := tokens.SplitLevel(name)
		return set[strings.TrimSpace(base)], true
	}
}

// OwnerOf trả owned_by của một model trong danh sách CPA đang phục vụ, bỏ qua hoa thường và hậu tố
// mức suy luận; rỗng khi không có.
func OwnerOf(db *store.DB, model string) string {
	base, _, _ := tokens.SplitLevel(strings.TrimSpace(model))
	var owner string
	_ = db.SQL().QueryRow(`SELECT owned_by FROM host_models WHERE model = ? COLLATE NOCASE LIMIT 1`, base).Scan(&owner)
	return owner
}
