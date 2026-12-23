// Package catalog giữ danh mục credential mà máy chủ đang có, và danh sách
// model máy chủ đang phục vụ.
//
// BỐN NGUỒN, MỘT BẢNG. Không nguồn nào một mình nhìn thấy đủ:
//
//	1 máy chủ    danh sách credential máy chủ tự khai, qua một hàm gọi lại do
//	             người gọi truyền vào. Đây là câu trả lời của CHÍNH máy chủ,
//	             nhưng nó chỉ liệt kê credential có tệp.
//	2 tệp cấu hình  credential dạng api-key khai trong config.yaml. Máy chủ tổng
//	             hợp chúng lúc chạy nên chúng KHÔNG xuất hiện ở nguồn 1.
//	4 thư mục xác thực  credential dạng OAuth, mỗi cái một tệp JSON.
//	8 lúc chọn credential  quan sát thụ động trên đường request.
//	16 nguồn riêng của MKP  nhà cung cấp embedding người vận hành thêm thẳng
//	             vào plugin. Không lượt quét CPA nào thấy hay bác bỏ được nó.
//
// Cột sources là cờ bit ghi lại nguồn nào đang thấy một credential, nên câu
// hỏi "vì sao hàng này còn ở đây" luôn có câu trả lời. Hàng không nguồn nào
// còn thấy được đặt status='gone' chứ KHÔNG xoá: ràng buộc của key và hàng
// nhật ký cũ vẫn trỏ tới nó, và xoá là làm mù mọi thứ đã đi qua nó.
//
// KHÔNG NUỐT LỖI. Mọi lỗi của mọi nguồn vào Report.Errors và đi ra tới giao
// diện. Bản trước nuốt lỗi ở nhiều nhánh — chỉ ghi một dòng nhật ký rồi đi
// tiếp — nên một thư mục đọc không được trông y hệt một thư mục rỗng, và tệ
// hơn: có nhánh xoá hàng cũ NGAY CẢ KHI lần ghi mới vừa thất bại. Ở đây phép
// ghi nằm trong một giao dịch, và phép dọn chỉ chạy khi MỌI nguồn được cấu
// hình đều đọc trót lọt.
package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/nguyenha935/manager-key-pro/internal/hostcfg"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Cờ bit của cột upstream_accounts.sources.
const (
	SourceHost    int64 = 1
	SourceConfig  int64 = 2
	SourceAuthDir int64 = 4
	SourcePick    int64 = 8
	// SourceOwn là credential plugin tự giữ (nhà cung cấp embedding riêng).
	// Chỉ UpsertOwn và RemoveOwn đặt hay gỡ bit này.
	SourceOwn int64 = 16
)

// StatusGone là trạng thái của credential mà không nguồn nào còn thấy, tức đã
// gỡ khỏi CPA. Hàng vẫn ở lại vì hệ số, trần và phân tích cũ còn trỏ tới nó.
const StatusGone = "gone"

// LiveSQL là định nghĩa DUY NHẤT của "credential đang có trên CPA", dạng điều
// kiện SQL trên bảng upstream_accounts. Mọi danh sách chọn và mọi phép kiểm
// credential còn sống dùng đúng câu này.
//
// Bản trước mỗi nơi tự lọc một kiểu: danh sách thường bỏ hàng gone, trang Bảng
// giá hỏi all=1 nên ô chọn credential của hệ số có cả 136 hàng đã gỡ, còn phép
// kiểm lúc gán và lúc bán gói không lọc gì nên credential đã gỡ vẫn qua.
const LiveSQL = "status <> '" + StatusGone + "'"

// TTLMillis là hạn dùng lại kết quả làm tươi gần nhất. Quá hạn thì lần gọi kế
// tiếp làm tươi ĐỒNG BỘ, để người gọi luôn cầm dữ liệu đã kiểm chứng thay vì
// một bản chụp cũ không biết cũ bao lâu.
const TTLMillis int64 = 20_000

