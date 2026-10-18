package embed

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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

// dueProbes trả các cặp chưa gọi thử, và các cặp mà lần thử trước gặp lỗi tạm
// thời từ probeRetry trở lên.
func (s *Service) dueProbes(now int64) ([]target, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT credential_id, model FROM embed_targets
		 WHERE state = ? AND dialect <> '' AND enabled = 1 AND state_at <= ?
		 ORDER BY state_at, credential_id, model LIMIT ?`,
		StatePending, now-probeRetry.Milliseconds(), probePerSync)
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

// Probe gọi thử MỘT cặp credential và model bằng một câu ngắn, rồi ghi kết
// quả. Lượt gọi thử không đi qua cổng nhận và không tính vào key nào: nó là
// chi phí của người vận hành, vài token mỗi model.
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
	res := s.invoke(ctx, c.ConfigCredential, global, t, req)
	s.record(t, req, res, classify(res), true)
	return nil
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

// record ghi kết quả của một lần gọi vào embed_targets.
//
// Lượt gọi THẬT cũng ghi, vì nó là bằng chứng mới hơn lần gọi thử. Nhưng một
// lượt gọi thật bị nhà cung cấp trả 400 nói về request của khách, không nói gì
// về cặp credential và model, nên không ghi. Lỗi tạm thời giữ trạng thái cũ
// của một cặp đã chạy được; chỉ cặp chưa chạy lần nào mới ghi chi tiết lỗi để
// người vận hành đọc.
//
// Số chiều trên bảng là số chiều MẶC ĐỊNH của model. Một lượt khách xin
// dimensions trả đúng số chiều khách chọn, nên không được ghi đè cột ấy: ngày
// 2026-10-16 lượt 7b90166b xin 1536 và cột của một credential Gemini hiện 1536
// trong khi sáu credential khác cùng model hiện 3072.
func (s *Service) record(t target, req embedRequest, res callResult, v verdict, probe bool) {
	now := store.Now()
	var err error
	switch v {
	case verdictOK:
		usage := 0
		if res.usage {
			usage = 1
		}
		dims := res.dims
		if req.dims > 0 {
			dims = 0
		}
		_, err = s.DB.SQL().Exec(`
			UPDATE embed_targets
			   SET state = ?, state_at = ?, http_status = ?, detail = '',
			       dims = CASE WHEN ? > 0 THEN ? ELSE dims END, usage_reported = ?
			 WHERE credential_id = ? AND model = ?`,
			StateOK, now, http.StatusOK, dims, dims, usage, t.CredentialID, t.Model)
	case verdictCredential, verdictModel, verdictClient:
		// Một câu "ping" bị từ chối không phải lỗi của khách nào: nhà cung
		// cấp không nhận model hay giao thức này ở credential ấy.
		if v == verdictClient && !probe {
			return
		}
		_, err = s.DB.SQL().Exec(`
			UPDATE embed_targets SET state = ?, state_at = ?, http_status = ?, detail = ?
			 WHERE credential_id = ? AND model = ?`,
			StateFailed, now, res.status, clip(res.message), t.CredentialID, t.Model)
	case verdictTransient:
		_, err = s.DB.SQL().Exec(`
			UPDATE embed_targets SET state_at = ?, http_status = ?, detail = ?
			 WHERE credential_id = ? AND model = ? AND state = ?`,
			now, res.status, clip(res.message), t.CredentialID, t.Model, StatePending)
	}
	if err != nil {
		logf("ghi kết quả gọi %s trên %s: %v", t.Model, t.CredentialID, err)
	}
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
