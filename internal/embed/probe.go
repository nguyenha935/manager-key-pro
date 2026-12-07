package embed

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Sync quét lại config.yaml rồi gọi thử mọi model chưa gọi thử lần nào.
//
// Chạy sau mỗi lượt làm tươi danh mục, tức đúng lúc config.yaml có thể vừa
// đổi; không có vòng định kỳ riêng nào. Một lượt chạy một lúc: lượt tự động
// tới trong khi lượt trước chưa xong thì thôi, vì lượt trước sẽ thấy cùng một
// tệp. Lượt người vận hành bấm thì chờ, xem SyncNow.
func (s *Service) Sync(ctx context.Context) {
	if !s.syncMu.TryLock() {
		return
	}
	defer s.syncMu.Unlock()
	s.runSync(ctx)
}

// SyncNow như Sync nhưng chờ lượt đang chạy xong thay vì bỏ qua: người vận
// hành vừa đánh dấu hay vừa bấm gọi thử thì lượt của họ phải chạy.
func (s *Service) SyncNow(ctx context.Context) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.runSync(ctx)
}

func (s *Service) runSync(ctx context.Context) {
	s.syncing.Store(true)
	defer s.syncing.Store(false)
	if _, err := s.Scan(); err != nil {
		if err != errNoConfig {
			logf("quét config.yaml: %v", err)
		}
		return
	}
	due, err := s.dueProbes(store.Now())
	if err != nil {
		logf("tìm model cần gọi thử: %v", err)
		return
	}
	for _, t := range due {
		if ctx.Err() != nil {
			return
		}
		s.Probe(ctx, t.CredentialID, t.Model)
	}
}

