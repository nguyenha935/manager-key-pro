package portal

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/usage"
)

// logRow là MỘT dòng nhật ký trên trang người dùng.
//
// Nó đọc ĐÚNG những cột trang quản trị đọc, từ ĐÚNG khung nhìn request_view.
// Hai màn hình phải nói cùng một con số cho cùng một request; bản trước cho
// mỗi màn hình đọc một cột tiền ở một bảng khác nhau, nên chúng nói hai con số
// và không ai biết con số nào đúng.
type logRow struct {
	RequestID       string `json:"request_id"`
	StartedAt       int64  `json:"started_at"`
	FinalizedAt     *int64 `json:"finalized_at"`
	KeyID           string `json:"key_id"`
	Kind            string `json:"kind"`
	Stream          bool   `json:"stream"`
	ModelRequested  string `json:"model_requested"`
	ModelResolved   string `json:"model_resolved"`
	Provider        string `json:"provider"`
	InputTokens     int64  `json:"input_tokens"`
	UncachedInput   int64  `json:"uncached_input"`
	CacheRead       int64  `json:"cache_read"`
	CacheWrite      int64  `json:"cache_write"`
	OutputTokens    int64  `json:"output_tokens"`
	ReasoningTokens int64  `json:"reasoning_tokens"`
	TotalTokens     int64  `json:"total_tokens"`
	TokenSource     string `json:"token_source"`
	TokenQuality    string `json:"token_quality"`
	CostMicro       int64  `json:"cost_micro"`
	ChargedMicro    int64  `json:"charged_micro"`
	// Hai cột tách khoản đã thu: từ hạn mức gói, hay từ ví. Trang quản trị có
	// cả hai từ đầu; thiếu chúng thì ô "Đã thu" chỉ nói được một con số gộp.
	ChargedWalletMicro int64 `json:"charged_wallet_micro"`
	ChargedQuotaMicro  int64 `json:"charged_quota_micro"`
	UncoveredMicro     int64 `json:"uncovered_micro"`
	SettlementLines    int64 `json:"settlement_lines"`
	// UnclassifiedTokens là phần tổng KHÔNG quy được về khoản nào. Nhà cung cấp
	// khai một con số tổng mà không tách, nên mọi khoản bằng 0 trong khi tổng
	// thì không. Không có trường này thì ô Tổng token vẽ "↓0 / ↑0" và nói dối.
	UnclassifiedTokens int64 `json:"unclassified_tokens"`
	LatencyMs          int64 `json:"latency_ms"`
	TTFTMs             int64 `json:"ttft_ms"`
	AttemptCount       int64 `json:"attempt_count"`
	// Outcome có ba giá trị: ok, failed hoặc canceled (stream canceled). ErrorCode
	// khác rỗng ở mọi kết quả không phải ok, và nhãn tiếng Việt của nó do
	// outcome.LabelsJSON cấp cho trang.
	Outcome    string `json:"outcome"`
	ErrorCode  string `json:"error_code"`
	HTTPStatus int    `json:"http_status"`
	// CountTokens là kết quả của lượt đếm token, cùng nghĩa với trang quản
	// trị: rỗng ở mọi lượt không phải lượt đếm thành công có số.
	CountTokens *int64 `json:"count_tokens"`
}

// logColumns đọc từ request_view, với ĐÚNG những biểu thức tiền và token mà
// trang quản trị dùng. Khác duy nhất là cột user_id: trang người dùng đã lọc
// theo chủ sở hữu nên không cần in lại mã đó ra. Một phép kiểm đối chiếu hai
// bề mặt trên cùng một request canh phần con số.
const logColumns = `request_id, started_at, finalized_at, key_id, kind, stream,
	model_requested, model_resolved, provider,
	uncached_input + cache_read + cache_write AS input_tokens,
	uncached_input, cache_read, cache_write, output_tokens, reasoning_tokens,
	total_tokens, token_source, token_quality,
	cost_micro, charged_micro, charged_wallet_micro, charged_quota_micro,
	uncovered_micro, settlement_lines, unclassified_tokens,
	CASE WHEN finalized_at IS NULL THEN 0 ELSE finalized_at - started_at END,
	CASE WHEN first_chunk_at > 0 THEN first_chunk_at - started_at ELSE 0 END,
	(SELECT COUNT(*) FROM attempts t WHERE t.request_id = request_view.request_id),
	outcome, error_code, http_status,
	(SELECT c.input_tokens FROM request_count_results c WHERE c.request_id = request_view.request_id)`

