package core

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// đãChặn nói câu trả lời của cổng nhận có CHẶN request hay không.
//
// Phép so cũ là so thân trả về với "{}", và nó chỉ đúng khi cổng nhận không
// bao giờ trả thêm gì lúc cho qua. Từ khi nó gửi vé phạm vi thì "{}" không còn
// là dấu hiệu của điều gì: cho qua cũng khác "{}". Phép so cũ vì thế vừa báo
// oan ở chiều "phải cho qua", vừa ĐÚNG RỖNG ở chiều "phải chặn" — một phép
// kiểm luôn xanh bất kể mã đúng hay sai.
//
// Dấu hiệu thật là cờ Terminate: đó là thứ duy nhất máy chủ đọc để dừng một
// request.
func đãChặn(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	var out struct {
		Terminate bool `json:"Terminate"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return false
	}
	return out.Terminate
}

// harness dựng một plugin đầy đủ trên tệp dữ liệu tạm, rồi cho gọi thẳng các
// hook như máy chủ vẫn gọi.
//
// Không giả lập gì ở giữa: cùng gói tiền, cùng gói hạn mức, cùng lớp token,
// cùng cơ sở dữ liệu thật. Chỉ có cổng cgo là không có mặt, vì nó không mang
// luật nghiệp vụ nào.
type harness struct {
	t      *testing.T
	app    *App
	engine *request.Engine
	db     *store.DB
	userID string
	keyID  string
	// plaintext là chuỗi key nguyên văn, chỉ tồn tại trong phép kiểm thử.
	plaintext string
}

const testModel = "claude-opus-5"

// hồThửKếtNối là cỡ hồ kết nối của mọi phép kiểm dựng bằng harness.
//
// MỘT, không phải store.CỡHồ như bản thật, và đó là cố ý. Với một kết nối,
// giao dịch ghi nào xin thêm kết nối của hồ là treo ngay, nên mọi phép kiểm
// harness đều thành bộ dò cho lỗi ấy. Với bốn kết nối, lỗi chỉ lộ ra khi ba
// kết nối kia cùng bận, tức chỉ dưới tải thật: ngày 14/10 nó gây 8 đợt
// SQLITE_BUSY mà không phép kiểm nào thấy.
const hồThửKếtNối = 1

// hạnTreo là thời gian tối đa một phép kiểm harness được chạy. Phép kiểm lâu
// nhất chạy 3,8 giây khi chạy riêng gói này. Chạy cả bộ thì các gói tranh CPU
// và gói này chậm đi hơn gấp đôi (100 giây thành 229 giây), nên hạn để rộng.
const hạnTreo = 60 * time.Second

// canhTreo biến một lần treo thành một lỗi đọc được.
//
// Giao dịch xin thêm kết nối thì phép kiểm treo vĩnh viễn, và go test chỉ báo
// khi hết giờ của cả gói, mười phút sau. Đồng hồ này dừng tiến trình sau hạn
// và in vị trí của mọi goroutine: goroutine đứng ở database/sql.(*DB).conn bên
// dưới một store.(*DB).Tx là chỗ phải sửa.
func canhTreo(t *testing.T, hạn time.Duration) {
	t.Helper()
	tên := t.Name()
	đồngHồ := time.AfterFunc(hạn, func() {
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		panic(fmt.Sprintf("phép kiểm %s treo quá %s: nghi một giao dịch ghi đang xin thêm "+
			"kết nối của hồ (harness chạy hồ %d kết nối).\nVị trí mọi goroutine:\n%s",
			tên, hạn, hồThửKếtNối, buf[:n]))
	})
	t.Cleanup(func() { đồngHồ.Stop() })
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	})
	db.SQL().SetMaxOpenConns(hồThửKếtNối)
	db.SQL().SetMaxIdleConns(hồThửKếtNối)
	canhTreo(t, hạnTreo)

	app := &App{DB: db, Secret: []byte("0123456789abcdef0123456789abcdef")}
	if err := app.mởCombo(func() string { return "" }); err != nil {
		t.Fatalf("mở combo: %v", err)
	}
	app.Engine = &request.Engine{
		DB:       db,
		Ledger:   money.Ledger{Quota: quotaAdapter{db: db}, Wallet: walletAdapter{}},
		Gate:     gateAdapter{db: db, served: func(string) (bool, bool) { return true, true }},
		Served:   alwaysServed{},
		Settings: settingsAdapter{db: db},
		Combos:   comboNguồn{kho: app.Combo, router: app.comboRouter},
	}
	app.booted = true
	app.nay = đờiMới()
	t.Cleanup(func() { app.nay.đóng(closeWait) })

	h := &harness{t: t, app: app, engine: app.Engine, db: db}
	h.seedPricing()
	h.seedUserAndKey()
	return h
}

// admitByHeader nhận một request mà KHÔNG kèm siêu dữ liệu, chỉ có tiêu đề
// mang chuỗi key, đúng như máy chủ thật gửi.
func (h *harness) admitByHeader(requestID string) []byte {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"RequestID": requestID, "SourceFormat": "claude",
		"Model": testModel, "RequestedModel": testModel, "Stream": true,
		"Headers":  map[string][]string{"X-Api-Key": {h.plaintext}},
		"Body":     []byte(`{"messages":[]}`),
		"Metadata": map[string]any{"request_path": "/v1/messages"},
	})
	raw, err := h.engine.Admit(payload)
	if err != nil {
		h.t.Fatalf("cổng vào: %v", err)
	}
	return raw
}

type alwaysServed struct{}

func (alwaysServed) Serves(string) (bool, bool) { return true, true }

// seedPricing đặt một đơn giá biết trước, để mọi khẳng định về tiền là con số
// tính được bằng tay chứ không phải con số chương trình tự sinh ra.
func (h *harness) seedPricing() {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit, hold_multiplier,
			origin, updated_at)
		-- Hệ số hold để NULL, tức model này ĐI THEO hệ số mặc định của cả hệ.
		-- Ghi 1.5 vào đây là ghim model lại, và phép kiểm nào xoay hệ số mặc
		-- định sẽ thấy con số hold không nhúc nhích mà tưởng cài đặt hỏng.
		VALUES (?, 1000000, 10000000, 10000000, 100000, 1250000, NULL, NULL, 'admin', ?)`,
		testModel, store.Now()); err != nil {
		h.t.Fatalf("đặt giá thử: %v", err)
	}
}