// dueProbes trả các cặp chưa gọi thử, các cặp mà lần thử trước gặp lỗi tạm
// thời từ probeRetry trở lên, và các cặp bị đánh "failed" mà không có kết quả
// của giao thức nào.
//
// Nhóm cuối là phán quyết của bộ gọi thử cũ, vốn chỉ thử /embeddings: ngày
// 2026-10-18 bốn model Voyage (multimodal-3, multimodal-3.5, context-3,
// context-4) bị đánh failed vì /embeddings trả 400, trong khi chúng phục vụ ở
// đường riêng. Một lượt gọi thử mới luôn để lại hàng giao thức, nên mỗi cặp
// như vậy chỉ được thử lại một lần.
func (s *Service) dueProbes(now int64) ([]target, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT credential_id, model FROM embed_targets t
		 WHERE dialect <> '' AND enabled = 1 AND state_at <= ?
		   AND (state = ? OR (state = ? AND NOT EXISTS (
		        SELECT 1 FROM embed_protocols p
		         WHERE p.credential_id = t.credential_id AND p.model = t.model)))
		 ORDER BY state_at, credential_id, model LIMIT ?`,
		now-probeRetry.Milliseconds(), StatePending, StateFailed, probePerSync)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.CredentialID, &t.Model); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Probe gọi thử MỘT cặp credential và model bằng một câu ngắn, ở MỌI giao thức
// của loại credential ấy, rồi ghi kết quả. Lượt gọi thử không đi qua cổng nhận
// và không tính vào key nào: nó là chi phí của người vận hành, vài token mỗi
// model. Ping bị từ chối là một lỗi 4xx của nhà cung cấp và không tốn token.
func (s *Service) Probe(ctx context.Context, credentialID, model string) error {
	t, err := s.target(credentialID, model)
	if err != nil {
		return err
	}
	c, global, ok := s.credential(credentialID)
	if !ok {
		return fmt.Errorf("config.yaml không còn credential %s", credentialID)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req := embedRequest{
		raw:   map[string]json.RawMessage{"input": json.RawMessage(`"ping"`)},
		model: t.Model, items: []item{{{text: "ping"}}}, count: 1,
	}
	var tried []protocolResult
	for _, p := range protocolsOf(t.Dialect) {
		res := s.invoke(ctx, c.ConfigCredential, global, t, p, req)
		tried = append(tried, protocolResult{protocol: p, res: res, verdict: classify(res)})
	}
	s.recordProbe(t, tried)
	return nil
}

// protocolResult là kết quả gọi thử một giao thức.
type protocolResult struct {
	protocol string
	res      callResult
	verdict  verdict
}

func (s *Service) target(credentialID, model string) (target, error) {
	t := target{CredentialID: credentialID, Model: model}
	err := s.DB.SQL().QueryRow(`
		SELECT upstream, provider, dialect, detected_by FROM embed_targets
		 WHERE credential_id = ? AND model = ?`, credentialID, model).
		Scan(&t.Upstream, &t.Provider, &t.Dialect, &t.DetectedBy)
	if err != nil {
		return t, fmt.Errorf("không có model %s trên credential %s: %w", model, credentialID, err)
	}
	return t, nil
}

// recordProbe ghi một lượt gọi thử: mỗi giao thức một hàng, rồi trạng thái
// chung của cặp. Cặp dùng được khi MỘT giao thức trả vector; số chiều và cờ
// khai token lấy từ giao thức đầu tiên trả vector theo thứ tự ưu tiên. Không
// giao thức nào chạy mà có lỗi tạm thời thì cặp chờ gọi thử lại; còn lại là
// "failed", kèm lời từ chối của từng giao thức để người vận hành đọc.
// embedTargetExists kiểm hàng cha trong embed_targets còn tồn tại trong cùng
// giao dịch hay không để không bao giờ sinh hàng mồ côi ở embed_protocols (khi
// phục vụ ở nhánh tiền-quét hoặc khi DeleteProvider vừa xoá hàng cha).
func embedTargetExists(tx *sql.Tx, credentialID, model string) (bool, error) {
	var one int
	err := tx.QueryRow(`SELECT 1 FROM embed_targets WHERE credential_id = ? AND model = ?`, credentialID, model).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) recordProbe(t target, tried []protocolResult) {
	if len(tried) == 0 {
		return
	}
	now := store.Now()
	err := s.DB.Tx(func(tx *sql.Tx) error {
		if ok, err := embedTargetExists(tx, t.CredentialID, t.Model); err != nil || !ok {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM embed_protocols WHERE credential_id = ? AND model = ?`,
			t.CredentialID, t.Model); err != nil {
			return err
		}
		var best *protocolResult
		transient := false
		var why []string
		for i := range tried {
			r := &tried[i]
			state := StateFailed
			switch r.verdict {
			case verdictOK:
				state = StateOK
				if best == nil {
					best = r
				}
			case verdictTransient:
				state, transient = StatePending, true
			}
			if r.verdict != verdictOK {
				why = append(why, r.protocol+": "+describe(r.res))
			}
			if _, err := tx.Exec(`
				INSERT INTO embed_protocols (credential_id, model, protocol, state, http_status, detail, dims, state_at)
				VALUES (?,?,?,?,?,?,?,?)`,
				t.CredentialID, t.Model, r.protocol, state, r.res.status, clip(r.res.message), r.res.dims, now); err != nil {
				return err
			}
		}
		// Một giao thức duy nhất thì chi tiết là câu của nhà cung cấp, như
		// trước khi có nhiều giao thức; nhiều giao thức thì ghi từng cái.
		detail := clip(tried[0].res.message)
		if len(tried) > 1 {
			detail = clip(strings.Join(why, " · "))
		}
		var err error
		switch {
		case best != nil:
			usage := 0
			if best.res.usage {
				usage = 1
			}
			_, err = tx.Exec(`
				UPDATE embed_targets
				   SET state = ?, state_at = ?, http_status = ?, detail = '', dims = ?, usage_reported = ?
				 WHERE credential_id = ? AND model = ?`,
				StateOK, now, http.StatusOK, best.res.dims, usage, t.CredentialID, t.Model)
		case transient:
			_, err = tx.Exec(`
				UPDATE embed_targets SET state_at = ?, http_status = ?, detail = ?
				 WHERE credential_id = ? AND model = ? AND state = ?`,
				now, tried[0].res.status, detail, t.CredentialID, t.Model, StatePending)
		default:
			_, err = tx.Exec(`
				UPDATE embed_targets SET state = ?, state_at = ?, http_status = ?, detail = ?
				 WHERE credential_id = ? AND model = ?`,
				StateFailed, now, tried[0].res.status, detail, t.CredentialID, t.Model)
		}
		return err
	})
	if err != nil {
		logf("ghi kết quả gọi thử %s trên %s: %v", t.Model, t.CredentialID, err)
	}
}

// describe tóm một kết quả hỏng thành một câu ngắn.
func describe(r callResult) string {
	if r.status == 0 {
		return r.message
	}
	return fmt.Sprintf("HTTP %d %s", r.status, r.message)
}