// Config là mọi thứ Refresh cần biết để tìm credential.
type Config struct {
	// HostConfigPath là config.yaml của máy chủ. Rỗng thì bỏ qua nguồn 2, và
	// cũng bỏ qua việc làm tươi model vì cổng loopback đọc từ chính tệp này.
	HostConfigPath string
	// AuthDirs là các thư mục xác thực. Rỗng thì lấy đúng thư mục máy chủ dùng, đọc
	// từ HostConfigPath.
	AuthDirs []string
	// FetchHostAuths hỏi máy chủ danh sách credential của nó. Người gọi truyền
	// vào vì chỉ lớp plugin mới nói chuyện được với máy chủ; gói này không biết
	// giao thức đó và không cần biết.
	FetchHostAuths func() ([]HostAuth, error)
}

// HostAuth là một credential máy chủ khai.
type HostAuth struct {
	ID string
	// AuthIndex là định danh máy chủ dùng cho host.auth.get. Nó KHÁC ID, và
	// máy chủ khớp CHỈ theo nó, nên thiếu nó là không lấy được tệp xác thực.
	AuthIndex string
	Provider  string
	Kind      string
	Label     string
	Status    string
	Disabled  bool
	// Ba trường trạng thái sống: máy chủ nói credential này đang tạm không
	// dùng được (cooldown, hết quota), vì sao, và tới bao giờ (ms epoch).
	Unavailable   bool
	StatusMessage string
	RetryAfter    int64
}

// Report là kết quả một lần làm tươi. Nó đi thẳng ra giao diện, nên mọi con số
// ở đây phải là cái vừa đo được, không phải cái được cộng dồn ở đâu khác.
type Report struct {
	RefreshedAt int64
	// FromCache: chưa quá hạn nên không quét lại, các con số là của lần trước.
	FromCache    bool
	HostCount    int
	ConfigCount  int
	AuthDirCount int
	ModelCount   int
	// GoneCount là số hàng vừa bị đặt status='gone' trong lần này.
	GoneCount int
	// NewModels là số model máy chủ vừa phục vụ mà lần trước chưa có. Lớp
	// trên dùng nó để xin đồng bộ giá: model mới xuất hiện là lúc bảng giá
	// cần được hỏi lại, không phải một mốc giờ nào đó.
	NewModels int
	// Pruned: phép dọn có chạy hay không. false kèm một dòng trong Errors nghĩa
	// là danh mục có thể đang giữ hàng đã chết, và đó là tin phải hiện ra.
	Pruned bool
	Errors []string
}

func (r *Report) fail(format string, args ...any) {
	r.Errors = append(r.Errors, fmt.Sprintf(format, args...))
}

// account là một hàng upstream_accounts đang chờ ghi.
type account struct {
	ID string
	// AuthIndex chỉ nguồn máy chủ mới có. Hai nguồn kia (thư mục xác thực và
	// cấu hình) không biết nó, và câu ghi giữ giá trị cũ khi gặp rỗng, nên một
	// lần làm tươi từ nguồn khác không xoá mất nó.
	AuthIndex     string
	Provider      string
	Kind          string
	Label         string
	BaseURL       string
	Status        string
	Disabled      bool
	Unavailable   bool
	StatusMessage string
	RetryAfter    int64
	Source        int64
}

// Bộ nhớ đệm của TTL. Chỉ giữ báo cáo gần nhất; dữ liệu thật nằm trong bảng.
var (
	cacheMu    sync.Mutex
	lastAt     int64
	lastReport Report
)

// refreshMu cho mỗi lúc một lượt làm tươi. Hai lượt chạy chồng chỉ làm cùng một việc hai
// lần rồi tranh nhau khoá ghi: đo trên máy thật, ba lượt hỏng vì chờ khoá quá năm giây.
var refreshMu sync.Mutex

