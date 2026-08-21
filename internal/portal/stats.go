package portal

import (
	"net/http"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// statsRange parses ?range= and returns (bucketMillis, fromMillis, ok).
// 24h buckets by hour, 7d and 30d by day.
func statsRange(raw string) (int64, int64, bool) {
	switch strings.TrimSpace(raw) {
	case "", "24h":
		return 3600_000, 24 * 3600_000, true
	case "7d":
		return 24 * 3600_000, 7 * 24 * 3600_000, true
	case "30d":
		return 24 * 3600_000, 30 * 24 * 3600_000, true
	default:
		return 0, 0, false
	}
}

// handleMyStats returns the per-user dashboard aggregates: time buckets plus
// totals per key and per model, straight from usage_records (indexed by
// user_id, created_at). Requests are counted from request_logs rows because
// usage_records only exist per model execution.
func (s *Server) handleMyStats(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	bucketMillis, spanMillis, okRange := statsRange(r.URL.Query().Get("range"))
	if !okRange {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "range must be 24h, 7d or 30d"})
		return
	}
	now := store.Now()
	from := now - spanMillis

	// Buckets from usage_records: cost and tokens.
	rows, errQuery := s.db.SQL().Query(`
		SELECT (created_at - ?) / ? AS bucket,
			SUM(cost), SUM(input_tokens + output_tokens),
			SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END),
			COUNT(*)
		FROM usage_records
		WHERE user_id = ? AND created_at >= ?
		GROUP BY bucket ORDER BY bucket`,
		from, bucketMillis, sess.UserID, from)
	if errQuery != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
		return
	}
	defer rows.Close()
	type bucketRow struct {
		Bucket     int64 `json:"bucket"`
		StartsAt   int64 `json:"starts_at"`
		Cost       int64 `json:"cost"`
		Tokens     int64 `json:"tokens"`
		Failed     int64 `json:"failed"`
		Executions int64 `json:"executions"`
	}
	buckets := []bucketRow{}
	for rows.Next() {
		var b bucketRow
		if errScan := rows.Scan(&b.Bucket, &b.Cost, &b.Tokens, &b.Failed, &b.Executions); errScan != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
			return
		}
		b.StartsAt = from + b.Bucket*bucketMillis
		buckets = append(buckets, b)
	}

	// Totals per key and per model.
	keyRows, errKeys := s.db.SQL().Query(`
		SELECT COALESCE(l.key_id,''), COUNT(*), COALESCE(SUM(l.cost),0),
			COALESCE(SUM(l.input_tokens + l.output_tokens),0),
			SUM(CASE WHEN l.outcome = 'error' THEN 1 ELSE 0 END)
		FROM request_logs l
		JOIN keys k ON k.id = l.key_id AND k.user_id = ?
		WHERE l.created_at >= ? GROUP BY l.key_id ORDER BY COUNT(*) DESC`,
		sess.UserID, from)
	if errKeys != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errKeys.Error()})
		return
	}
	defer keyRows.Close()
	type totalRow struct {
		Ref      string `json:"ref"`
		Requests int64  `json:"requests"`
		Cost     int64  `json:"cost"`
		Tokens   int64  `json:"tokens"`
		Errors   int64  `json:"errors"`
	}
	perKey := []totalRow{}
	for keyRows.Next() {
		var t totalRow
		if errScan := keyRows.Scan(&t.Ref, &t.Requests, &t.Cost, &t.Tokens, &t.Errors); errScan != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
			return
		}
		perKey = append(perKey, t)
	}

	modelRows, errModels := s.db.SQL().Query(`
		SELECT COALESCE(model,''), COUNT(*), COALESCE(SUM(cost),0),
			COALESCE(SUM(input_tokens + output_tokens),0),
			SUM(CASE WHEN status = 'failed' THEN 1 ELSE 0 END)
		FROM usage_records
		WHERE user_id = ? AND created_at >= ?
		GROUP BY model ORDER BY COUNT(*) DESC`,
		sess.UserID, from)
	if errModels != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errModels.Error()})
		return
	}
	defer modelRows.Close()
	perModel := []totalRow{}
	for modelRows.Next() {
		var t totalRow
		if errScan := modelRows.Scan(&t.Ref, &t.Requests, &t.Cost, &t.Tokens, &t.Errors); errScan != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
			return
		}
		perModel = append(perModel, t)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range": r.URL.Query().Get("range"), "from": from, "to": now,
		"bucket_millis": bucketMillis, "buckets": buckets,
		"per_key": perKey, "per_model": perModel,
	})
}