// record ghi kết quả của một lượt gọi THẬT: hàng của giao thức đã dùng, rồi
// trạng thái chung của cặp.
//
// Lượt gọi thật là bằng chứng mới hơn lần gọi thử. Nhưng một lượt bị nhà cung
// cấp trả 400 nói về request của khách, không nói gì về cặp credential và
// model, nên không ghi. Lỗi tạm thời giữ trạng thái cũ của một cặp đã chạy
// được; chỉ cặp chưa chạy lần nào mới ghi chi tiết lỗi để người vận hành đọc.
//
// Số chiều trên bảng là số chiều MẶC ĐỊNH của model. Một lượt khách xin
// dimensions trả đúng số chiều khách chọn, nên không được ghi đè cột ấy: ngày
// 2026-10-16 lượt 7b90166b xin 1536 và cột của một credential Gemini hiện 1536
// trong khi sáu credential khác cùng model hiện 3072.
func (s *Service) record(t target, protocol string, req embedRequest, res callResult, v verdict) {
	if v == verdictClient {
		return
	}
	now := store.Now()
	dims := res.dims
	if req.dims > 0 {
		dims = 0
	}
	err := s.DB.Tx(func(tx *sql.Tx) error {
		if ok, err := embedTargetExists(tx, t.CredentialID, t.Model); err != nil || !ok {
			return err
		}
		var err error
		switch v {
		case verdictOK:
			usage := 0
			if res.usage {
				usage = 1
			}
			if _, err = tx.Exec(`
				INSERT INTO embed_protocols (credential_id, model, protocol, state, http_status, detail, dims, state_at)
				VALUES (?,?,?,?,?,'',?,?)
				ON CONFLICT(credential_id, model, protocol) DO UPDATE SET
					state = excluded.state, http_status = excluded.http_status, detail = '',
					dims = CASE WHEN excluded.dims > 0 THEN excluded.dims ELSE embed_protocols.dims END,
					state_at = excluded.state_at`,
				t.CredentialID, t.Model, protocol, StateOK, http.StatusOK, dims, now); err != nil {
				return err
			}
			_, err = tx.Exec(`
				UPDATE embed_targets
				   SET state = ?, state_at = ?, http_status = ?, detail = '',
				       dims = CASE WHEN ? > 0 THEN ? ELSE dims END, usage_reported = ?
				 WHERE credential_id = ? AND model = ?`,
				StateOK, now, http.StatusOK, dims, dims, usage, t.CredentialID, t.Model)
		case verdictCredential, verdictModel:
			if _, err = tx.Exec(`
				INSERT INTO embed_protocols (credential_id, model, protocol, state, http_status, detail, state_at)
				VALUES (?,?,?,?,?,?,?)
				ON CONFLICT(credential_id, model, protocol) DO UPDATE SET
					state = excluded.state, http_status = excluded.http_status,
					detail = excluded.detail, state_at = excluded.state_at`,
				t.CredentialID, t.Model, protocol, StateFailed, res.status, clip(res.message), now); err != nil {
				return err
			}
			_, err = tx.Exec(`
				UPDATE embed_targets SET state = ?, state_at = ?, http_status = ?, detail = ?
				 WHERE credential_id = ? AND model = ?`,
				StateFailed, now, res.status, clip(res.message), t.CredentialID, t.Model)
		case verdictTransient:
			_, err = tx.Exec(`
				UPDATE embed_targets SET state_at = ?, http_status = ?, detail = ?
				 WHERE credential_id = ? AND model = ? AND state = ?`,
				now, res.status, clip(res.message), t.CredentialID, t.Model, StatePending)
		}
		return err
	})
	if err != nil {
		logf("ghi kết quả gọi %s trên %s: %v", t.Model, t.CredentialID, err)
	}
}

// recordProtocolAttemptFailed ghi riêng một giao thức đã thử hỏng trong vòng tự
// dò đa giao thức của cặp StatePending, KHÔNG đổi trạng thái tổng của embed_targets.
func (s *Service) recordProtocolAttemptFailed(t target, protocol string, res callResult) {
	now := store.Now()
	if err := s.DB.Tx(func(tx *sql.Tx) error {
		if ok, err := embedTargetExists(tx, t.CredentialID, t.Model); err != nil || !ok {
			return err
		}
		_, err := tx.Exec(`
			INSERT INTO embed_protocols (credential_id, model, protocol, state, http_status, detail, state_at)
			VALUES (?,?,?,?,?,?,?)
			ON CONFLICT(credential_id, model, protocol) DO UPDATE SET
				state = excluded.state, http_status = excluded.http_status,
				detail = excluded.detail, state_at = excluded.state_at`,
			t.CredentialID, t.Model, protocol, StateFailed, res.status, clip(res.message), now)
		return err
	}); err != nil {
		logf("ghi kết quả thử giao thức %s của %s trên %s: %v", protocol, t.Model, t.CredentialID, err)
	}
}

// okProtocols trả các giao thức đã trả vector của mọi cặp, khoá theo
// credential và model, theo thứ tự ưu tiên của loại credential.
func (s *Service) okProtocols() (map[[2]string][]string, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT p.credential_id, p.model, p.protocol, t.dialect
		  FROM embed_protocols p
		  JOIN embed_targets t ON t.credential_id = p.credential_id AND t.model = p.model
		 WHERE p.state = ?`, StateOK)
	if err != nil {
		return nil, fmt.Errorf("đọc giao thức của model embedding: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[[2]string][]string{}
	order := map[[2]string]string{}
	for rows.Next() {
		var cred, model, protocol, dialect string
		if err := rows.Scan(&cred, &model, &protocol, &dialect); err != nil {
			return nil, err
		}
		k := [2]string{cred, model}
		out[k] = append(out[k], protocol)
		order[k] = dialect
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for k, list := range out {
		var sorted []string
		for _, p := range protocolsOf(order[k]) {
			if slices.Contains(list, p) {
				sorted = append(sorted, p)
			}
		}
		out[k] = sorted
	}
	return out, nil
}

// clip cắt câu lỗi về độ dài đủ đọc trên giao diện, không cắt giữa một ký tự.
func clip(s string) string {
	const limit = 500
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