func (h *harness) seedUserAndKey() {
	h.t.Helper()
	user, err := account.Create(h.db, account.CreateUserInput{
		Username: "nguoi-thu", PasswordHash: "x", Role: "user", Status: "active",
	})
	if err != nil {
		h.t.Fatalf("tạo người dùng: %v", err)
	}
	h.userID = user.ID

	key, plaintext, err := keys.Create(h.db, h.app.Secret, keys.CreateInput{
		ID: "k_thu", UserID: user.ID, Name: "key thử", ExpiresAt: keys.NeverExpires,
	})
	if err != nil {
		h.t.Fatalf("tạo key: %v", err)
	}
	h.keyID = key.ID
	h.plaintext = plaintext
}

// attachCredit gắn một gói đo bằng tiền với hạn mức cho trước.
func (h *harness) attachCredit(total int64) {
	h.t.Helper()
	h.attach(plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &total})
}

func (h *harness) attach(lines ...plans.Line) {
	h.t.Helper()
	if _, err := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, QuotaMode: plans.ModeLifetime,
		Lines: lines, CreatedBy: "thu",
	}); err != nil {
		h.t.Fatalf("gắn gói: %v", err)
	}
}

// ---------------------------------------------------------------- gọi hook

func (h *harness) admit(requestID string, stream bool, body string) []byte {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"RequestID":      requestID,
		"TraceID":        "trace-" + requestID,
		"SourceFormat":   "claude",
		"Model":          testModel,
		"RequestedModel": testModel,
		"Stream":         stream,
		"Headers":        map[string][]string{"X-Forwarded-For": {"10.0.0.1"}},
		"Body":           []byte(body),
		"Metadata": map[string]any{
			"mkp.key_id":   h.keyID,
			"mkp.user_id":  h.userID,
			"request_path": "/v1/messages",
		},
	})
	raw, err := h.engine.Admit(payload)
	if err != nil {
		h.t.Fatalf("cổng vào: %v", err)
	}
	return raw
}

func (h *harness) admitCount(requestID string) {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"RequestID": requestID, "SourceFormat": "claude", "Model": testModel,
		"Body": []byte(`{"messages":[]}`),
		"Metadata": map[string]any{
			"mkp.key_id": h.keyID, "mkp.user_id": h.userID,
			"request_path": "/v1/messages/count_tokens",
		},
	})
	if _, err := h.engine.Admit(payload); err != nil {
		h.t.Fatalf("cổng vào lượt đếm: %v", err)
	}
}

