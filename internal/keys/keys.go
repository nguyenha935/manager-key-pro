// Package keys giữ bảng key: sinh, tra, đổi trạng thái.
//
// Khoá thật không bao giờ được lưu nguyên văn. Bảng giữ băm để tra lúc request
// tới, và bản mã để lộ lại cho chủ key khi họ hỏi. Rò rỉ bảng này không cho ai
// gọi được gì nếu không có luôn khoá giải mã.
package keys

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Ba trạng thái người vận hành đặt được, cộng một trạng thái do hệ đóng dấu.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
	StatusBanned   = "banned"
	StatusExpired  = "expired"
)

// NeverExpires là giá trị của expires_at cho key không hết hạn.
const NeverExpires int64 = -1

// Key là một hàng của bảng key.
type Key struct {
	ID               string   `json:"id"`
	UserID           string   `json:"user_id"`
	Prefix           string   `json:"prefix"`
	Last4            string   `json:"last4"`
	Name             string   `json:"name"`
	Status           string   `json:"status"`
	ExpiresAt        int64    `json:"expires_at"`
	OverflowToWallet bool     `json:"overflow_to_wallet"`
	AllowedModels    []string `json:"allowed_models"`
	AllowedProviders []string `json:"allowed_providers"`
	IPAllowlist      []string `json:"ip_allowlist"`
	RPM              int      `json:"rpm"`
	LogMode          string   `json:"log_mode"`
	// BindingMode: cpa (chọn giống máy chủ trong tập đã gán) | plugin (tự chọn theo
	// BindingStrategy: round-robin | priority). Chỉ có nghĩa khi key gán credential.
	BindingMode     string `json:"binding_mode"`
	BindingStrategy string `json:"binding_strategy"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
	LastUsedAt      int64  `json:"last_used_at"`

	cipher []byte
	nonce  []byte
}

// Masked là dạng an toàn để hiện ra màn hình.
func (k Key) Masked() string { return crypto.Mask(k.Prefix, k.Last4) }

// Active nói key có đang ở trạng thái phục vụ được không. Hết hạn được xét
// riêng vì nó phụ thuộc thời điểm hỏi.
func (k Key) Active() bool { return k.Status == StatusActive }

// Expired nói key đã quá hạn tại mốc now chưa.
//
// Dùng >= chứ không > : một key khai "hết hạn lúc T" thì tại đúng T nó đã hết,
// không phải còn thêm một mili giây. Bản trước dùng > ở đây và >= trong gói
// policy, nên hai cổng cho hai câu trả lời khác nhau ở đúng mốc T.
func (k Key) Expired(now int64) bool {
	return k.ExpiresAt != NeverExpires && k.ExpiresAt > 0 && now >= k.ExpiresAt
}

const selectColumns = `id, user_id, key_cipher, key_nonce, prefix, last4, name, status,
	expires_at, overflow_to_wallet, allowed_models, allowed_providers, ip_allowlist,
	rpm, log_mode, binding_mode, binding_strategy, created_at, updated_at, last_used_at`

type scanner interface {
	Scan(dest ...any) error
}

func scanKey(row scanner) (Key, error) {
	var (
		k                      Key
		overflow               int
		models, providers, ips string
	)
	err := row.Scan(&k.ID, &k.UserID, &k.cipher, &k.nonce, &k.Prefix, &k.Last4, &k.Name,
		&k.Status, &k.ExpiresAt, &overflow, &models, &providers, &ips,
		&k.RPM, &k.LogMode, &k.BindingMode, &k.BindingStrategy, &k.CreatedAt, &k.UpdatedAt, &k.LastUsedAt)
	if err != nil {
		return k, err
	}
	k.OverflowToWallet = overflow != 0
	k.AllowedModels = decodeList(models)
	k.AllowedProviders = decodeList(providers)
	k.IPAllowlist = decodeList(ips)
	return k, nil
}

func decodeList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

func encodeList(in []string) string {
	if len(in) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

// ByHash tra key theo băm của chuỗi khách gửi. Đây là đường nóng: mỗi request
// đi qua đúng một lần.
func ByHash(db *store.DB, hash string) (Key, error) {
	k, err := scanKey(db.SQL().QueryRow(
		`SELECT `+selectColumns+` FROM keys WHERE key_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return k, store.ErrNotFound
	}
	if err != nil {
		return k, fmt.Errorf("tra key theo băm: %w", err)
	}
	return k, nil
}