func scanLogRow(rows *sql.Rows) (logRow, error) {
	var (
		row    logRow
		stream int
	)
	if errScan := rows.Scan(&row.RequestID, &row.StartedAt, &row.FinalizedAt, &row.KeyID,
		&row.Kind, &stream, &row.ModelRequested, &row.ModelResolved, &row.Provider,
		&row.InputTokens, &row.UncachedInput, &row.CacheRead, &row.CacheWrite,
		&row.OutputTokens, &row.ReasoningTokens, &row.TotalTokens, &row.TokenSource,
		&row.TokenQuality, &row.CostMicro, &row.ChargedMicro,
		&row.ChargedWalletMicro, &row.ChargedQuotaMicro, &row.UncoveredMicro,
		&row.SettlementLines, &row.UnclassifiedTokens,
		&row.LatencyMs, &row.TTFTMs, &row.AttemptCount,
		&row.Outcome, &row.ErrorCode, &row.HTTPStatus, &row.CountTokens); errScan != nil {
		return row, fmt.Errorf("đọc hàng nhật ký: %w", errScan)
	}
	row.Stream = stream != 0
	return row, nil
}

func (s *Server) queryLogs(where string, args []any) ([]logRow, error) {
	rows, errQuery := s.db.SQL().Query(
		`SELECT `+logColumns+` FROM request_view `+where, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc nhật ký: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]logRow, 0, 64)
	for rows.Next() {
		row, errScan := scanLogRow(rows)
		if errScan != nil {
			return nil, errScan
		}
		out = append(out, row)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt nhật ký: %w", errRows)
	}
	return out, nil
}

func (s *Server) meLogs(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	// Mệnh đề đầu tiên LUÔN là chủ sở hữu, và nó lấy từ phiên chứ không từ
	// tham số: một mã người dùng nhận từ trình duyệt là một cánh cửa mở.
	clauses := []string{"user_id = ?"}
	args := []any{who.User.ID}
	if keyID := strings.TrimSpace(r.URL.Query().Get("key_id")); keyID != "" {
		if _, errKey := s.ownedKey(who.User.ID, keyID); errKey != nil {
			fail(w, errKey)
			return
		}
		clauses = append(clauses, "key_id = ?")
		args = append(args, keyID)
	}
	if value := strings.TrimSpace(r.URL.Query().Get("outcome")); value != "" {
		clauses = append(clauses, "outcome = ?")
		args = append(args, value)
	}
	where := " WHERE " + strings.Join(clauses, " AND ")

	// TỔNG đếm từ bảng `requests`, không đếm qua request_view: xem chú thích
	// của đếmRequest. Đếm TRƯỚC khi args mọc thêm limit và offset.
	tổng, errĐếm := s.đếmRequest(where, args)
	if errĐếm != nil {
		fail(w, errĐếm)
		return
	}
	list, errList := s.queryLogs(where+" ORDER BY started_at DESC LIMIT ? OFFSET ?",
		append(args, limitOf(r, 100, 500), offsetOf(r)))
	if errList != nil {
		fail(w, errList)
		return
	}
	columns := s.userLogColumns()
	writeJSON(w, http.StatusOK, map[string]any{
		"logs": restrictLogs(list, columns), "columns": columns, "total": tổng,
	})
}