func (h *harness) picked(requestID, authID string) {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"RequestID": requestID,
		"Metadata":  map[string]any{"selected_auth_id": authID},
	})
	if _, err := h.engine.Picked(payload); err != nil {
		h.t.Fatalf("ghi credential đã chọn: %v", err)
	}
}

func (h *harness) chunk(requestID string, index int, frame string) {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"RequestID": requestID, "ChunkIndex": index,
		"Body": []byte(frame), "SourceFormat": "claude",
	})
	if _, err := h.engine.Chunk(payload); err != nil {
		h.t.Fatalf("khung luồng: %v", err)
	}
}

func (h *harness) body(requestID string, status int, raw string) {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"RequestID": requestID, "StatusCode": status, "Body": []byte(raw),
	})
	if _, err := h.engine.Body(payload); err != nil {
		h.t.Fatalf("thân phản hồi: %v", err)
	}
}

func (h *harness) complete(requestID, hostOutcome string, status int, errText string) {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"RequestID": requestID, "Outcome": hostOutcome,
		"StatusCode": status, "Error": errText,
	})
	if _, err := h.engine.Complete(payload); err != nil {
		h.t.Fatalf("lượt kết thúc: %v", err)
	}
}

func (h *harness) usage(authID string, failed bool, in, out int64, requestedAt string) {
	h.t.Helper()
	rec := map[string]any{
		"Provider": "claude", "Model": testModel, "APIKey": h.keyID,
		"AuthID": authID, "ExecutorType": "ClaudeExecutor", "Failed": failed,
		"RequestedAt": requestedAt,
		"Detail": map[string]any{
			"InputTokens": in, "OutputTokens": out, "TotalTokens": in + out,
		},
	}
	if failed {
		rec["Failure"] = map[string]any{"StatusCode": 500, "Body": "đứt giữa chừng"}
	}
	if _, err := h.engine.Usage(mustJSON(h.t, rec)); err != nil {
		h.t.Fatalf("bản ghi mức dùng: %v", err)
	}
}

// ------------------------------------------------------------- đọc lại số

type requestRow struct {
	Outcome     string
	ErrorCode   string
	FinalizedAt int64
	FinalizedBy string
	HasFinal    bool
}

func (h *harness) requestRow(requestID string) requestRow {
	h.t.Helper()
	var r requestRow
	var finalized *int64
	err := h.db.SQL().QueryRow(`
		SELECT outcome, error_code, finalized_at, finalized_by
		  FROM requests WHERE request_id = ?`, requestID).
		Scan(&r.Outcome, &r.ErrorCode, &finalized, &r.FinalizedBy)
	if err != nil {
		h.t.Fatalf("đọc hàng request %s: %v", requestID, err)
	}
	if finalized != nil {
		r.FinalizedAt, r.HasFinal = *finalized, true
	}
	return r
}

type settlementRow struct {
	Kind          string
	CostMicro     int64
	ChargedWallet int64
	ChargedQuota  int64
	Uncovered     int64
	SettledAt     int64
	TotalTokens   int64
	Output        int64
	// AuthID, Provider và GroupID là ba trục của phép đối chiếu hai lớp: nhóm
	// gói nào trả tiền, và credential nào đã phục vụ. Đọc rời hai thứ đó rồi
	// so chéo là cách duy nhất chứng minh phạm vi gói được thi hành thật.
	AuthID   string
	Provider string
	GroupID  string
}

func (h *harness) settlement(requestID, attemptKey string) (settlementRow, bool) {
	h.t.Helper()
	var s settlementRow
	err := h.db.SQL().QueryRow(`
		SELECT kind, cost_micro, charged_wallet_micro, charged_quota_micro_equiv,
		       uncovered_micro, settled_at, total_tokens, output,
		       auth_id, provider, group_id
		  FROM settlements WHERE request_id = ? AND attempt_key = ?`,
		requestID, attemptKey).
		Scan(&s.Kind, &s.CostMicro, &s.ChargedWallet, &s.ChargedQuota,
			&s.Uncovered, &s.SettledAt, &s.TotalTokens, &s.Output,
			&s.AuthID, &s.Provider, &s.GroupID)
	if err != nil {
		return s, false
	}
	return s, true
}