// Refresh gộp bốn nguồn vào bảng upstream_accounts và làm tươi danh sách model.
//
// force bỏ qua TTL. Người vận hành bấm "quét lại" phải thấy kết quả của lần
// quét vừa bấm, không phải bản chụp 19 giây trước.
func Refresh(ctx context.Context, db *store.DB, cfg Config, force bool) (Report, error) {
	if db == nil {
		return Report{}, fmt.Errorf("catalog: chưa có kết nối cơ sở dữ liệu")
	}
	refreshMu.Lock()
	defer refreshMu.Unlock()
	now := store.Now()

	cacheMu.Lock()
	if !force && lastAt > 0 && now-lastAt < TTLMillis {
		cached := lastReport
		cacheMu.Unlock()
		cached.FromCache = true
		return cached, nil
	}
	cacheMu.Unlock()

	report := Report{RefreshedAt: now}
	// Mốc lấy TRƯỚC khi quét: quan sát lúc chọn credential chạy song song ở
	// luồng khác, nên hàng nó vừa ghi phải mới hơn mốc này và không bị phép dọn
	// coi là "không nguồn nào thấy".
	scanStart := now

	seen := map[string]int64{}
	accounts := make([]account, 0, 32)
	complete := true

	// ----- nguồn 1: máy chủ tự khai
	if cfg.FetchHostAuths != nil {
		hostAuths, errHost := cfg.FetchHostAuths()
		if errHost != nil {
			complete = false
			report.fail("hỏi máy chủ danh sách credential: %v", errHost)
		} else {
			for _, entry := range hostAuths {
				acc, ok := accountFromHost(entry)
				if !ok {
					continue
				}
				accounts = append(accounts, acc)
				seen[acc.ID] |= SourceHost
				report.HostCount++
			}
		}
	}

	// ----- nguồn 2: tệp cấu hình của máy chủ
	if strings.TrimSpace(cfg.HostConfigPath) != "" {
		configAccounts, errConfig := importFromHostConfig(cfg.HostConfigPath)
		if errConfig != nil {
			complete = false
			report.fail("đọc tệp cấu hình máy chủ %s: %v", cfg.HostConfigPath, errConfig)
		}
		for _, acc := range configAccounts {
			accounts = append(accounts, acc)
			seen[acc.ID] |= SourceConfig
			report.ConfigCount++
		}
	}

	// ----- nguồn 4: thư mục xác thực
	dirs := cfg.AuthDirs
	if len(dirs) == 0 && strings.TrimSpace(cfg.HostConfigPath) != "" {
		dir, errDir := hostcfg.AuthDir(cfg.HostConfigPath)
		if errDir != nil {
			complete = false
			report.fail("tìm thư mục xác thực: %v", errDir)
		} else {
			dirs = []string{dir}
		}
	}
	for _, dir := range dirs {
		dirAccounts, errDir := importFromAuthDir(dir)
		if errDir != nil {
			// Thư mục KHÔNG TỒN TẠI không phải lỗi (importFromAuthDir trả nil):
			// bản cài chỉ dùng api-key không có thư mục xác thực nào. Tới đây là
			// lỗi đọc thật — quyền, gắn kết, vào ra — và thư mục đó có thể đang
			// giữ credential ta không thấy, nên cả lượt này mất quyền dọn.
			complete = false
			report.fail("quét thư mục xác thực %s: %v", dir, errDir)
			continue
		}
		for _, acc := range dirAccounts {
			accounts = append(accounts, acc)
			seen[acc.ID] |= SourceAuthDir
			report.AuthDirCount++
		}
	}

	// ----- ghi: một giao dịch cho cả phép ghi lẫn phép dọn
	//
	// Cùng một giao dịch vì hai vế phải cùng đúng hoặc cùng không xảy ra. Bản
	// trước ghi rồi mới dọn ở lệnh riêng, nên một lần ghi hỏng vẫn để phép dọn
	// chạy trên tập "đã thấy" thiếu, và hàng cũ bị xoá oan.
	prune := complete && len(seen) > 0
	errWrite := db.Tx(func(tx *sql.Tx) error {
		for _, acc := range accounts {
			if errUpsert := upsertAccount(tx, acc, now); errUpsert != nil {
				return errUpsert
			}
		}
		if !prune {
			return nil
		}
		gone, errPrune := markGone(tx, seen, scanStart)
		if errPrune != nil {
			return errPrune
		}
		report.GoneCount = gone
		report.Pruned = true
		return nil
	})
	if errWrite != nil {
		report.GoneCount = 0
		report.Pruned = false
		report.fail("ghi danh mục: %v", errWrite)
	}
	if errWrite == nil && complete && report.ConfigCount > 0 {
		if errRelabel := relabelSnapshots(db); errRelabel != nil {
			report.fail("%v", errRelabel)
		}
	}
	if !prune && errWrite == nil {
		switch {
		case len(seen) == 0:
			report.fail("không dọn danh mục: không nguồn nào thấy credential nào, nhiều khả năng đang quét sai chỗ")
		default:
			report.fail("không dọn danh mục: có nguồn đọc không được, hàng đã chết vẫn còn trong danh mục")
		}
	}

	// ----- model: đường riêng, vì đường lấy từ máy chủ KHÔNG mang model
	//
	// host.auth.list trả credential nhưng không kèm model nào, và bản trước
	// dừng ở đó: 147 trong 161 credential không có model nào, nên mọi bộ chọn
	// model trên giao diện đều trống. Danh sách model phải hỏi riêng qua cổng
	// loopback của chính máy chủ.
	if strings.TrimSpace(cfg.HostConfigPath) != "" {
		count, added, errModels := RefreshModels(ctx, db, cfg.HostConfigPath)
		if errModels != nil {
			report.fail("làm tươi danh sách model: %v", errModels)
		}
		report.ModelCount = count
		report.NewModels = added
	}

	cacheMu.Lock()
	lastAt = now
	lastReport = report
	cacheMu.Unlock()
	return report, nil
}

