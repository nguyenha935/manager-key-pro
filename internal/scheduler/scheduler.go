// Package scheduler implements the per-key upstream credential binding
// (design §2.4): each key may pin CPA auth accounts with a share percentage;
// scheduler.pick filters the host's candidates to the bound accounts and picks
// one weighted by share_percent. Requests without an MKP key are never handled
// (Handled=false) so non-plugin traffic is untouched.
package scheduler

import (
	"database/sql"
	"encoding/json"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// PickRequest mirrors pluginapi.SchedulerPickRequest (fields we use).
type PickRequest struct {
	Provider   string          `json:"Provider"`
	Providers  []string        `json:"Providers"`
	Model      string          `json:"Model"`
	Stream     bool            `json:"Stream"`
	Options    PickOptions     `json:"Options"`
	Candidates []AuthCandidate `json:"Candidates"`
}

type PickOptions struct {
	Headers  map[string][]string `json:"Headers,omitempty"`
	Metadata map[string]any      `json:"Metadata,omitempty"`
}

// AuthCandidate mirrors pluginapi.SchedulerAuthCandidate.
type AuthCandidate struct {
	ID         string            `json:"ID"`
	Provider   string            `json:"Provider"`
	Priority   int               `json:"Priority"`
	Status     string            `json:"Status"`
	Attributes map[string]string `json:"Attributes"`
	Metadata   map[string]any    `json:"Metadata"`
}

// PickResponse mirrors pluginapi.SchedulerPickResponse.
type PickResponse struct {
	AuthID          string `json:"AuthID,omitempty"`
	DelegateBuiltin string `json:"DelegateBuiltin,omitempty"`
	Handled         bool   `json:"Handled"`
}

// Binding mirrors one key_account_bindings row.
type Binding struct {
	ID           int64  `json:"id"`
	KeyID        string `json:"key_id"`
	AccountRef   string `json:"account_ref"`
	AccountType  string `json:"account_type"`
	SharePercent int64  `json:"share_percent"`
	Priority     int64  `json:"priority"`
	Enabled      bool   `json:"enabled"`
}

// ListBindings returns all bindings of a key (enabled first).
func ListBindings(db *store.DB, keyID string) ([]Binding, error) {
	rows, err := db.SQL().Query(`
		SELECT id, key_id, account_ref, COALESCE(account_type,''), share_percent, priority, enabled
		FROM key_account_bindings WHERE key_id = ?
		ORDER BY enabled DESC, priority ASC, id ASC`, keyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Binding
	for rows.Next() {
		var b Binding
		var enabled int
		if errScan := rows.Scan(&b.ID, &b.KeyID, &b.AccountRef, &b.AccountType,
			&b.SharePercent, &b.Priority, &enabled); errScan != nil {
			return nil, errScan
		}
		b.Enabled = enabled != 0
		out = append(out, b)
	}
	if out == nil {
		out = []Binding{}
	}
	return out, nil
}

// SetBindings replaces the binding set of one key in a transaction.
func SetBindings(db *store.DB, keyID string, bindings []Binding) error {
	if _, errUser := db.Keys().ByID(keyID); errUser != nil {
		return errUser
	}
	total := int64(0)
	for _, b := range bindings {
		if b.SharePercent < 0 || b.SharePercent > 100 {
			return errBadShare
		}
		if strings.TrimSpace(b.AccountRef) == "" {
			return errEmptyRef
		}
		total += b.SharePercent
	}
	if len(bindings) > 0 && total > 100 {
		return errShareOverflow
	}
	return db.Tx(func(tx *sql.Tx) error {
		if _, errDel := tx.Exec(`DELETE FROM key_account_bindings WHERE key_id = ?`, keyID); errDel != nil {
			return errDel
		}
		for _, b := range bindings {
			enabled := 0
			if b.Enabled {
				enabled = 1
			}
			share := b.SharePercent
			if share <= 0 {
				share = 100
			}
			if _, errIns := tx.Exec(`
				INSERT INTO key_account_bindings (key_id, account_ref, account_type, share_percent, priority, enabled, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				keyID, strings.TrimSpace(b.AccountRef), b.AccountType, share, b.Priority, enabled, store.Now()); errIns != nil {
				return errIns
			}
		}
		return nil
	})
}

type bindingError string

func (e bindingError) Error() string { return string(e) }

const (
	errBadShare      = bindingError("share_percent must be 0-100")
	errEmptyRef      = bindingError("account_ref is required")
	errShareOverflow = bindingError("total share_percent exceeds 100")
)

// pickState keeps a weighted round-robin cursor per key so consecutive requests
// spread across accounts according to share_percent.
var (
	mu      sync.Mutex
	cursors = map[string]int{}
)

// Decision là kết quả của một lần pick. Ba lối ra, không phải hai.
//
//	Refuse=false, Resp.Handled=false  → host tự chọn (không phải traffic của mkp,
//	                                    hoặc key này không khai gì để mkp phải chen vào)
//	Refuse=false, Resp có AuthID      → mkp chọn credential
//	Refuse=true                       → mkp TỪ CHỐI, request phải dừng
//
// Lối thứ ba bắt buộc là một ERROR trả về từ scheduler.pick, không phải một
// PickResponse rỗng. Đo trên nguồn host: normalizeSchedulerResponse
// (internal/pluginhost/scheduler.go) chấm Handled=true mà AuthID và
// DelegateBuiltin đều rỗng là "missing auth id or delegate" rồi ĐỔI NÓ THÀNH
// not-handled, nên host chạy selector của chính nó và request vẫn đi qua đúng
// cái provider vừa bị chặn. Ngược lại errPick != nil được callScheduler trả
// nguyên lên pickViaPluginScheduler (conductor_selection.go) và request dừng.
type Decision struct {
	Resp   PickResponse
	Refuse bool
	Code   string // provider_not_allowed | binding_unavailable
	Reason string // câu hiện cho client, tiếng Việt như mọi lỗi khác của plugin
	Status int    // HTTP status gửi kèm envelope lỗi (host đọc http_status)
}

func refuse(code, reason string, status int) Decision {
	return Decision{Refuse: true, Code: code, Reason: reason, Status: status}
}

// HandlePick resolves the MKP key from the request headers, applies its provider
// allowlist and credential bindings, and returns one of the three decisions
// above. Requests without an MKP key are never touched.
//
// Thứ tự CÓ CHỦ Ý: allowlist provider chạy trước bindings. Allowlist là câu trả
// lời "key này được phép đi qua nhà cung cấp nào", bindings là "trong số được
// phép thì đi qua credential nào" — lọc theo thứ tự ngược lại sẽ để một binding
// trỏ vào provider bị cấm vẫn chạy.
func HandlePick(db *store.DB, req PickRequest, keyHash string) Decision {
	if keyHash == "" {
		return Decision{}
	}
	key, errKey := db.Keys().ByHash(keyHash)
	if errKey != nil {
		return Decision{}
	}

	// Allowlist provider được thi hành Ở ĐÂY, không phải ở intercept_before: tầng
	// admission không có provider nào để xét (CPA chọn credential sau đó), nên
	// cổng cũ ở tầng ấy luôn được truyền chuỗi rỗng và luôn cho qua. Hook này là
	// điểm đầu tiên provider thật sự đã biết.
	candidates := req.Candidates
	narrowed := false
	if len(key.AllowedProviders) > 0 {
		if strings.TrimSpace(req.Provider) != "" {
			if !providerListed(key, req.Provider) {
				return refuse("provider_not_allowed",
					"key này không được phép dùng nhà cung cấp "+strings.TrimSpace(req.Provider),
					403)
			}
			// NHÀ CUNG CẤP ĐƯỢC PHÉP RỒI VẪN PHẢI CẮT THEO CREDENTIAL.
			//
			// Bản trước dừng ở đây, nên một mục "codex:<id>" chỉ chặn được ở chế độ
			// mixed — đường một-provider bỏ qua nó và cho cả 7 credential codex đi
			// qua. Cùng một allowlist mà hai đường thi hành khác nhau là lỗi khó
			// thấy nhất: nó chỉ sai ở đúng những request host gửi kèm Provider.
			//
			// Chỉ cắt khi key thật sự khai credential cho provider này; khai tên
			// provider thuần thì mọi candidate của nó vẫn đi qua nguyên vẹn.
			if keyPinsCredential(key, req.Provider) {
				allowed := make([]AuthCandidate, 0, len(candidates))
				for _, cand := range candidates {
					if candidateListed(key, cand) {
						allowed = append(allowed, cand)
					}
				}
				if len(allowed) == 0 {
					return refuse("provider_not_allowed",
						"không credential nào của nhà cung cấp này được phép dùng cho key", 403)
				}
				narrowed = len(allowed) != len(candidates)
				candidates = allowed
			}
		} else {
			// Chế độ "mixed": host gộp nhiều provider vào một lần pick và để
			// Provider rỗng, provider thật nằm ở TỪNG candidate. Ở đây từ chối cả
			// lượt là quá tay — chỉ cần cắt danh sách xuống phần được phép. Một
			// candidate không khai provider bị cắt luôn: không đọc được provider
			// thì không chứng minh được nó nằm trong allowlist.
			allowed := make([]AuthCandidate, 0, len(candidates))
			for _, cand := range candidates {
				// Vế CHẶT: đọc cả id, nên mục "provider:<id>" cắt được xuống đúng
				// một credential. Đây là chỗ duy nhất có đủ dữ kiện để làm việc đó.
				if candidateListed(key, cand) {
					allowed = append(allowed, cand)
				}
			}
			if len(allowed) == 0 {
				return refuse("provider_not_allowed",
					"không có credential nào thuộc nhà cung cấp key này được phép dùng", 403)
			}
			narrowed = len(allowed) != len(candidates)
			candidates = allowed
		}
	}

	bindings, errList := ListBindings(db, key.ID)
	if errList != nil {
		// Đọc bindings lỗi mà allowlist đã cắt danh sách thì KHÔNG được trả lại
		// cho host: host không biết allowlist và sẽ chọn lại trong cả danh sách
		// gốc. Chọn trong phần đã lọc là lựa chọn an toàn duy nhất còn lại.
		if narrowed {
			return pickAmong(key.ID, equalShares(candidates))
		}
		return Decision{}
	}
	eligible := matchBindings(candidates, bindings, req.Provider)
	if hasEnabled(bindings) {
		if len(eligible) == 0 {
			// Trước đây chỗ này delegate round-robin trên TOÀN BỘ credential của
			// host, trong khi trang admin viết "gán rồi thì request của key chỉ đi
			// qua các credential ở đây". Gán credential là một quyết định, không
			// phải một gợi ý: không có cái nào dùng được thì dừng, chứ không lặng
			// lẽ đi qua account khác.
			return refuse("binding_unavailable",
				"không credential nào được gán cho key này đang dùng được", 503)
		}
		return pickAmong(key.ID, eligible)
	}
	if narrowed {
		// Không có binding nào, nhưng allowlist đã cắt danh sách: phải tự chọn.
		return pickAmong(key.ID, equalShares(candidates))
	}
	return Decision{}
}

// weighted là một candidate kèm trọng số dùng để chia lượt.
type weighted struct {
	candidate AuthCandidate
	share     int64
}

func equalShares(candidates []AuthCandidate) []weighted {
	out := make([]weighted, 0, len(candidates))
	for _, cand := range candidates {
		out = append(out, weighted{candidate: cand, share: 1})
	}
	return out
}

func hasEnabled(bindings []Binding) bool {
	for _, b := range bindings {
		if b.Enabled {
			return true
		}
	}
	return false
}

// matchBindings giữ lại các candidate được một binding đang bật trỏ tới.
func matchBindings(candidates []AuthCandidate, bindings []Binding, provider string) []weighted {
	out := make([]weighted, 0, len(candidates))
	for _, cand := range candidates {
		for _, b := range bindings {
			if !b.Enabled {
				continue
			}
			if !candidateMatches(cand.ID, b.AccountRef, providerOf(cand, provider)) {
				continue
			}
			share := b.SharePercent
			if share <= 0 {
				share = 1
			}
			out = append(out, weighted{candidate: cand, share: share})
			break
		}
	}
	return out
}

// providerOf trả provider của một candidate, lùi về provider của cả lượt pick khi
// candidate không khai. Cần cho candidateMatches ở chế độ mixed, nơi req.Provider
// rỗng nhưng account_ref lại lưu dạng "provider:kind:id".
func providerOf(cand AuthCandidate, fallback string) string {
	if strings.TrimSpace(cand.Provider) != "" {
		return cand.Provider
	}
	return fallback
}

// pickAmong chia lượt theo trọng số bằng một con trỏ quay theo key.
func pickAmong(keyID string, eligible []weighted) Decision {
	if len(eligible) == 0 {
		return Decision{}
	}
	if len(eligible) == 1 {
		return Decision{Resp: PickResponse{AuthID: eligible[0].candidate.ID, Handled: true}}
	}
	mu.Lock()
	cursor := cursors[keyID]
	cursors[keyID] = cursor + 1
	mu.Unlock()

	var total int64
	for _, e := range eligible {
		total += e.share
	}
	if total <= 0 {
		return Decision{Resp: PickResponse{AuthID: eligible[0].candidate.ID, Handled: true}}
	}
	slot := int64(cursor) % total
	var acc int64
	for _, e := range eligible {
		acc += e.share
		if slot < acc {
			return Decision{Resp: PickResponse{AuthID: e.candidate.ID, Handled: true}}
		}
	}
	return Decision{Resp: PickResponse{AuthID: eligible[0].candidate.ID, Handled: true}}
}

// candidateMatches reports whether a host candidate matches a stored binding
// reference. Bindings store either the bare auth file ID or the full
// "provider:kind:id" AuthID; both forms must match.
func candidateMatches(candidateID, accountRef, provider string) bool {
	candidateID = strings.TrimSpace(candidateID)
	accountRef = strings.TrimSpace(accountRef)
	if candidateID == "" || accountRef == "" {
		return false
	}
	if candidateID == accountRef {
		return true
	}
	// accountRef may be "provider:kind:id" — its tail must equal candidateID.
	if parts := strings.Split(accountRef, ":"); len(parts) == 3 {
		if parts[2] == candidateID && strings.EqualFold(parts[0], provider) {
			return true
		}
	}
	// Or the reverse: candidate is the full form, ref is the tail.
	if parts := strings.Split(candidateID, ":"); len(parts) == 3 {
		if parts[2] == accountRef {
			return true
		}
	}
	return false
}

// MarshalPick is a helper for the plugin RPC envelope.
func MarshalPick(resp PickResponse) string {
	raw, err := json.Marshal(resp)
	if err != nil {
		return `{"Handled":false}`
	}
	return string(raw)
}

// ALLOWLIST NHẬN HAI HÌNH DẠNG, và đây là điểm khác bản trước.
//
// Trước bản này allowlist chỉ lưu được TÊN PROVIDER, nên một key muốn chỉ dùng MỘT
// trong 7 credential codex thì không có cách nào khai. Trang admin lại hiện một dòng
// cho mỗi credential trong khi giá trị chọn là tên provider — tick một dòng là cho
// phép cả 7, và 7 ô đó chỉ là một giá trị thật. Ô hứa nhiều hơn nó làm được.
//
// Hai hình dạng hợp lệ:
//
//	"codex"                 — cả nhà cung cấp, mọi credential của nó
//	"codex:<credential-id>" — ĐÚNG một credential
//
// Tên provider thuần vẫn phải hoạt động: mọi key đang chạy đều khai theo dạng đó, và
// đổi ý nghĩa của dữ liệu cũ là chặn oan lưu lượng thật.
const providerCredSep = ":"

// splitProviderEntry tách một mục allowlist thành (provider, credential-id).
// credential-id rỗng nghĩa là mục đó nói về CẢ nhà cung cấp.
//
// Tách bằng dấu ":" ĐẦU TIÊN: id credential của CPA có dạng "claude:apikey:8da3a8c3"
// — chính nó chứa nhiều dấu hai chấm, nên tách từ phải sang là cắt sai.
func splitProviderEntry(entry string) (string, string) {
	entry = strings.TrimSpace(entry)
	if idx := strings.Index(entry, providerCredSep); idx > 0 {
		return strings.TrimSpace(entry[:idx]), strings.TrimSpace(entry[idx+1:])
	}
	return entry, ""
}

// providerListed reports whether provider is named in the key's allowlist.
//
// Dùng cho chỗ CHỈ biết tên provider (host gửi req.Provider, không có candidate nào
// để đọc id). Một mục dạng "codex:<id>" vẫn khớp ở đây: nhà cung cấp ĐÚNG là nhà cung
// cấp đó, và việc cắt xuống credential nào diễn ra ở vòng lọc candidate bên dưới.
// Từ chối cả lượt ở đây là chặn oan một request mà key vẫn có credential dùng được.
//
// provider RỖNG trả false. Bản cũ hơn coi rỗng là "cho qua", nên ở chế độ mixed một
// candidate không khai provider sẽ lọt qua allowlist mà không ai chứng minh được nó
// thuộc nhà cung cấp nào.
func providerListed(key store.Key, provider string) bool {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return false
	}
	for _, allowed := range key.AllowedProviders {
		prov, _ := splitProviderEntry(allowed)
		if strings.EqualFold(prov, provider) {
			return true
		}
	}
	return false
}

// keyPinsCredential nói key có khai credential CỤ THỂ cho provider này hay không.
//
// Cần để phân biệt hai ý định khác nhau trên cùng một ô: "cho cả nhà cung cấp" và
// "chỉ credential này". Không có nó thì đường một-provider phải cắt candidate cho MỌI
// key có allowlist, kể cả key chỉ khai tên provider thuần — và một candidate không
// khai provider (Provider rỗng) sẽ bị cắt oan dù key cho phép cả nhà cung cấp.
func keyPinsCredential(key store.Key, provider string) bool {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return false
	}
	for _, allowed := range key.AllowedProviders {
		prov, credID := splitProviderEntry(allowed)
		if credID != "" && strings.EqualFold(prov, provider) {
			return true
		}
	}
	return false
}

// candidateListed là vế CHẶT: nó biết cả provider và id của credential, nên nó thi
// hành được mục "chỉ credential này".
//
// Luật, đọc theo đúng thứ tự:
//
//  1. một mục dạng "<provider>" cho phép MỌI credential của provider đó;
//  2. một mục dạng "<provider>:<id>" chỉ cho phép credential có đúng id đó;
//  3. không mục nào khớp → cắt candidate này ra.
//
// Nghĩa là hai dạng SỐNG CHUNG được: khai "codex" thì cả 7 credential đi qua, khai
// "codex:abc" thì chỉ một cái. Một key có thể khai cả hai cho hai provider khác nhau.
//
// Candidate không khai provider bị cắt, cùng lý do như providerListed: không đọc được
// provider thì không chứng minh được nó nằm trong allowlist.
func candidateListed(key store.Key, cand AuthCandidate) bool {
	provider := strings.TrimSpace(cand.Provider)
	if provider == "" {
		return false
	}
	id := strings.TrimSpace(cand.ID)
	for _, allowed := range key.AllowedProviders {
		prov, credID := splitProviderEntry(allowed)
		if !strings.EqualFold(prov, provider) {
			continue
		}
		if credID == "" {
			return true // cả nhà cung cấp
		}
		if id != "" && strings.EqualFold(credID, id) {
			return true // đúng credential này
		}
	}
	return false
}