// ByID tra key theo mã.
func ByID(db *store.DB, id string) (Key, error) {
	k, err := scanKey(db.SQL().QueryRow(
		`SELECT `+selectColumns+` FROM keys WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return k, store.ErrNotFound
	}
	if err != nil {
		return k, fmt.Errorf("tra key %s: %w", id, err)
	}
	return k, nil
}

// ByUser liệt kê key của một người dùng.
func ByUser(db *store.DB, userID string) ([]Key, error) {
	return query(db, `SELECT `+selectColumns+` FROM keys WHERE user_id = ?
		ORDER BY created_at DESC, id DESC`, userID)
}

// KHOÁ PHỤ `id DESC` KHÔNG PHẢI ĐỂ NHANH HƠN, NÓ LÀ MỘT PHÉP SỬA ĐÚNG.
//
// `ORDER BY created_at DESC` một mình không định nghĩa một thứ tự: hai key cùng
// mốc tạo xếp theo thứ tự SQLite thấy tiện, và thứ tự ấy đổi giữa hai câu. Với
// LIMIT/OFFSET thì hệ quả là một hàng bị bỏ qua hoặc hiện hai lần ở ranh giới
// trang, không một lời báo nào. Mốc tạo tính bằng mili giây nên trùng là chuyện
// có thể: cùng một giao dịch mua có thể sinh hai key trong một mili giây, và
// trên dữ liệu đang chạy hôm nay chưa trùng lần nào (8 key, 0 cặp trùng).

// Cursor là mốc của trang trước, theo đúng thứ tự đã khai.
//
// Rỗng nghĩa trang đầu. Nó KHÔNG phải số thứ tự: một con trỏ theo giá trị không
// bị lệch khi có key mới chen vào đầu danh sách giữa hai lần bấm, còn OFFSET thì
// bị — trang hai sẽ bỏ qua đúng bấy nhiêu hàng đã dịch xuống.
type Cursor struct {
	CreatedAt int64  `json:"created_at"`
	ID        string `json:"id"`
}

// Empty nói con trỏ này là trang đầu.
func (c Cursor) Empty() bool { return c.ID == "" }

// PageOpt mô tả một trang cần đọc.
type PageOpt struct {
	UserID string // rỗng là mọi người dùng
	Limit  int
	Cursor Cursor
}

// Page đọc một trang theo con trỏ keyset, và trả con trỏ của trang kế.
//
// Con trỏ trả về rỗng nghĩa là hết. Cách biết: đọc Limit+1 hàng rồi cắt — một
// phép đếm riêng để hỏi "còn nữa không" là một câu thứ hai trên một bảng có thể
// đã đổi giữa hai câu.
func Page(db *store.DB, opt PageOpt) ([]Key, Cursor, error) {
	if opt.Limit <= 0 || opt.Limit > 500 {
		opt.Limit = 100
	}
	điềuKiện := make([]string, 0, 2)
	tham := make([]any, 0, 4)
	if opt.UserID != "" {
		điềuKiện = append(điềuKiện, `user_id = ?`)
		tham = append(tham, opt.UserID)
	}
	if !opt.Cursor.Empty() {
		// Viết tường minh chứ không dùng so sánh bộ giá trị `(a,b) < (c,d)`:
		// dạng ấy chỉ có từ SQLite 3.15 và câu này phải chạy trên mọi bản mà
		// tệp dữ liệu có thể được mở bằng.
		điềuKiện = append(điềuKiện,
			`(created_at < ? OR (created_at = ? AND id < ?))`)
		tham = append(tham, opt.Cursor.CreatedAt, opt.Cursor.CreatedAt, opt.Cursor.ID)
	}
	câu := `SELECT ` + selectColumns + ` FROM keys`
	if len(điềuKiện) > 0 {
		câu += ` WHERE ` + strings.Join(điềuKiện, ` AND `)
	}
	câu += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	tham = append(tham, opt.Limit+1)

	list, errList := query(db, câu, tham...)
	if errList != nil {
		return nil, Cursor{}, errList
	}
	if len(list) <= opt.Limit {
		return list, Cursor{}, nil
	}
	list = list[:opt.Limit]
	cuối := list[len(list)-1]
	return list, Cursor{CreatedAt: cuối.CreatedAt, ID: cuối.ID}, nil
}

func query(db *store.DB, statement string, args ...any) ([]Key, error) {
	rows, err := db.SQL().Query(statement, args...)
	if err != nil {
		return nil, fmt.Errorf("đọc danh sách key: %w", err)
	}
	defer rows.Close()
	out := make([]Key, 0, 16)
	for rows.Next() {
		k, errScan := scanKey(rows)
		if errScan != nil {
			return nil, fmt.Errorf("đọc hàng key: %w", errScan)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt danh sách key: %w", err)
	}
	return out, nil
}

// CreateInput là những gì cần để sinh một key mới.
type CreateInput struct {
	ID               string
	UserID           string
	Name             string
	ExpiresAt        int64
	OverflowToWallet bool
	AllowedModels    []string
	AllowedProviders []string
	IPAllowlist      []string
	RPM              int
	LogMode          string
	BindingMode      string
	BindingStrategy  string
}

// BindingModeCPA và BindingModePlugin là hai cách chọn credential khi key gán
// nhiều credential; hai chiến lược chỉ có nghĩa ở chế độ plugin.
const (
	BindingModeCPA    = "cpa"
	BindingModePlugin = "plugin"

	StrategyRoundRobin = "round-robin"
	StrategyPriority   = "priority"
)

// normalizeBinding đưa hai trường về giá trị hợp lệ; rỗng là mặc định.
func normalizeBinding(mode, strategy string) (string, string, error) {
	switch mode {
	case "":
		mode = BindingModeCPA
	case BindingModeCPA, BindingModePlugin:
	default:
		return "", "", fmt.Errorf("binding_mode không hợp lệ: %q", mode)
	}
	switch strategy {
	case "":
		strategy = StrategyPriority
	case StrategyRoundRobin, StrategyPriority:
	default:
		return "", "", fmt.Errorf("binding_strategy không hợp lệ: %q", strategy)
	}
	return mode, strategy, nil
}

// Create sinh key mới và trả về chuỗi nguyên văn ĐÚNG MỘT LẦN.
//
// Chuỗi này không đọc lại được từ bảng nếu không có khoá giải mã, nên nơi gọi
// phải đưa nó cho người dùng ngay.
func Create(db *store.DB, secret []byte, in CreateInput) (Key, string, error) {
	return createOn(db.SQL(), secret, in)
}

// CreateTx là Create chạy trong giao dịch của người gọi.
//
// Cần thiết vì một key KHÔNG CÓ GÓI là một key không gọi được gì: hai việc
// sinh key và gắn gói phải cùng thành hoặc cùng không, chứ không để lại một
// hàng trắng khi việc thứ hai hỏng.
func CreateTx(tx *sql.Tx, secret []byte, in CreateInput) (Key, string, error) {
	return createOn(tx, secret, in)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func createOn(q execer, secret []byte, in CreateInput) (Key, string, error) {
	// MÃ RỖNG LÀ MỘT KEY KHÔNG AI TRỎ TỚI ĐƯỢC. Trang chi tiết, khối gán
	// credential, hệ số riêng, mọi đường đều tra theo mã, nên một hàng mã rỗng
	// chỉ ngồi đó làm vỡ danh sách. Đã xảy ra thật: mkpdev gọi hàm này mà quên
	// truyền mã, và hàng ấy làm trang chi tiết key không dựng được.
	if strings.TrimSpace(in.ID) == "" {
		return Key{}, "", fmt.Errorf("thiếu mã key")
	}
	if err := checkOwnerFields(in); err != nil {
		return Key{}, "", err
	}
	plaintext, err := crypto.GenerateKey()
	if err != nil {
		return Key{}, "", fmt.Errorf("sinh key: %w", err)
	}
	cipher, nonce, err := crypto.EncryptKey(plaintext, secret)
	if err != nil {
		return Key{}, "", fmt.Errorf("mã hoá key: %w", err)
	}
	if in.ExpiresAt == 0 {
		in.ExpiresAt = NeverExpires
	}
	mode, strategy, errBinding := normalizeBinding(in.BindingMode, in.BindingStrategy)
	if errBinding != nil {
		return Key{}, "", errBinding
	}
	now := store.Now()
	k := Key{
		ID: in.ID, UserID: in.UserID, Prefix: crypto.Prefix(plaintext),
		Last4: crypto.Last4(plaintext), Name: in.Name, Status: StatusActive,
		ExpiresAt: in.ExpiresAt, OverflowToWallet: in.OverflowToWallet,
		AllowedModels: in.AllowedModels, AllowedProviders: in.AllowedProviders,
		IPAllowlist: in.IPAllowlist, RPM: in.RPM, LogMode: in.LogMode,
		BindingMode: mode, BindingStrategy: strategy,
		CreatedAt: now, UpdatedAt: now,
	}
	overflow := 0
	if in.OverflowToWallet {
		overflow = 1
	}
	_, err = q.Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, prefix, last4,
			name, status, expires_at, overflow_to_wallet, allowed_models,
			allowed_providers, ip_allowlist, rpm, log_mode, binding_mode, binding_strategy,
			created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		k.ID, k.UserID, crypto.HashKey(plaintext), cipher, nonce, k.Prefix, k.Last4,
		k.Name, k.Status, k.ExpiresAt, overflow, encodeList(k.AllowedModels),
		encodeList(k.AllowedProviders), encodeList(k.IPAllowlist), k.RPM, k.LogMode,
		k.BindingMode, k.BindingStrategy, now, now)
	if err != nil {
		return Key{}, "", fmt.Errorf("ghi key %s: %w", k.ID, err)
	}
	return k, plaintext, nil
}

// Trần của hai trường chủ key tự sửa được ở trang người dùng. Tên key được chép
// vào MỌI hàng request của nó, nên một tên dài 1 MB là 1 MB cho mỗi lượt gọi.
const (
	maxKeyName   = 200
	maxAllowIPs  = 200
	maxIPPattern = 64
)

func checkOwnerFields(in CreateInput) error {
	if utf8.RuneCountInString(in.Name) > maxKeyName {
		return fmt.Errorf("%w: tên key dài quá %d ký tự", account.ErrInvalidValue, maxKeyName)
	}
	if len(in.IPAllowlist) > maxAllowIPs {
		return fmt.Errorf("%w: danh sách IP quá %d dòng", account.ErrInvalidValue, maxAllowIPs)
	}
	for _, ip := range in.IPAllowlist {
		if len(ip) > maxIPPattern {
			return fmt.Errorf("%w: một dòng trong danh sách IP dài quá %d ký tự", account.ErrInvalidValue, maxIPPattern)
		}
	}
	return nil
}

// Reveal giải mã lại chuỗi nguyên văn cho chủ key.
func Reveal(db *store.DB, secret []byte, id string) (string, error) {
	var cipher, nonce []byte
	err := db.SQL().QueryRow(`SELECT key_cipher, key_nonce FROM keys WHERE id = ?`, id).
		Scan(&cipher, &nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return "", store.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("đọc bản mã key %s: %w", id, err)
	}
	plaintext, err := crypto.DecryptKey(cipher, nonce, secret)
	if err != nil {
		return "", fmt.Errorf("giải mã key %s: %w", id, err)
	}
	return plaintext, nil
}

// Regenerate đổi CHUỖI của một key mà giữ nguyên chính key đó.
//
// Dùng khi chuỗi bị lộ. Chuỗi cũ mất hiệu lực NGAY: mọi đường xác thực tra key
// theo băm ở từng request (ByHash), và máy chủ KHÔNG đệm kết quả xác thực - đã
// đọc sdk/access/manager.go và internal/pluginhost/adapters_auth.go của bản CPA
// đang chạy để chắc điều đó, chứ không suy ra.
//
// XOÁ RỒI TẠO MỚI KHÔNG PHẢI CÙNG MỘT VIỆC, và đó là lý do hàm này tồn tại.
// Dòng chốt tiền, hàng log, gói hạn mức, ràng buộc credential đều trỏ về
// key_id: tạo key mới là bỏ toàn bộ lịch sử, còn đường "tạo mới rồi kéo dữ
// liệu sang" thì buộc phải viết lại cột key_id của bảng chốt tiền - đúng điều
// TestChiMotChoDuocGhiBangChotTien cấm thẳng.
//
// Đổi: key_hash, key_cipher, key_nonce, prefix, last4, updated_at.
// Giữ: id, user_id, name, trạng thái, mọi hạn mức, mọi ràng buộc, mọi lịch sử.
//
// KHÔNG tự đổi trạng thái. Một key đang tắt mà lộ chuỗi thì vẫn cần chuỗi mới,
// và bật nó lên là quyết định của người vận hành chứ không phải của hàm này.
func Regenerate(db *store.DB, secret []byte, id string) (Key, string, error) {
	if strings.TrimSpace(id) == "" {
		return Key{}, "", fmt.Errorf("thiếu mã key")
	}
	plaintext, err := crypto.GenerateKey()
	if err != nil {
		return Key{}, "", fmt.Errorf("sinh key: %w", err)
	}
	cipher, nonce, err := crypto.EncryptKey(plaintext, secret)
	if err != nil {
		return Key{}, "", fmt.Errorf("mã hoá key: %w", err)
	}
	res, err := db.SQL().Exec(`
		UPDATE keys SET key_hash = ?, key_cipher = ?, key_nonce = ?,
			prefix = ?, last4 = ?, updated_at = ?
		 WHERE id = ?`,
		crypto.HashKey(plaintext), cipher, nonce,
		crypto.Prefix(plaintext), crypto.Last4(plaintext), store.Now(), id)
	if err != nil {
		return Key{}, "", fmt.Errorf("đổi chuỗi key %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Key{}, "", fmt.Errorf("đếm hàng đã sửa: %w", err)
	}
	if n == 0 {
		return Key{}, "", store.ErrNotFound
	}
	k, err := ByID(db, id)
	if err != nil {
		return Key{}, "", err
	}
	return k, plaintext, nil
}

// SetStatus đổi trạng thái key.
//
// Nhận cả 'expired' vì đó là trạng thái hệ tự đóng dấu khi một request tới sau
// hạn, chứ không phải người vận hành đặt.
func SetStatus(db *store.DB, id, status string) error {
	switch status {
	case StatusActive, StatusDisabled, StatusBanned, StatusExpired:
	default:
		return fmt.Errorf("trạng thái key không hợp lệ: %q", status)
	}
	res, err := db.SQL().Exec(`UPDATE keys SET status = ?, updated_at = ? WHERE id = ?`,
		status, store.Now(), id)
	if err != nil {
		return fmt.Errorf("đổi trạng thái key %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("đếm hàng đã sửa: %w", err)
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// TouchLastUsed ghi mốc dùng gần nhất.
func TouchLastUsed(db *store.DB, id string, at int64) error {
	_, err := db.SQL().Exec(`UPDATE keys SET last_used_at = ? WHERE id = ?`, at, id)
	if err != nil {
		return fmt.Errorf("ghi mốc dùng key %s: %w", id, err)
	}
	return nil
}

// Update sửa các trường người vận hành đổi được, KỂ CẢ chủ key.
//
// CHỦ KEY ĐỔI ĐƯỢC, và bản trước thì không. Hộp sửa key có ô chọn chủ sở hữu,
// gửi user_id lên, và báo "Đã lưu tên và chủ key" - nhưng câu UPDATE này không
// có cột user_id, nên người vận hành bấm lưu, thấy báo thành công, và chủ key
// vẫn nguyên. Giao diện nói dối là lỗi nặng hơn thiếu tính năng.
//
// Chuỗi rỗng nghĩa là GIỮ chủ hiện tại, không phải xoá chủ: có đường gọi chỉ
// sửa vài trường, và một cột NOT NULL bị ghi rỗng thì key mất chủ.
//
// LỊCH SỬ KHÔNG ĐI THEO. Dòng chốt tiền và hàng log mang bản chụp user_id của
// lúc gọi; tiền đã thu của ai thì vẫn là của người ấy, và viết lại chúng là
// đúng điều TestChiMotChoDuocGhiBangChotTien cấm. Gói hạn mức thì đi theo key,
// vì chúng gắn vào key chứ không gắn vào người.
func Update(db *store.DB, id string, in CreateInput) error {
	if err := checkOwnerFields(in); err != nil {
		return err
	}
	overflow := 0
	if in.OverflowToWallet {
		overflow = 1
	}
	mode, strategy, errBinding := normalizeBinding(in.BindingMode, in.BindingStrategy)
	if errBinding != nil {
		return errBinding
	}
	now := store.Now()
	return db.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
			UPDATE keys SET name = ?, overflow_to_wallet = ?,
				allowed_models = ?, allowed_providers = ?, ip_allowlist = ?,
				rpm = ?, log_mode = ?, binding_mode = ?, binding_strategy = ?,
				user_id = CASE WHEN ? = '' THEN user_id ELSE ? END, updated_at = ?
			 WHERE id = ?`,
			in.Name, overflow, encodeList(in.AllowedModels),
			encodeList(in.AllowedProviders), encodeList(in.IPAllowlist),
			in.RPM, in.LogMode, mode, strategy,
			strings.TrimSpace(in.UserID), strings.TrimSpace(in.UserID), now, id); err != nil {
			return fmt.Errorf("sửa key %s: %w", id, err)
		}
		return SetExpiryTx(tx, id, in.ExpiresAt, now)
	})
}