// đếmRequest đếm số request khớp bộ lọc, đọc THẲNG bảng `requests`.
//
// request_view LEFT JOIN một GROUP BY trên toàn bộ bảng chốt, nên đếm qua nó
// phải dựng cả bảng tạm ấy. Một request là một hàng ở cả hai chỗ (view bắt đầu
// từ `FROM requests r`), nên hai phép đếm cho cùng con số: đo trên dữ liệu thật
// cùng ra 7.481, view 39 ms và bảng 11 ms.
//
// Chỉ dùng được với mệnh đề chỉ nói tới cột của `requests`. Ba bộ lọc của
// /me/logs (user_id, key_id, outcome) đều là cột của bảng ấy.
func (s *Server) đếmRequest(where string, args []any) (int64, error) {
	var tổng int64
	if err := s.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM requests`+where, args...).Scan(&tổng); err != nil {
		return 0, fmt.Errorf("đếm request: %w", err)
	}
	return tổng, nil
}

// settingUserLogColumns là danh sách cột log user được xem, do người vận hành
// đặt ở trang quản trị. Cùng một bảng log với trang quản trị; người dùng chỉ
// thấy phần được tick, và phần không tick không rời máy chủ.
const settingUserLogColumns = "user_log_columns"

// DefaultUserLogColumns là bộ cột mặc định khi người vận hành chưa đặt.
//
// KHÔNG có "provider". Tên nhà cung cấp là chuyện của người vận hành: nó nói
// lượt gọi đi qua nhà bán lại nào, tức lộ nguồn của người vận hành. Bản trước bật nó
// trong bộ mặc định, nên một bản cài mới lộ ngay từ lượt đăng nhập đầu tiên.
// Cột vẫn còn trong danh sách để người vận hành tự bật nếu họ muốn.
var DefaultUserLogColumns = []string{"time", "key", "model", "result", "latency", "input", "output", "cost"}

// logFrameFields là bộ trường LUÔN gửi, bất kể người vận hành tick cột nào.
//
// Chúng quyết định TRẠNG THÁI của một dòng chứ không phải một con số: thiếu
// finalized_at thì mọi dòng hiện "Đang chạy", thiếu kind thì một lượt đếm token
// hiện như một lượt gọi thật. Bản trước để finalized_at nằm trong cột "time",
// nên hai ô khác chạy đúng chỉ vì cột ấy tình cờ đang được tick.
//
// request_id luôn đi kèm vì trang cần nó để hỏi chi tiết; nó không tiết lộ gì
// ngoài một mã ngẫu nhiên.
var logFrameFields = []string{"request_id", "finalized_at", "kind"}

// logColumnFields nối tên cột trên màn hình với các trường JSON nó đọc.
//
// PHẢI KHAI ĐÚNG THỨ HÀM VẼ ĐỌC, không phải thứ tên cột gợi ra. restrictLogs
// xoá mọi trường không khai, và JS viết Number(l.x||0) nên một trường bị xoá in
// ra số 0 chứ không phải dấu gạch — tức một lời nói dối im lặng. Đo được 6.587
// dòng đang in "↓0 / ↑0" vì cột "total" chỉ khai total_tokens trong khi ô ấy
// đọc thêm năm trường nữa.
var logColumnFields = map[string][]string{
	"time":        {"started_at"},
	"key":         {"key_id"},
	"model":       {"model_requested", "model_resolved"},
	"provider":    {"provider"},
	"result":      {"outcome", "error_code", "http_status", "count_tokens"},
	"attempts":    {"attempt_count", "settlement_lines"},
	"latency":     {"latency_ms"},
	"ttft":        {"ttft_ms"},
	"input":       {"input_tokens", "cache_read", "cache_write"},
	"output":      {"output_tokens"},
	"reasoning":   {"reasoning_tokens"},
	"cache_read":  {"cache_read"},
	"cache_write": {"cache_write"},
	// Ô Tổng token gọi cả bộ ba vẽ ở shared.js, nên nó đọc SÁU trường chứ không
	// một. Đây chính là hàng đã hỏng trên bản chạy thật.
	"total":   {"total_tokens", "uncached_input", "output_tokens", "reasoning_tokens", "cache_read", "cache_write", "unclassified_tokens"},
	"src":     {"token_source", "token_quality"},
	"cost":    {"cost_micro"},
	"charged": {"charged_micro", "uncovered_micro", "cost_micro", "charged_wallet_micro", "charged_quota_micro"},
	"stream":  {"stream"},
	"rid":     {"request_id"},
}

// FieldsOfColumn trả về những trường JSON một cột trên màn hình cần đọc, gồm
// cả bộ trường khung. Mở ra ngoài gói để phép kiểm đối chiếu hai bề mặt hỏi
// được: với bộ cột đang dùng thật, JSON có đủ trường cho từng ô hay không.
func FieldsOfColumn(column string) []string {
	out := append([]string(nil), logFrameFields...)
	return append(out, logColumnFields[column]...)
}

// AllUserLogColumns liệt kê mọi cột người vận hành có thể mở cho trang người
// dùng, theo thứ tự ổn định để trang cài đặt và kiểm thử cùng đọc một danh sách.
func AllUserLogColumns() []string {
	out := make([]string, 0, len(logColumnFields))
	for c := range logColumnFields {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

func (s *Server) userLogColumns() []string {
	raw := strings.TrimSpace(s.setting(settingUserLogColumns, ""))
	if raw == "" {
		return append([]string(nil), DefaultUserLogColumns...)
	}
	out := make([]string, 0, 12)
	for _, c := range strings.Split(raw, ",") {
		c = strings.TrimSpace(c)
		if _, known := logColumnFields[c]; known {
			out = append(out, c)
		}
	}
	return out
}

// restrictLogs giữ lại đúng các trường thuộc cột được phép, cộng bộ trường
// khung ở logFrameFields.
func restrictLogs(list []logRow, columns []string) []map[string]any {
	allowed := map[string]bool{}
	for _, f := range logFrameFields {
		allowed[f] = true
	}
	for _, c := range columns {
		for _, f := range logColumnFields[c] {
			allowed[f] = true
		}
	}
	out := make([]map[string]any, 0, len(list))
	for _, row := range list {
		raw, errJSON := json.Marshal(row)
		if errJSON != nil {
			continue
		}
		var m map[string]any
		if errJSON = json.Unmarshal(raw, &m); errJSON != nil {
			continue
		}
		for k := range m {
			if !allowed[k] {
				delete(m, k)
			}
		}
		out = append(out, m)
	}
	return out
}

// ---------------------------------------------------------------- thống kê

// Ba khung thời gian của biểu đồ nhỏ, cùng bề rộng cột của từng khung.
//
// Cột rộng theo khung chứ không cố định: 30 ngày chia theo giờ là 720 điểm
// trên một biểu đồ rộng vài trăm điểm ảnh, tức là vẽ ra thứ không ai đọc được
// và bắt trình duyệt dựng 720 phần tử để làm việc đó.
const (
	hourMs = int64(60 * 60 * 1000)
	dayMs  = 24 * hourMs
)

func rangeOf(name string) (span, bucket int64) {
	switch name {
	case "7d":
		return 7 * dayMs, dayMs
	case "30d":
		return 30 * dayMs, dayMs
	default:
		return dayMs, hourMs
	}
}

func (s *Server) meStats(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("range"))
	span, bucket := rangeOf(name)
	to := store.Now()
	from := to - span
	// Cột chia theo giờ của người xem: cột một ngày cắt theo giờ UTC thì với
	// người ở Việt Nam bắt đầu lúc 7 giờ sáng.
	tz := usage.TZOffset(r.URL.Query().Get("tz"))
	đầu := usage.SlotStart(from, bucket, tz)

	var totals struct {
		Requests     int64 `json:"requests"`
		OK           int64 `json:"ok"`
		Failed       int64 `json:"failed"`
		Canceled     int64 `json:"canceled"`
		TotalTokens  int64 `json:"total_tokens"`
		ChargedMicro int64 `json:"charged_micro"`
	}
	// Một câu duy nhất, đọc từ request_view: tiền của một request chỉ có một
	// nguồn, và khung nhìn đó là chỗ duy nhất cộng nó.
	if errRow := s.db.SQL().QueryRow(`
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN outcome = 'ok' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN outcome = 'canceled' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(total_tokens), 0),
		       COALESCE(SUM(charged_micro), 0)
		  FROM request_view
		 WHERE user_id = ? AND started_at BETWEEN ? AND ?`,
		who.User.ID, from, to).Scan(&totals.Requests, &totals.OK, &totals.Failed,
		&totals.Canceled, &totals.TotalTokens, &totals.ChargedMicro); errRow != nil {
		fail(w, fmt.Errorf("đọc thống kê: %w", errRow))
		return
	}

	rows, errQuery := s.db.SQL().Query(`
		SELECT (started_at - ?) / ? AS slot,
		       COUNT(*),
		       COALESCE(SUM(CASE WHEN outcome = 'failed' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN outcome = 'canceled' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(total_tokens), 0),
		       COALESCE(SUM(charged_micro), 0)
		  FROM request_view
		 WHERE user_id = ? AND started_at BETWEEN ? AND ?
		 GROUP BY slot`, đầu, bucket, who.User.ID, from, to)
	if errQuery != nil {
		fail(w, fmt.Errorf("đọc chuỗi thống kê: %w", errQuery))
		return
	}
	defer func() { _ = rows.Close() }()

	type point struct {
		At           int64 `json:"at"`
		Requests     int64 `json:"requests"`
		Failed       int64 `json:"failed"`
		Canceled     int64 `json:"canceled"`
		TotalTokens  int64 `json:"total_tokens"`
		ChargedMicro int64 `json:"charged_micro"`
	}
	// Trả ĐỦ mọi cột của khoảng, cột không có lượt nào mang số 0: bỏ cột trống
	// thì hai ngày cách xa nhau đứng cạnh nhau. Cả khoảng không có lượt nào thì
	// danh sách rỗng, để trang nói ra bằng chữ.
	points := []point{}
	for rows.Next() {
		var i int64
		var p point
		if errScan := rows.Scan(&i, &p.Requests, &p.Failed, &p.Canceled, &p.TotalTokens,
			&p.ChargedMicro); errScan != nil {
			fail(w, fmt.Errorf("đọc điểm thống kê: %w", errScan))
			return
		}
		if len(points) == 0 {
			points = make([]point, (usage.SlotStart(to, bucket, tz)-đầu)/bucket+1)
			for j := range points {
				points[j].At = đầu + int64(j)*bucket
			}
		}
		p.At = points[i].At
		points[i] = p
	}
	if errRows := rows.Err(); errRows != nil {
		fail(w, fmt.Errorf("duyệt chuỗi thống kê: %w", errRows))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to, "bucket_ms": bucket,
		"totals": totals, "points": points,
	})
}

// ------------------------------------------------------ kiểm key công khai

// keyFromRequest đọc chuỗi key khách đưa và tra hàng key của nó.
//
// Không cần phiên đăng nhập: chính chuỗi key LÀ bằng chứng. Người cầm key được
// xem tình trạng và hạn mức của key đó, và không gì khác — không tên chủ,
// không số dư ví, không key nào khác của cùng chủ.
func (s *Server) keyFromRequest(r *http.Request) (keys.Key, error) {
	plaintext := strings.TrimSpace(r.URL.Query().Get("key"))
	if plaintext == "" {
		plaintext = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}
	if plaintext == "" {
		return keys.Key{}, fmt.Errorf("%w: thiếu chuỗi key", store.ErrNotFound)
	}
	return keys.ByHash(s.db, crypto.HashKey(plaintext))
}

func (s *Server) keyCheck(w http.ResponseWriter, r *http.Request) {
	key, errKey := s.keyFromRequest(r)
	if errKey != nil {
		if errors.Is(errKey, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "không có key nào khớp chuỗi này")
			return
		}
		fail(w, errKey)
		return
	}
	now := store.Now()
	view, errView := plans.BuildView(s.db, plans.KeyFacts{
		ID: key.ID, Status: key.Status, ExpiresAt: key.ExpiresAt,
	}, now)
	if errView != nil {
		fail(w, errView)
		return
	}
	stats, errStats := s.keyStats(key.ID)
	if errStats != nil {
		fail(w, errStats)
		return
	}
	// Khối Hạn mức đã dùng đi kèm NGAY trong câu trả lời đầu tiên, ở mốc tự
	// chọn: trang dán key vào là thấy luôn, không phải chờ một lượt hỏi thứ
	// hai. Đổi mốc hay đổi đại lượng thì mới gọi /v1/key/usage.
	dung, errDung := usage.Report(s.db, usage.Input{
		TZ: r.URL.Query().Get("tz"), KeyID: key.ID, AllowGroups: nhómChoPhép,
	})
	if errDung != nil {
		fail(w, errDung)
		return
	}
	gắn, errGắn := soCredentialGắn(s.db, []string{key.ID})
	if errGắn != nil {
		fail(w, errGắn)
		return
	}
	cheNguồn(view.Plans)
	out := map[string]any{
		"masked":     key.Masked(),
		"name":       key.Name,
		"status":     key.Status,
		"expires_at": key.ExpiresAt,
		"expired":    key.Expired(now),
		"view":       view,
		"stats":      stats,
		"usage":      dung,
		// Người cầm chuỗi key KHÔNG phải chủ key: danh sách IP chỉ đếm.
		"info": dựngThôngTinKey(key, gắn[key.ID], false),
	}
	// Người đang đăng nhập dán đúng key của mình thì trang mời mở thẳng trang
	// quản lý key đó. Mã key chỉ đi ra khi phiên là của CHỦ key; phiên hỏng hay
	// của người khác thì lượt kiểm vẫn trả như với khách.
	if who, errWho := s.phiênCủa(r); errWho == nil && who.User.ID == key.UserID {
		out["own_key_id"] = key.ID
	}
	writeJSON(w, http.StatusOK, out)
}

// nhómChoPhép là danh sách nhóm mở cho người dùng: CHỈ theo model.
//
// Nhóm theo credential, theo nhà cung cấp hay theo user là số của cả hệ. Một
// người dùng thấy được chúng là thấy được hạ tầng và thấy được người khác.
var nhómChoPhép = []string{"model"}

// meUsage là khối Hạn mức đã dùng của chính người đang đăng nhập.
//
// UserID ĐẶT CỨNG từ phiên, không lấy từ tham số: một mã người dùng nhận từ
// trình duyệt là một cánh cửa mở. key_id là tuỳ chọn và phải thuộc về chính
// người ấy, kiểm bằng ownedKey như mọi tuyến khác.
func (s *Server) meUsage(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	in := usage.Input{
		Range:       r.URL.Query().Get("range"),
		Group:       r.URL.Query().Get("group"),
		Metric:      r.URL.Query().Get("metric"),
		TZ:          r.URL.Query().Get("tz"),
		UserID:      who.User.ID,
		AllowGroups: nhómChoPhép,
	}
	if keyID := strings.TrimSpace(r.URL.Query().Get("key_id")); keyID != "" {
		if _, errKey := s.ownedKey(who.User.ID, keyID); errKey != nil {
			fail(w, errKey)
			return
		}
		in.KeyID = keyID
	}
	s.trảUsage(w, in)
}

// keyUsage là khối Hạn mức đã dùng của MỘT key, cho người dán chuỗi key.
//
// Không đòi tài khoản, đúng như /v1/key/check: người giữ chuỗi key được xem số
// của chính key ấy. KeyID đặt cứng theo key vừa tra, nên không tham số nào mở
// ra được key khác.
func (s *Server) keyUsage(w http.ResponseWriter, r *http.Request) {
	key, errKey := s.keyFromRequest(r)
	if errKey != nil {
		if errors.Is(errKey, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "không có key nào khớp chuỗi này")
			return
		}
		fail(w, errKey)
		return
	}
	s.trảUsage(w, usage.Input{
		Range:       r.URL.Query().Get("range"),
		Group:       r.URL.Query().Get("group"),
		Metric:      r.URL.Query().Get("metric"),
		TZ:          r.URL.Query().Get("tz"),
		KeyID:       key.ID,
		AllowGroups: nhómChoPhép,
	})
}

// trảUsage là một chỗ duy nhất dịch lỗi của gói usage thành mã HTTP.
func (s *Server) trảUsage(w http.ResponseWriter, in usage.Input) {
	out, errReport := usage.Report(s.db, in)
	if errReport != nil {
		if errors.Is(errReport, usage.ErrBadInput) {
			writeErr(w, http.StatusBadRequest, errReport.Error())
			return
		}
		fail(w, errReport)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// keyStats là dải ô thống kê trọn đời của một key, gắn vào câu trả lời của
// /v1/key/check.
//
// ĐỌC THẲNG HAI BẢNG, không qua request_view. Đo bằng EXPLAIN QUERY PLAN: khung
// nhìn ấy MATERIALIZE một câu GROUP BY request_id trên toàn bộ bảng settlements
// bất kể lọc theo key nào, và đo thời gian thật ra 73 ms so với 11-22 ms khi
// đọc thẳng. Hai đường cho cùng con số, nên ở đây lệch khỏi khung nhìn chỉ được
// về tốc độ, không mất gì về đúng-sai — và tốc độ trên một tuyến công khai là
// chuyện an toàn, không phải chuyện tiện.
//
// KHÔNG có số dư ví ở đây, và không có charged_wallet_micro: con số thứ hai lộ
// chuyện ví đã bị trừ, tức bước đầu để đoán ra số dư của chủ key.
func (s *Server) keyStats(keyID string) (map[string]any, error) {
	var (
		dòngChốt, chưaĐo             int64
		tổngToken, vào, ra, đọc, ghi int64
		suyLuận, khôngPhânLoại       int64
		giá, chưaThu                 int64
	)
	// Một câu cho bảng chốt tiền: nó ăn idx_settle_key. Vế thứ hai của cả hai câu là phần
	// cộng dồn của chi tiết đã xoá vì quá hạn giữ lịch sử.
	if err := s.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(lines), 0), COALESCE(SUM(unmeasured_lines), 0),
		       COALESCE(SUM(total_tokens), 0), COALESCE(SUM(uncached_input), 0),
		       COALESCE(SUM(output), 0), COALESCE(SUM(cache_read), 0),
		       COALESCE(SUM(cache_write), 0), COALESCE(SUM(reasoning), 0),
		       COALESCE(SUM(unclassified), 0),
		       COALESCE(SUM(cost_micro), 0), COALESCE(SUM(uncovered_micro), 0)
		  FROM (SELECT 1 AS lines, total_tokens = 0 AS unmeasured_lines, total_tokens, uncached_input, output,
		               cache_read, cache_write, reasoning, unclassified, cost_micro, uncovered_micro
		          FROM settlements WHERE key_id = ?
		        UNION ALL
		        SELECT lines, unmeasured_lines, total_tokens, uncached_input, output,
		               cache_read, cache_write, reasoning, unclassified, cost_micro, uncovered_micro
		          FROM purged_settlement_totals WHERE key_id = ?)`, keyID, keyID).
		Scan(&dòngChốt, &chưaĐo, &tổngToken, &vào, &ra, &đọc, &ghi,
			&suyLuận, &khôngPhânLoại, &giá, &chưaThu); err != nil {
		return nil, fmt.Errorf("đọc thống kê chốt tiền của key %s: %w", keyID, err)
	}

	var (
		sốRequest, xong, hỏng, đứt, đangChạy int64
		mốcĐầu, mốcCuối                      int64
	)
	// Một câu cho bảng request: nó ăn idx_requests_key_time.
	if err := s.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(requests), 0), COALESCE(SUM(ok), 0), COALESCE(SUM(failed), 0),
		       COALESCE(SUM(canceled), 0), COALESCE(SUM(inflight), 0),
		       COALESCE(MIN(first_at), 0), COALESCE(MAX(last_at), 0)
		  FROM (SELECT 1 AS requests, outcome = 'ok' AS ok, outcome = 'failed' AS failed,
		               outcome = 'canceled' AS canceled, finalized_at IS NULL AS inflight,
		               started_at AS first_at, started_at AS last_at
		          FROM requests WHERE key_id = ?
		        UNION ALL
		        SELECT requests, ok, failed, canceled, 0, first_at, last_at
		          FROM purged_request_totals WHERE key_id = ?)`, keyID, keyID).
		Scan(&sốRequest, &xong, &hỏng, &đứt, &đangChạy, &mốcĐầu, &mốcCuối); err != nil {
		return nil, fmt.Errorf("đọc thống kê request của key %s: %w", keyID, err)
	}

	// MẪU SỐ LÀ MỌI REQUEST ĐÃ CHỐT: ok, failed và canceled. Request còn đang
	// chạy chưa có kết quả nên không vào; stream canceled là một kết quả
	// không thành công, nên nó vào mẫu số chứ không vào tử số.
	var tỷLệ float64
	if đãChốt := xong + hỏng + đứt; đãChốt > 0 {
		tỷLệ = math.Round(float64(xong)*1000/float64(đãChốt)) / 10
	}

	return map[string]any{
		"settled_lines":    dòngChốt,
		"unmeasured_lines": chưaĐo,
		"total_tokens":     tổngToken,
		"uncached_input":   vào,
		"output":           ra,
		"cache_read":       đọc,
		"cache_write":      ghi,
		"reasoning":        suyLuận,
		"unclassified":     khôngPhânLoại,
		"cost_micro":       giá,
		"uncovered_micro":  chưaThu,
		"requests":         sốRequest,
		"ok":               xong,
		"failed":           hỏng,
		"canceled":         đứt,
		"inflight":         đangChạy,
		"ok_percent":       tỷLệ,
		"first_at":         mốcĐầu,
		"last_at":          mốcCuối,
	}, nil
}

func (s *Server) keyLogs(w http.ResponseWriter, r *http.Request) {
	key, errKey := s.keyFromRequest(r)
	if errKey != nil {
		if errors.Is(errKey, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "không có key nào khớp chuỗi này")
			return
		}
		fail(w, errKey)
		return
	}
	list, errList := s.queryLogs(" WHERE key_id = ? ORDER BY started_at DESC LIMIT ?",
		[]any{key.ID, limitOf(r, 50, 200)})
	if errList != nil {
		fail(w, errList)
		return
	}
	columns := s.userLogColumns()
	writeJSON(w, http.StatusOK, map[string]any{"masked": key.Masked(), "logs": restrictLogs(list, columns), "columns": columns})
}
