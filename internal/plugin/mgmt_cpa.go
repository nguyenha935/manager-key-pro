package plugin

import (
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/store"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// Nguồn provider/model là CPA, không phải danh sách ngoài.
//
// Trước đây catalog chỉ được nuôi bằng scheduler.pick (chỉ thấy account khi đã
// có traffic) và bằng cách đọc file config/auth-dir. Cả hai đều là suy đoán về
// cái host đang có. host.auth.list là câu trả lời của CHÍNH host: mọi credential
// nó đang route tới, kèm provider, trạng thái, và số thành công/thất bại.
//
// Panel đọc thêm /v0/management/auth-files/models cho danh sách model của từng
// auth (registry của host), vì host callback không có method tương ứng.

// hostAuthEntry là các field của pluginapi.HostAuthFileEntry mà plugin dùng.
type hostAuthEntry struct {
	ID            string `json:"id"`
	AuthIndex     string `json:"auth_index"`
	Name          string `json:"name"`
	Type          string `json:"type"`
	Provider      string `json:"provider"`
	Label         string `json:"label"`
	Status        string `json:"status"`
	StatusMessage string `json:"status_message"`
	Disabled      bool   `json:"disabled"`
	Unavailable   bool   `json:"unavailable"`
	RuntimeOnly   bool   `json:"runtime_only"`
	Source        string `json:"source"`
	Email         string `json:"email"`
	ProjectID     string `json:"project_id"`
	AccountType   string `json:"account_type"`
	Account       string `json:"account"`
	Priority      int    `json:"priority"`
	Success       int64  `json:"success"`
	Failed        int64  `json:"failed"`
}

// fetchHostAuths asks the host for its live credential list.
func fetchHostAuths() ([]hostAuthEntry, error) {
	raw, errCall := hostRPC("host.auth.list", map[string]any{})
	if errCall != nil {
		return nil, errCall
	}
	var resp struct {
		Files []hostAuthEntry `json:"files"`
	}
	if errUnmarshal := json.Unmarshal(raw, &resp); errUnmarshal != nil {
		return nil, errUnmarshal
	}
	return resp.Files, nil
}

// authRefID is the identity the rest of the plugin uses for one credential: the
// same string CPA hands the scheduler as candidate ID, so bindings and
// usage_records.upstream_account line up with it.
func authRefID(entry hostAuthEntry) string {
	if id := strings.TrimSpace(entry.ID); id != "" {
		return id
	}
	if idx := strings.TrimSpace(entry.AuthIndex); idx != "" {
		return idx
	}
	return strings.TrimSpace(entry.Name)
}

func authProvider(entry hostAuthEntry) string {
	if p := strings.TrimSpace(entry.Provider); p != "" {
		return p
	}
	return strings.TrimSpace(entry.Type)
}

// authStatus collapses the host's three flags into one word the panel shows.
// disabled and unavailable are separate booleans upstream; an operator only
// needs to know whether this credential can serve right now, and why not.
func authStatus(entry hostAuthEntry) string {
	switch {
	case entry.Disabled:
		return "disabled"
	case entry.Unavailable:
		return "unavailable"
	case strings.TrimSpace(entry.Status) != "":
		return strings.TrimSpace(entry.Status)
	default:
		return "active"
	}
}

// SyncHostAuths mirrors the host's credential list into upstream_accounts so the
// pickers, bindings validation and analytics labels all resolve names even when
// no request has been routed yet. Models stay whatever the catalog already knew:
// the host callback does not carry them, and overwriting with an empty list
// would erase what scheduler.pick observed.
func SyncHostAuths(db *store.DB) (int, error) {
	entries, errList := fetchHostAuths()
	if errList != nil {
		return 0, errList
	}
	// Admin vừa thêm api-key vào config.yaml: CPA tự nạp (file watcher) nên
	// credential phục vụ được ngay, nhưng plugin chỉ đọc file lúc boot nên panel
	// chưa có đuôi key và hiện "không đọc được key". Đọc lại file NGAY khi thấy
	// dấu hiệu — id lạ hoặc credential thiếu đuôi — thay vì bắt admin bấm
	// "Quét lại". Chỉ đọc khi có dấu hiệu, không đọc mỗi lần đồng bộ.
	// app có thể CHƯA được gán khi hàm này chạy trong goroutine lúc boot; lúc đó
	// Boot đã có đường import config riêng nên bỏ qua ở đây là đủ.
	configPath := ""
	if app != nil {
		configPath = app.portalCfg.CPAConfigPath
	}
	if path := configPath; path != "" {
		ids := make([]string, 0, len(entries))
		for _, entry := range entries {
			if id := authRefID(entry); id != "" {
				ids = append(ids, id)
			}
		}
		if catalog.HasUnknownSynthesizedID(db, ids) || len(catalog.MissingTailIDs(db)) > 0 {
			if errImport := catalog.ImportFromCPAConfig(db, path); errImport != nil {
				log.Printf("[mkp] doc lai config sau khi thay credential moi: %v", errImport)
			} else {
				log.Printf("[mkp] doc lai config.yaml: co credential moi hoac thieu duoi key")
			}
		}
	}

	count := 0
	hostIDs := map[string]bool{}
	for _, entry := range entries {
		id := authRefID(entry)
		provider := authProvider(entry)
		if id == "" || provider == "" {
			continue
		}
		hostIDs[id] = true
		if errUpsert := db.UpstreamAccounts().Upsert(store.UpstreamAccount{
			ID:          id,
			Provider:    provider,
			AccountType: strings.TrimSpace(entry.AccountType),
			Source:      store.AccountSourceConfig,
			Status:      authStatus(entry),
		}); errUpsert != nil {
			continue
		}
		count++
	}
	// Chỉ đánh dấu stale các hàng id kiểu config-* — id bịa thời trước khi biết
	// cách tính ID bằng hash, remapLegacyBindings đã chuyển mọi binding sang id
	// hash nên chúng không còn đại diện credential nào thật.
	//
	// KHÔNG đánh dấu theo "vắng mặt trong host list": host.auth.list chỉ trả
	// credential CÓ FILE. API key khai trong config.yaml host tổng hợp lúc chạy
	// và không xuất hiện ở đó — luật cũ đã tự sai khi đóng dấu stale lên chính
	// hai id hash claude:apikey:* đang được gán.
	//
	// Đánh dấu stale là chưa đủ: hàng vẫn nằm trong DB nên mọi bảng/picker đọc
	// UpstreamAccounts().List() vẫn phải nhớ lọc nó ra, và chỗ nào quên lọc thì
	// CÙNG một api-key lại hiện hai dòng "không còn trên host". Xoá hẳn hàng nào
	// không còn binding trỏ tới; hàng còn binding thì giữ + đóng dấu stale để
	// admin thấy mà gán lại.
	if n, errDel := db.UpstreamAccounts().DeleteLegacyConfigRows(); errDel != nil {
		log.Printf("[mkp] xoa hang catalog config-* that bai: %v", errDel)
	} else if n > 0 {
		log.Printf("[mkp] da xoa %d hang catalog config-* khong con binding", n)
	}
	for _, acc := range accountsWithoutHost(configDirIDs(db), hostIDs) {
		_ = db.UpstreamAccounts().Upsert(store.UpstreamAccount{
			ID: acc.ID, Provider: acc.Provider, Source: acc.Source, Status: "stale",
		})
	}
	return count, nil
}

// accountsWithoutHost returns catalog rows whose id starts with "config-" (the
// invented legacy shape) — those are the only ids provably dead.
func accountsWithoutHost(all []store.UpstreamAccount, hostIDs map[string]bool) []store.UpstreamAccount {
	out := make([]store.UpstreamAccount, 0)
	for _, acc := range all {
		if hostIDs[acc.ID] {
			continue
		}
		if strings.HasPrefix(acc.ID, "config-") {
			out = append(out, acc)
		}
	}
	return out
}

// configDirIDs is a thin indirection so the loop above reads clearly.
func configDirIDs(db *store.DB) []store.UpstreamAccount {
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil {
		return nil
	}
	return accounts
}

// catalogFresh giữ mốc lần cuối catalog được đối chiếu với host, để đường ĐỌC
// tự làm tươi thay vì chờ admin bấm nút.
//
// Vì sao cần: trước bản này chỉ có HAI chỗ gọi SyncHostAuths — lúc boot và nút
// "Quét lại CPA". Giữa hai lần đó danh sách credential đóng băng, nên admin thêm
// key vào config.yaml (CPA nạp ngay, phục vụ được ngay) mà trang vẫn hiện danh
// sách cũ, và tải lại trang bao nhiêu lần cũng không đổi. Luồng đúng là mỗi lần
// tải trang đều đối chiếu lại.
//
// TTL 5 giây lấy đúng con số của bảng giá 9Router (CACHE_TTL_MS): đủ để một lần
// tải trang gọi bốn endpoint mà chỉ đối chiếu một lần, và đủ ngắn để F5 sau khi
// sửa config là thấy ngay.
var catalogFresh struct {
	mu       sync.Mutex
	last     int64
	inFlight bool
}

const catalogFreshTTLMs = 5_000

// ensureCatalogFresh đối chiếu catalog với host nếu lần gần nhất đã quá TTL.
//
// KHÔNG giữ lock trong lúc gọi host. Đây là điểm quan trọng: hostRPC là một lời
// gọi C không có deadline, nên nếu giữ lock suốt lời gọi thì một host treo sẽ
// treo CẢ BỐN endpoint của trang — biến việc "làm tươi khi đọc" thành cách mới
// để trang chết. Thay vào đó lock chỉ bảo vệ hai biến: ai đến sau mà thấy có
// người đang đối chiếu thì ĐI TIẾP với dữ liệu hiện có, không xếp hàng.
//
// Mốc được ghi TRƯỚC khi gọi, kể cả khi lát nữa gọi lỗi: host không trả lời thì
// thử lại ngay trong cùng lần tải trang cũng không làm nó trả lời, chỉ làm trang
// chậm gấp đôi. Hết TTL thì thử lại.
func ensureCatalogFresh() {
	if app == nil || app.db == nil {
		return
	}
	catalogFresh.mu.Lock()
	now := store.Now()
	if catalogFresh.inFlight || now-catalogFresh.last < catalogFreshTTLMs {
		catalogFresh.mu.Unlock()
		return
	}
	catalogFresh.last = now
	catalogFresh.inFlight = true
	catalogFresh.mu.Unlock()

	defer func() {
		catalogFresh.mu.Lock()
		catalogFresh.inFlight = false
		catalogFresh.mu.Unlock()
	}()
	if _, errSync := SyncHostAuths(app.db); errSync != nil {
		log.Printf("[mkp] doi chieu catalog voi host that bai: %v", errSync)
	}
}

// mgmtCPAAuths serves GET /cpa/auths: the host's own credential list, enriched
// with what the plugin knows about each one (base_url and observed models from
// the catalog). This is what the pricing page and the key pickers read.
func mgmtCPAAuths() ([]byte, error) {
	// Đường ĐỌC tự làm tươi: nút "Quét lại CPA" còn đó để ép ngay, nhưng nó
	// không còn là đường DUY NHẤT để danh sách đúng.
	// Read-only path: use the current catalog snapshot; refresh is explicit.

	type authView struct {
		ID          string   `json:"id"`
		Provider    string   `json:"provider"`
		Label       string   `json:"label"`
		Name        string   `json:"name"`
		Status      string   `json:"status"`
		StatusNote  string   `json:"status_note"`
		AccountType string   `json:"account_type"`
		Email       string   `json:"email"`
		Source      string   `json:"source"`
		BaseURL     string   `json:"base_url"`
		Models      []string `json:"models"`
		Success     int64    `json:"success"`
		Failed      int64    `json:"failed"`
		Priority    int      `json:"priority"`
		FromHost    bool     `json:"from_host"`
		// Tail là 2 ký tự cuối api-key (settings upstream_tail.<id>) — cùng với
		// BaseURL, đây là HAI thứ duy nhất nhận diện credential cho người vận
		// hành, vì cả hai đều do chính họ gõ vào config.yaml. Băm id của CPA thì
		// không đối chiếu được với gì cả.
		Tail string `json:"tail"`
		// Success/Failed ở trên là số CỦA PHIÊN HOST hiện tại — CPA đếm lại từ 0
		// mỗi lần khởi động, nên chúng không nói được credential nào tồi.
		// LogSuccess/LogFailed là số BỀN, đếm từ request_attempts của plugin.
		//
		// Vì sao phải có: trang bảng giá đã đọc log_success/log_failed từ f002851
		// nhưng KHÔNG dòng Go nào phát ra chúng, nên cột hiện 0 / 0 cho mọi hàng —
		// kể cả openai-compatibility:qwencoder:1309e3b953d5 với 0 thành công trên
		// 2.380 lượt, đúng cái credential mà cột này tồn tại để chỉ ra.
		LogSuccess int64 `json:"log_success"`
		LogFailed  int64 `json:"log_failed"`
	}

	// Đếm một lượt cho cả danh sách, như credTails ở dưới. Lỗi đọc chỉ làm cột
	// hiện 0 chứ không được làm sập cả trang: danh sách credential vẫn là thông
	// tin dùng được khi thiếu con số thống kê.
	credOutcomes := map[string]store.CredentialOutcomes{}
	if counts, errCounts := app.db.RequestAttempts().OutcomeCountsByCredential(); errCounts == nil {
		credOutcomes = counts
	} else {
		log.Printf("[mkp] dem ket qua theo credential that bai: %v", errCounts)
	}

	// Đuôi key đọc một lượt cho cả danh sách.
	credTails := map[string]string{}
	if rows, errMeta := app.db.SQL().Query(
		`SELECT key, value FROM settings WHERE key LIKE ?`,
		upstreamTailSettingPrefix+"%"); errMeta == nil {
		for rows.Next() {
			var k, v string
			if errScan := rows.Scan(&k, &v); errScan != nil || v == "" {
				continue
			}
			credTails[strings.TrimPrefix(k, upstreamTailSettingPrefix)] = v
		}
		_ = rows.Close()
	}

	// Catalog rows first: they carry base_url and the models actually observed.
	catalogByID := map[string]store.UpstreamAccount{}
	if accounts, errList := app.db.UpstreamAccounts().List(); errList == nil {
		for _, acc := range accounts {
			catalogByID[acc.ID] = acc
		}
	}

	out := make([]authView, 0, len(catalogByID)+4)
	seen := map[string]bool{}
	hostErr := ""
	entries, errHost := fetchHostAuths()
	if errHost != nil {
		hostErr = errHost.Error()
	}
	for _, entry := range entries {
		id := authRefID(entry)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		acc := catalogByID[id]
		label := strings.TrimSpace(entry.Label)
		if label == "" {
			label = strings.TrimSpace(entry.Email)
		}
		if label == "" {
			label = strings.TrimSpace(entry.Name)
		}
		out = append(out, authView{
			ID: id, Provider: authProvider(entry), Label: label,
			Name: strings.TrimSpace(entry.Name), Status: authStatus(entry),
			StatusNote:  strings.TrimSpace(entry.StatusMessage),
			AccountType: strings.TrimSpace(entry.AccountType),
			Email:       strings.TrimSpace(entry.Email),
			Source:      strings.TrimSpace(entry.Source),
			BaseURL:     acc.BaseURL, Models: acc.Models,
			Success: entry.Success, Failed: entry.Failed,
			Priority: entry.Priority, FromHost: true,
			Tail:       credTails[id],
			LogSuccess: credOutcomes[id].Succeeded,
			LogFailed:  credOutcomes[id].Failed,
		})
	}
	// Anything the catalog knows but the host did not report: a credential that
	// was removed, or a host too old for the callback. It stays visible and
	// marked, because bindings may still point at it.
	for id, acc := range catalogByID {
		if seen[id] {
			continue
		}
		email := ""
		if strings.EqualFold(acc.AccountType, "oauth") {
			email = oauthEmailFromID(id)
		}
		out = append(out, authView{
			ID: id, Provider: acc.Provider, Label: orText(email, id), Name: id,
			Status: orText(acc.Status, "unknown"), AccountType: acc.AccountType,
			Email:  email,
			Source: acc.Source, BaseURL: acc.BaseURL, Models: acc.Models,
			FromHost: false,
			Tail:     credTails[id],
			// Credential đã rút khỏi host VẪN phải hiện số: nó chính là hàng cần
			// soi, và số lượt nó từng hỏng không mất đi khi nó rời config.
			LogSuccess: credOutcomes[id].Succeeded,
			LogFailed:  credOutcomes[id].Failed,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		return out[i].ID < out[j].ID
	})

	// Provider summary: how many credentials each provider has, and how many can
	// serve right now. The pricing page's provider multiplier picker is built
	// from this instead of a hand-typed name.
	type providerView struct {
		Provider string   `json:"provider"`
		Accounts int      `json:"accounts"`
		Ready    int      `json:"ready"`
		Models   []string `json:"models"`
	}
	byProvider := map[string]*providerView{}
	for _, v := range out {
		pv := byProvider[v.Provider]
		if pv == nil {
			pv = &providerView{Provider: v.Provider}
			byProvider[v.Provider] = pv
		}
		pv.Accounts++
		if v.Status == "active" {
			pv.Ready++
		}
		pv.Models = append(pv.Models, v.Models...)
	}
	providers := make([]providerView, 0, len(byProvider))
	for _, pv := range byProvider {
		pv.Models = dedupeSorted(pv.Models)
		providers = append(providers, *pv)
	}
	sort.Slice(providers, func(i, j int) bool { return providers[i].Provider < providers[j].Provider })

	return mgmtJSON(http.StatusOK, map[string]any{
		"auths":          out,
		"providers":      providers,
		"host_reachable": errHost == nil,
		"host_error":     hostErr,
	})
}

// mgmtCPASync re-reads the host credential list on demand: an operator who just
// added an account in CPA should not have to restart anything to see it here.
func mgmtCPASync() ([]byte, error) {
	// Đọc config.yaml TRƯỚC: đó là nơi duy nhất biết đuôi api-key (2 ký tự cuối)
	// và là căn cứ để dọn credential admin đã bỏ. Chỉ gọi host.auth.list thì key
	// vừa thêm vào config sẽ không có đuôi để hiện, và key vừa xoá vẫn nằm lại
	// làm mọi chỗ đếm sai.
	imported := 0
	if path := app.portalCfg.CPAConfigPath; path != "" {
		if errImport := catalog.ImportFromCPAConfig(app.db, path); errImport != nil {
			log.Printf("[mkp] cpa sync: doc config that bai: %v", errImport)
		} else {
			imported = 1
		}
		// Quét lại cả auth-dir: credential OAuth chỉ nằm ở file, và CPA ĐỔI TÊN
		// file khi nạp lại nên tên cũ phải được dọn ngay tại đây. Không có vế này
		// thì nút "Quét lại" sửa được api-key nhưng để nguyên hàng trùng của
		// tài khoản OAuth cho tới lần restart sau.
		catalog.SyncAuthDirs(app.db, authDirCandidates(path))
	}
	count, errSync := SyncHostAuths(app.db)
	if errSync != nil {
		return mgmtJSON(http.StatusBadGateway, map[string]any{
			"error": "không đọc được danh sách credential của CPA: " + errSync.Error(),
		})
	}
	audit("admin", "cpa.auth_sync", "", "", "{}")
	// Nút vừa đối chiếu xong: dập mốc để lần đọc ngay sau đó không đối chiếu lần
	// nữa cho cùng một trạng thái.
	catalogFresh.mu.Lock()
	catalogFresh.last = store.Now()
	catalogFresh.mu.Unlock()
	return mgmtJSON(http.StatusOK, map[string]any{
		"synced": count, "config_reloaded": imported == 1,
	})
}

func orText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func dedupeSorted(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