// SetExpiryTx đặt hạn dùng của key. Mọi đường đổi hạn đi qua đây.
//
// CỘT TRẠNG THÁI ĐI CẢ HAI CHIỀU theo hạn mới. Cổng vào đóng dấu 'expired' khi
// thấy key quá hạn, và CheckKeyStatus đọc cả dấu ấy, nên đặt hạn mới mà không gỡ
// dấu thì trang báo đã lưu còn khách vẫn nhận 403 (tab Giới hạn từng như vậy).
// Chỉ đi giữa 'active' và 'expired': key bị admin tắt hay cấm thì một lần dời hạn
// không được lặng lẽ đụng vào quyết định đó.
//
// expires <= 0 là không có hạn, cùng nghĩa với Expired.
func SetExpiryTx(tx *sql.Tx, id string, expires, now int64) error {
	if _, err := tx.Exec(`
		UPDATE keys
		   SET expires_at = ?1,
		       status = CASE
		           WHEN status = ?3 AND (?1 <= 0 OR ?1 > ?2) THEN ?4
		           WHEN status = ?4 AND ?1 > 0 AND ?1 <= ?2 THEN ?3
		           ELSE status END,
		       updated_at = ?2
		 WHERE id = ?5`,
		expires, now, StatusExpired, StatusActive, id); err != nil {
		return fmt.Errorf("đặt hạn key %s: %w", id, err)
	}
	return nil
}