// settingRelabeled đánh dấu phép sửa của relabelSnapshots đã chạy xong.
const settingRelabeled = "catalog.relabeled"

// relabelSnapshots sửa nhãn đã chụp vào hàng request mà thật ra là bốn ký tự
// cuối của mã băm định danh, bằng nhãn thật của credential trong danh mục.
//
// Cho tới bản này credential api-key khai trong config không có nhãn, nên đường
// chụp lúc chọn credential lấp bằng đuôi mã băm và màn hình gắn thêm "sk…":
// đo ngày 2026-09-27 có 7.885 hàng như vậy. Nhãn thật (api-key đã che) chỉ có
// sau lượt nhập config, nên phép sửa chạy sau lượt làm tươi đầy đủ đầu tiên.
// Credential đã gỡ khỏi config không còn khoá để che, nên hàng của nó giữ
// nguyên và màn hình nhận ra đó là đuôi mã băm chứ không phải nhãn.
//
// CHẠY ĐÚNG MỘT LẦN, trong giao dịch riêng: nó đọc cả bảng request trong lúc giữ khoá
// ghi, còn hàng mới thì luôn chụp nhãn thật nên không bao giờ cần sửa.
func relabelSnapshots(db *store.DB) error {
	var done int
	errRow := db.SQL().QueryRow(`SELECT 1 FROM settings WHERE key = ?`, settingRelabeled).Scan(&done)
	if errRow == nil {
		return nil
	}
	if !errors.Is(errRow, sql.ErrNoRows) {
		return fmt.Errorf("đọc cờ sửa nhãn đã chụp: %w", errRow)
	}
	return db.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
			UPDATE requests
			   SET auth_label = (SELECT u.label FROM upstream_accounts u WHERE u.id = requests.selected_auth_id)
			 WHERE instr(selected_auth_id, ':') > 0
			   AND auth_label = substr(selected_auth_id, -4)
			   AND EXISTS (SELECT 1 FROM upstream_accounts u
			                WHERE u.id = requests.selected_auth_id AND u.label <> '')`); err != nil {
			return fmt.Errorf("sửa nhãn đã chụp của request: %w", err)
		}
		if _, err := tx.Exec(`INSERT INTO settings (key, value) VALUES (?, '1')`, settingRelabeled); err != nil {
			return fmt.Errorf("ghi cờ sửa nhãn đã chụp: %w", err)
		}
		return nil
	})
}

// accountFromHost đổi một credential máy chủ khai thành hàng danh mục.
func accountFromHost(entry HostAuth) (account, bool) {
	id := strings.TrimSpace(entry.ID)
	provider := strings.TrimSpace(entry.Provider)
	if id == "" || provider == "" || strings.HasPrefix(id, ".") || strings.EqualFold(provider, "unknown") {
		return account{}, false
	}
	return account{
		ID:            id,
		AuthIndex:     strings.TrimSpace(entry.AuthIndex),
		Provider:      provider,
		Kind:          strings.TrimSpace(entry.Kind),
		Label:         strings.TrimSpace(entry.Label),
		Status:        statusOf(entry.Status, entry.Disabled),
		Disabled:      entry.Disabled,
		Unavailable:   entry.Unavailable,
		StatusMessage: strings.TrimSpace(entry.StatusMessage),
		RetryAfter:    entry.RetryAfter,
		Source:        SourceHost,
	}, true
}

// Ready cho biết một credential phục vụ được NGAY BÂY GIỜ không: máy chủ khai
// nó đang hoạt động, không bị tắt, và không đang tạm nghỉ vì cooldown hay hết
// quota. Mọi màn hình và mọi phép đếm "sẵn sàng" đi qua đúng một hàm này.
func Ready(status string, disabled, unavailable bool) bool {
	return status == "active" && !disabled && !unavailable
}

// statusOf gom cờ và câu trạng thái thành MỘT từ. Người vận hành chỉ cần biết
// credential này có phục vụ được ngay bây giờ không, và vì sao không.
//
// Luôn trả một chuỗi KHÁC RỖNG. Trạng thái rỗng sẽ làm phép ghi không đè được
// chữ 'gone' của lần dọn trước, nên một credential quay lại sẽ mãi mãi mang
// nhãn đã chết.
func statusOf(raw string, disabled bool) string {
	if disabled {
		return "disabled"
	}
	if s := strings.TrimSpace(raw); s != "" {
		return s
	}
	return "active"
}

// upsertAccount ghi một hàng danh mục.
//
// sources được HỢP BIT chứ không gán đè: hai nguồn cùng thấy một credential
// trong một lần quét thì cả hai bit phải còn. Việc bỏ bit của nguồn không còn
// thấy là của markGone, nơi đã biết đủ tập "đã thấy".
//
// TRẠNG THÁI CHỈ NGHE NGUỒN SỐNG. Một credential OAuth vừa được máy chủ khai
// là đang lỗi, vừa được thư mục xác thực liệt kê như một tệp bình thường. Bản
// trước ghi hai nguồn nối tiếp nhau và nguồn sau đè nguồn trước, nên tệp trên
// đĩa (không biết gì về trạng thái sống) biến "đang lỗi" thành "sẵn sàng". Đo
// trên máy thật: hai credential máy chủ khai lỗi vẫn hiện sẵn sàng.
//
// Ba mức quyền ghi trạng thái, theo đúng thứ mỗi nguồn thật sự biết:
//
//	máy chủ tự khai   biết cả trạng thái lẫn vì sao và tới bao giờ, nên ghi
//	                  trọn năm cột.
//	lúc chọn credential  biết credential có đang phục vụ được không, nhưng
//	                  không biết lý do. Nó luôn ghi status; ba cột chi tiết
//	                  chỉ được XOÁ khi nó thấy credential đang dùng được, vì
//	                  lúc ấy phần cooldown ghi trước đã cũ.
//	tệp trên đĩa      không biết gì về trạng thái sống, nên chỉ được ghi khi
//	                  không nguồn sống nào vừa nói về credential này.
func upsertAccount(tx *sql.Tx, acc account, now int64) error {
	liveSeen, configSeen := int64(0), int64(0)
	statusCond, detailCond := "1", "1"
	switch acc.Source {
	case SourceHost:
		liveSeen = now
	case SourcePick:
		liveSeen = now
		detailCond = "excluded.status = 'active'"
	case SourceConfig, SourceAuthDir:
		configSeen = now
		statusCond = "upstream_accounts.host_seen_at < excluded.last_seen"
		detailCond = statusCond
	}
	set := func(col, cond string) string {
		return col + " = CASE WHEN " + cond + " THEN excluded." + col + " ELSE upstream_accounts." + col + " END"
	}
	_, errExec := tx.Exec(`
		INSERT INTO upstream_accounts
			(id, auth_index, provider, kind, label, base_url, status, disabled,
			 status_message, unavailable, retry_after, sources,
			 first_seen, last_seen, host_seen_at, config_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			provider       = excluded.provider,
			auth_index     = CASE WHEN excluded.auth_index <> '' THEN excluded.auth_index ELSE upstream_accounts.auth_index END,
			kind           = CASE WHEN excluded.kind    <> '' THEN excluded.kind    ELSE upstream_accounts.kind    END,
			label          = CASE WHEN excluded.label   <> '' THEN excluded.label   ELSE upstream_accounts.label   END,
			base_url       = CASE WHEN excluded.base_url<> '' THEN excluded.base_url ELSE upstream_accounts.base_url END,
			`+set("status", statusCond)+`,
			`+set("disabled", detailCond)+`,
			`+set("status_message", detailCond)+`,
			`+set("unavailable", detailCond)+`,
			`+set("retry_after", detailCond)+`,
			sources        = upstream_accounts.sources | excluded.sources,
			last_seen      = excluded.last_seen,
			host_seen_at   = CASE WHEN excluded.host_seen_at   > 0 THEN excluded.host_seen_at   ELSE upstream_accounts.host_seen_at   END,
			config_seen_at = CASE WHEN excluded.config_seen_at > 0 THEN excluded.config_seen_at ELSE upstream_accounts.config_seen_at END`,
		acc.ID, acc.AuthIndex, acc.Provider, acc.Kind, acc.Label, acc.BaseURL, acc.Status, boolInt(acc.Disabled),
		acc.StatusMessage, boolInt(acc.Unavailable), acc.RetryAfter, acc.Source,
		now, now, liveSeen, configSeen)
	if errExec != nil {
		return fmt.Errorf("ghi credential %s: %w", acc.ID, errExec)
	}
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// markGone tính lại cột sources theo tập vừa quét được, và đặt status='gone'
// cho hàng không còn nguồn nào thấy.
//
// Ba luật, và luật thứ ba là bài học đã trả giá:
//
//  1. hàng vừa thấy: giữ đúng các bit vừa thấy, cộng thêm bit quan sát lúc
//     chọn credential nếu nó đã có — quan sát ấy là chuyện có thật, không phải
//     thứ lần quét này bác bỏ được;
//  2. hàng không thấy và last_seen cũ hơn mốc bắt đầu quét: xoá sạch bit, đặt
//     'gone'. Một lần quét trót lọt của cả ba nguồn là đủ để kết luận;
//  3. hàng không thấy nhưng last_seen mới hơn mốc bắt đầu quét: ĐỂ YÊN. Một
//     quan sát lúc chọn credential vừa chạy song song và vừa ghi nó; coi nó là
//     đã chết ở đây là xoá nhãn của một credential đang phục vụ.
//
// Bit SourceOwn KHÔNG thuộc phép quét: credential ấy plugin tự giữ, nên không
// nguồn nào của CPA thấy nó, và thiếu luật này thì mỗi lượt quét đặt nó 'gone'.
//
// KHÔNG XOÁ HÀNG. Ràng buộc của key và nhật ký cũ vẫn trỏ tới các định danh
// này; xoá là làm mù mọi lượt gọi đã đi qua chúng.
func markGone(tx *sql.Tx, seen map[string]int64, scanStart int64) (int, error) {
	rows, errQuery := tx.Query(`SELECT id, sources, last_seen, status FROM upstream_accounts`)
	if errQuery != nil {
		return 0, fmt.Errorf("đọc danh mục để dọn: %w", errQuery)
	}
	type row struct {
		id       string
		sources  int64
		lastSeen int64
		status   string
	}
	all := make([]row, 0, 64)
	for rows.Next() {
		var r row
		if errScan := rows.Scan(&r.id, &r.sources, &r.lastSeen, &r.status); errScan != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("đọc hàng danh mục: %w", errScan)
		}
		all = append(all, r)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return 0, fmt.Errorf("duyệt danh mục: %w", errRows)
	}
	if errClose := rows.Close(); errClose != nil {
		return 0, fmt.Errorf("đóng con trỏ danh mục: %w", errClose)
	}

	gone := 0
	for _, r := range all {
		bits, found := seen[r.id]
		own := r.sources & SourceOwn
		if !found && own == 0 && r.lastSeen >= scanStart {
			continue // luật 3
		}
		next := bits | own
		if found {
			next |= r.sources & SourcePick // luật 1
		}
		status := r.status
		if next == 0 {
			status = StatusGone
		}
		if next == r.sources && status == r.status {
			continue
		}
		if status == StatusGone && r.status != StatusGone {
			gone++
		}
		if _, errExec := tx.Exec(
			`UPDATE upstream_accounts SET sources = ?, status = ? WHERE id = ?`,
			next, status, r.id); errExec != nil {
			return 0, fmt.Errorf("cập nhật nguồn của %s: %w", r.id, errExec)
		}
	}
	return gone, nil
}

// ------------------------------------------- nguồn 8: quan sát lúc chọn

// harvestIntervalMillis chặn bớt nguồn quan sát: hook chọn credential chạy mỗi
// request, còn người đọc danh mục là bộ chọn trên giao diện và nhãn trong nhật
// ký. Một lần ghi mỗi nhà cung cấp mỗi 30 giây là quá đủ, và nó giữ đường
// request không phải chờ một lần ghi đĩa.
const harvestIntervalMillis int64 = 30_000

var (
	harvestMu   sync.Mutex
	harvestLast = map[string]int64{}
)

// Harvest ghi nhận các ứng viên của một lượt chọn credential.
//
// Trả về lỗi thay vì nuốt: người gọi chạy nó ngoài đường request và ghi nhật
// ký khi hỏng. Một hàm thu thập âm thầm nuốt lỗi là cách chắc chắn nhất để
// danh mục sai mà không ai biết.
func Harvest(db *store.DB, provider string, candidates []scheduler.Candidate) error {
	if db == nil || len(candidates) == 0 {
		return nil
	}
	provider = strings.TrimSpace(provider)
	if provider != "" {
		now := store.Now()
		harvestMu.Lock()
		last, hadSeen := harvestLast[provider]
		if hadSeen && now-last < harvestIntervalMillis {
			harvestMu.Unlock()
			return nil
		}
		harvestLast[provider] = now
		harvestMu.Unlock()
	}

	now := store.Now()
	return db.Tx(func(tx *sql.Tx) error {
		for _, cand := range candidates {
			id := strings.TrimSpace(cand.ID)
			candProvider := strings.TrimSpace(cand.Provider)
			if candProvider == "" {
				candProvider = provider
			}
			if id == "" || candProvider == "" {
				continue
			}
			if errUpsert := upsertAccount(tx, account{
				ID:       id,
				Provider: candProvider,
				Status:   statusOf(cand.Status, false),
				Source:   SourcePick,
			}, now); errUpsert != nil {
				return errUpsert
			}
		}
		return nil
	})
}

// ------------------------------------------------------------- tra cứu

// RefKnown cho biết một account_ref có khớp credential ĐANG CÓ trên CPA không.
// Dùng để bắt lỗi gõ sai hay credential đã gỡ lúc gán, trước khi một key lặng
// lẽ không đi tới đâu.
//
// Hai hình dạng đang cùng lưu thành thật và cả hai phải tra được: định danh
// đầy đủ của máy chủ ("claude:apikey:a1a1a1a1a1a1") và phần đuôi trần, là tên
// tệp của credential dạng OAuth. Dạng đầy đủ được thử TRƯỚC; cắt về phần đuôi
// vô điều kiện, việc bản trước làm, khiến mọi credential suy từ cấu hình trông
// như không tồn tại.
func RefKnown(db *store.DB, ref string) (bool, error) {
	ref = strings.TrimSpace(ref)
	if db == nil || ref == "" {
		return false, nil
	}
	known, errFull := CredentialLive(db, ref)
	if errFull != nil {
		return false, errFull
	}
	if known {
		return true, nil
	}
	if parts := strings.Split(ref, ":"); len(parts) == 3 {
		return CredentialLive(db, parts[2])
	}
	return false, nil
}

// ProviderRefLive cho biết một mục DANH SÁCH CHO PHÉP còn trỏ tới thứ gì sống
// trong danh mục không. Nó khác RefKnown ở chỗ RefKnown tra một mã credential
// trần, còn mục danh sách cho phép mang thêm tên nhà cung cấp ở đầu.
//
// Vì sao phải có hàm riêng, đo được: mã credential của máy này tự chứa dấu hai
// chấm, nên mục đầy đủ là "claude:claude:apikey:a1a1a1a1a1a1". RefKnown thử
// nguyên chuỗi rồi chỉ cắt khi đếm được ĐÚNG ba đoạn, nên với bốn đoạn nó trả
// "không tồn tại"; với mục hai đoạn của credential OAuth
// ("codex:codex-….json") nó cũng trả "không tồn tại". Tức dùng RefKnown ở tầng
// gói là chặn sạch đúng những mã mà màn hình sinh ra.
//
// Phép tách lấy từ plans.SplitRef, cùng một hàm mà cổng chọn credential dùng,
// nên không có đường nào cho hai tầng hiểu một chuỗi theo hai kiểu.
func ProviderRefLive(db *store.DB, ref string) (bool, error) {
	nhàCC, mã := plans.SplitRef(ref)
	if db == nil || nhàCC == "" {
		return false, nil
	}
	if mã == "" {
		return ProviderLive(db, nhàCC)
	}
	var one int
	var errRow error
	if plans.IsLegacyOwnFamily(nhàCC) {
		errRow = db.SQL().QueryRow(
			`SELECT 1 FROM upstream_accounts WHERE (id = ? OR id LIKE ?) AND (provider = ? OR provider LIKE ?) AND `+LiveSQL+` LIMIT 1`,
			mã, mã+":%", nhàCC, nhàCC+"-%").Scan(&one)
	} else {
		errRow = db.SQL().QueryRow(
			`SELECT 1 FROM upstream_accounts WHERE id = ? AND provider = ? AND `+LiveSQL+` LIMIT 1`,
			mã, nhàCC).Scan(&one)
	}
	switch {
	case errors.Is(errRow, sql.ErrNoRows):
		return false, nil
	case errRow != nil:
		return false, fmt.Errorf("tra credential %s của %s: %w", mã, nhàCC, errRow)
	}
	return true, nil
}

// ProviderLive cho biết nhà cung cấp còn ít nhất một credential đang có trên CPA.
func ProviderLive(db *store.DB, provider string) (bool, error) {
	var one int
	var errRow error
	if plans.IsLegacyOwnFamily(provider) {
		errRow = db.SQL().QueryRow(
			`SELECT 1 FROM upstream_accounts WHERE (provider = ? OR provider LIKE ?) AND `+LiveSQL+` LIMIT 1`,
			provider, provider+"-%").Scan(&one)
	} else {
		errRow = db.SQL().QueryRow(
			`SELECT 1 FROM upstream_accounts WHERE provider = ? AND `+LiveSQL+` LIMIT 1`, provider).Scan(&one)
	}
	switch {
	case errors.Is(errRow, sql.ErrNoRows):
		return false, nil
	case errRow != nil:
		return false, fmt.Errorf("tra nhà cung cấp %s: %w", provider, errRow)
	}
	return true, nil
}

// CredentialLive cho biết một mã credential trần còn đang có trên CPA.
func CredentialLive(db *store.DB, id string) (bool, error) {
	var one int
	errRow := db.SQL().QueryRow(`SELECT 1 FROM upstream_accounts WHERE id = ? AND `+LiveSQL, id).Scan(&one)
	switch {
	case errors.Is(errRow, sql.ErrNoRows):
		return false, nil
	case errRow != nil:
		return false, fmt.Errorf("tra credential %s: %w", id, errRow)
	}
	return true, nil
}
