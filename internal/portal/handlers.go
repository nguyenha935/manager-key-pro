package portal

import (
	"encoding/json"
	"net/http"

	"github.com/nguyenha935/manager-key-pro/internal/keyview"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// --- Authenticated handlers ---

// handleMyKeys is T2's key list. Each entry is the SAME keyview.Key the public
// check and the per-key dashboard render, so a key's state and its plan meters
// read identically wherever the user is looking. The two sides used to build their
// own view structs and disagreed about the same key.
func (s *Server) handleMyKeys(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	keys, errList := s.db.Keys().ListByUser(sess.UserID, 100)
	if errList != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errList.Error()})
		return
	}
	now := store.Now()
	out := make([]keyview.Key, 0, len(keys))
	for _, k := range keys {
		view, errView := keyview.Build(s.db, k, now)
		if errView != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errView.Error()})
			return
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": out})
}

func (s *Server) handleMyWallet(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	u, err := s.db.Users().ByID(sess.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Fetch recent ledger entries.
	rows, errQuery := s.db.SQL().Query(`
		SELECT id, delta, reason, COALESCE(channel,''), balance_after, created_at
		FROM credit_ledger WHERE user_id = ? ORDER BY created_at DESC LIMIT 50`, sess.UserID)
	if errQuery != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errQuery.Error()})
		return
	}
	defer rows.Close()
	type entry struct {
		ID           int64  `json:"id"`
		Delta        int64  `json:"delta"`
		Reason       string `json:"reason"`
		Channel      string `json:"channel"`
		BalanceAfter int64  `json:"balance_after"`
		CreatedAt    int64  `json:"created_at"`
	}
	var ledger []entry
	for rows.Next() {
		var e entry
		if errScan := rows.Scan(&e.ID, &e.Delta, &e.Reason, &e.Channel, &e.BalanceAfter, &e.CreatedAt); errScan != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errScan.Error()})
			return
		}
		ledger = append(ledger, e)
	}
	if ledger == nil {
		ledger = []entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"balance":      u.Balance,
		"wallet_mode":  u.WalletMode,
		"credit_limit": u.CreditLimit,
		"ledger":       ledger,
	})
}

func (s *Server) handleMyReferrals(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	u, err := s.db.Users().ByID(sess.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Count downline.
	var downlineCount int
	_ = s.db.SQL().QueryRow(`SELECT COUNT(1) FROM users WHERE referred_by = ?`, sess.UserID).Scan(&downlineCount)
	// Total earnings.
	var totalEarned int64
	_ = s.db.SQL().QueryRow(`SELECT COALESCE(SUM(reward),0) FROM referral_earnings WHERE user_id = ?`, sess.UserID).Scan(&totalEarned)

	// Through BaseURL(), not the field: a quick tunnel rewrites the public address
	// after start, and reading the field directly races that write.
	link := s.BaseURL() + "/?ref=" + u.ReferralCode
	writeJSON(w, http.StatusOK, map[string]any{
		"referral_code":  u.ReferralCode,
		"referral_link":  link,
		"downline_count": downlineCount,
		"total_earned":   totalEarned,
	})
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func readJSON(r *http.Request, dest any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(dest)
}