// Delete xoá key. Gói hạn mức gắn vào nó bị xoá theo ràng buộc CASCADE của
// lược đồ; sổ cái và log thì không, vì chúng phải sống tiếp.
func Delete(db *store.DB, id string) error {
	res, err := db.SQL().Exec(`DELETE FROM keys WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("xoá key %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("đếm hàng đã xoá: %w", err)
	}
	if n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// LogModeNormal và hai anh em là ba chế độ log hợp lệ; rỗng là mặc định.
const (
	LogModeNormal    = "normal"
	LogModeFull      = "full"
	LogModeErrorOnly = "error_only"
)

// ValidatePresets canh ba trường mà GÓI đặt sẵn cho key nó sinh ra.
//
// Xuất từ gói này chứ không chép danh sách sang tầng gói: giá trị hợp lệ là
// của key, và hai bản danh sách là hai chỗ để chúng lệch nhau. Đã đo hậu quả
// của việc không canh: một gói khai binding_mode "mixed" thì MỌI lượt mua nó
// trả 500 ở bước sinh key, và người mua chỉ thấy "hệ thống đang trục trặc".
//
// Chỉ CANH, không chuẩn hoá: người gọi ở tầng gói lưu đúng thứ admin khai, và
// rỗng nghĩa "gói không có ý kiến" chứ không phải một giá trị mặc định.
//
// Lưu ý phạm vi: đường ghi của chính gói này canh binding bằng
// normalizeBinding từ trước, còn log_mode thì CHƯA BAO GIỜ được canh ở đó, và
// hàm này không đổi điều đó.
func ValidatePresets(logMode, bindingMode, bindingStrategy string) error {
	switch logMode {
	case "", LogModeNormal, LogModeFull, LogModeErrorOnly:
	default:
		return fmt.Errorf("chế độ log không hợp lệ: %q", logMode)
	}
	if _, _, err := normalizeBinding(bindingMode, bindingStrategy); err != nil {
		return err
	}
	return nil
}