func (h *harness) countSettlements(requestID string) int {
	h.t.Helper()
	var n int
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM settlements WHERE request_id = ?`, requestID).Scan(&n); err != nil {
		h.t.Fatalf("đếm dòng chốt: %v", err)
	}
	return n
}

func (h *harness) holdStatus(requestID string) string {
	h.t.Helper()
	var s string
	if err := h.db.SQL().QueryRow(
		`SELECT status FROM holds WHERE request_id = ?`, requestID).Scan(&s); err != nil {
		return ""
	}
	return s
}

func (h *harness) usedAmount() int64 {
	h.t.Helper()
	var used int64
	if err := h.db.SQL().QueryRow(
		`SELECT COALESCE(SUM(used_amount),0) FROM key_packages WHERE key_id = ?`,
		h.keyID).Scan(&used); err != nil {
		h.t.Fatalf("đọc hạn mức đã dùng: %v", err)
	}
	return used
}

// usedByDimension đọc phần đã dùng của riêng một đại lượng, vì một nhóm nhiều
// dòng thì tổng gộp không nói được dòng nào đã tiêu.
func (h *harness) usedByDimension(dimension string) int64 {
	h.t.Helper()
	var used int64
	if err := h.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(used_amount),0) FROM key_packages
		 WHERE key_id = ? AND dimension = ?`, h.keyID, dimension).Scan(&used); err != nil {
		h.t.Fatalf("đọc hạn mức đã dùng của %s: %v", dimension, err)
	}
	return used
}

func (h *harness) balance() int64 {
	h.t.Helper()
	var b int64
	if err := h.db.SQL().QueryRow(
		`SELECT balance FROM users WHERE id = ?`, h.userID).Scan(&b); err != nil {
		h.t.Fatalf("đọc số dư: %v", err)
	}
	return b
}

func (h *harness) ledgerSum() int64 {
	h.t.Helper()
	var s int64
	if err := h.db.SQL().QueryRow(
		`SELECT COALESCE(SUM(delta),0) FROM credit_ledger WHERE user_id = ?`,
		h.userID).Scan(&s); err != nil {
		h.t.Fatalf("cộng sổ cái: %v", err)
	}
	return s
}

// viewRow đọc qua khung nhìn, tức đúng bề mặt mà mọi màn hình đọc.
func (h *harness) viewCost(requestID string) int64 {
	h.t.Helper()
	var c int64
	if err := h.db.SQL().QueryRow(
		`SELECT cost_micro FROM request_view WHERE request_id = ?`, requestID).Scan(&c); err != nil {
		h.t.Fatalf("đọc khung nhìn: %v", err)
	}
	return c
}

// --------------------------------------------------------------- khung mẫu

// Khung của định dạng claude. Chúng là hình dạng thật máy chủ gửi sang sau khi
// đã dịch, chứ không phải hình dạng rút gọn tự nghĩ ra.
func frameStart(input, cacheRead int64) string {
	return fmt.Sprintf(`event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":1}}}

`, input, cacheRead)
}

func frameText(text string) string {
	return fmt.Sprintf(`event: content_block_delta
data: {"type":"content_block_delta","delta":{"type":"text_delta","text":%q}}

`, text)
}

func frameDelta(output int64) string {
	return fmt.Sprintf(`event: message_delta
data: {"type":"message_delta","usage":{"output_tokens":%d}}

`, output)
}

const frameStop = `event: message_stop
data: {"type":"message_stop"}

`

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("mã hoá thân hook: %v", err)
	}
	return raw
}

// usedAmountOf cộng hạn mức đã dùng của các dòng theo một đơn vị đo.
func (h *harness) usedAmountOf(dimension string) int64 {
	h.t.Helper()
	var used int64
	if err := h.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(used_amount),0) FROM key_packages
		 WHERE key_id = ? AND dimension = ?`, h.keyID, dimension).Scan(&used); err != nil {
		h.t.Fatalf("đọc hạn mức đã dùng theo %s: %v", dimension, err)
	}
	return used
}

// settlementByKind tra một dòng chốt theo loại, dùng khi khoá lượt mang mốc
// thời gian thật nên không viết sẵn được.
func (h *harness) settlementByKind(requestID, kind string) settlementRow {
	h.t.Helper()
	var s settlementRow
	if err := h.db.SQL().QueryRow(`
		SELECT kind, cost_micro, charged_wallet_micro, charged_quota_micro_equiv,
		       uncovered_micro, settled_at, total_tokens, output
		  FROM settlements WHERE request_id = ? AND kind = ?`, requestID, kind).
		Scan(&s.Kind, &s.CostMicro, &s.ChargedWallet, &s.ChargedQuota,
			&s.Uncovered, &s.SettledAt, &s.TotalTokens, &s.Output); err != nil {
		h.t.Fatalf("đọc dòng chốt loại %s: %v", kind, err)
	}
	return s
}

// usageModel gửi một bản ghi mức dùng mang TÊN MODEL KHÁC với tên request đã
// hỏi, đúng như máy chủ vẫn gửi khi nó giải một tên gọi sang tên thật.
func (h *harness) usageModel(authID, model string, in, out int64) {
	h.t.Helper()
	rec := map[string]any{
		"Provider": "claude", "Model": model, "APIKey": h.keyID,
		"AuthID": authID, "ExecutorType": "ClaudeExecutor", "Failed": false,
		"Detail": map[string]any{
			"InputTokens": in, "OutputTokens": out, "TotalTokens": in + out,
		},
	}
	if _, err := h.engine.Usage(mustJSON(h.t, rec)); err != nil {
		h.t.Fatalf("bản ghi mức dùng: %v", err)
	}
}

// ------------------------------------------------- dựng gói ghim credential

// gieoCredential thêm một hàng danh mục, để cổng gói tra được là credential
// còn sống. Thiếu bước này thì mọi mục ghim đều bị coi là đã mất.
func (h *harness) gieoCredential(id, provider string) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO upstream_accounts (id, provider, status, sources, first_seen, last_seen)
		VALUES (?, ?, 'active', 1, ?, ?)`, id, provider, store.Now(), store.Now()); err != nil {
		h.t.Fatalf("gieo credential %s: %v", id, err)
	}
}

// góiGhim là một gói trong danh mục kèm tập credential, đã gắn vào key thử.
type góiGhim struct {
	PackageID string
	GroupID   string
}

// gắnGóiGhim tạo một gói, ghim tập credential cho nó, rồi gắn vào key thử.
//
// Trả về cả mã gói và mã nhóm vì phép kiểm cần cả hai: mã gói để đọc lại tập
// credential, mã nhóm để đối chiếu với cột group_id của dòng chốt.
func (h *harness) gắnGóiGhim(tên string, ưuTiên int, models []string,
	creds []plans.Credential, lines ...plans.Line) góiGhim {
	h.t.Helper()
	pkg, errPkg := plans.CreatePackage(h.db, plans.Package{
		ID: "pkg_" + tên, Name: tên, Visible: true,
	})
	if errPkg != nil {
		h.t.Fatalf("tạo gói %s: %v", tên, errPkg)
	}
	for i := range creds {
		creds[i].PackageID = pkg.ID
	}
	if len(creds) > 0 {
		if err := plans.ReplaceCredentials(h.db, pkg.ID, creds); err != nil {
			h.t.Fatalf("ghim credential cho gói %s: %v", tên, err)
		}
	}
	group, errAttach := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, PackageID: pkg.ID,
		QuotaMode: plans.ModeLifetime, GroupPriority: ưuTiên,
		Lines: lines, CreatedBy: "thu", PkgModels: models,
	})
	if errAttach != nil {
		h.t.Fatalf("gắn gói %s: %v", tên, errAttach)
	}
	return góiGhim{PackageID: pkg.ID, GroupID: group.ID}
}

// ứngViên dựng một ứng viên theo đúng khuôn máy chủ gửi sang.
func ứngViên(id, provider string) map[string]any {
	return map[string]any{"ID": id, "Provider": provider}
}

// pickVớiVé gọi hook chọn credential với bộ tiêu đề ĐÃ TRỘN và trả về nguyên
// câu trả lời, để phép kiểm đọc được cả credential đã chọn lẫn lần từ chối.
func (h *harness) pickVớiVé(admitRaw []byte, provider string,
	candidates ...map[string]any) (scheduler.PickResponse, *scheduler.Refusal) {
	h.t.Helper()
	headers := map[string][]string{"X-Api-Key": {h.plaintext}}
	for k, v := range tiêuĐềTừCổngNhận(h.t, admitRaw) {
		headers[k] = v
	}
	payload := mustJSON(h.t, map[string]any{
		"Provider": provider, "Model": testModel,
		"Candidates": candidates,
		"Options":    map[string]any{"Headers": headers},
	})
	resp, refusal, err := h.app.Pick(payload)
	if err != nil {
		h.t.Fatalf("chọn credential: %v", err)
	}
	return resp, refusal
}
