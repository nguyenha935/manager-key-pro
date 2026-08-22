package portal

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keyview"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// The /user page has three tiers and this file is their backend. Every tier
// renders keyview.Key, so the same key looks the same whether a stranger pasted it
// or its owner clicked it in their dashboard — only how MUCH is returned differs:
//
//	T1  anyone holding the key: the key, its plans, its quota lines, its allowed
//	    models, its recent calls. Proof of ownership is the key itself.
//	T2  a logged-in owner: wallet, totals, the log across ALL their keys, and every
//	    key summarised well enough to recognise.
//	T3  one key in full: same view plus that key's own log and its plan ordering.
//
// T1 is world-reachable, so it never carries anything that is not about the key
// that was presented: no user record, no other keys, no account bindings.

// keyByPlaintext resolves a presented key. Accepts Authorization: Bearer, the
// X-Api-Key header, or ?key= — a page can only put it in the query string, and a
// script would rather send a header.
//
// Both "no such key" and a lookup failure answer 401 with the same text, so the
// endpoint cannot be walked to discover which keys exist.
func (s *Server) keyByPlaintext(r *http.Request) (store.Key, bool) {
	plaintext := ""
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		plaintext = strings.TrimSpace(auth[7:])
	}
	if plaintext == "" {
		plaintext = strings.TrimSpace(r.Header.Get("X-Api-Key"))
	}
	if plaintext == "" {
		plaintext = strings.TrimSpace(r.URL.Query().Get("key"))
	}
	if plaintext == "" {
		return store.Key{}, false
	}
	key, errKey := s.db.Keys().ByHash(crypto.HashKey(plaintext))
	if errKey != nil {
		return store.Key{}, false
	}
	return key, true
}

// handleKeyCheck is T1: what the holder of a key can see without an account.
func (s *Server) handleKeyCheck(w http.ResponseWriter, r *http.Request) {
	key, ok := s.keyByPlaintext(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "key không hợp lệ"})
		return
	}
	view, errView := keyview.Build(s.db, key, store.Now())
	if errView != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errView.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": view})
}

// handleKeyLogs is T1's log: the recent calls of the presented key.
//
// Ownership is proved the same way as the check — by holding the key — so this
// needs no session. It returns portalLogView, which has no request bodies, no
// client IP and no raw upstream error text at the type level.
func (s *Server) handleKeyLogs(w http.ResponseWriter, r *http.Request) {
	key, ok := s.keyByPlaintext(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "key không hợp lệ"})
		return
	}
	s.writeKeyLogs(w, r, key)
}

// writeKeyLogs is the shared log page for one key, used by T1 and T3.
func (s *Server) writeKeyLogs(w http.ResponseWriter, r *http.Request, key store.Key) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	to, _ := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)
	logs, total, errList := s.db.RequestLogs().ListPaged(store.ListPagedInput{
		Page: page, PageSize: 25,
		KeyID:      key.ID,
		Outcome:    r.URL.Query().Get("outcome"),
		Model:      r.URL.Query().Get("model"),
		Provider:   r.URL.Query().Get("provider"),
		RequestID:  r.URL.Query().Get("request_id"),
		FromMillis: from, ToMillis: to,
	})
	if errList != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errList.Error()})
		return
	}
	out := make([]portalLogView, 0, len(logs))
	for _, row := range logs {
		out = append(out, toPortalLogView(row.RequestLog))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key_id": key.ID, "key_name": key.Name,
		"logs": out, "total": total, "page": page, "page_size": 25,
	})
}

// handleMyKeyDetail is T3: one owned key in full.
func (s *Server) handleMyKeyDetail(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	key, owned := s.ownedKey(sess.UserID, r.URL.Query().Get("id"))
	if !owned {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "key not found"})
		return
	}
	view, errView := keyview.Build(s.db, *key, store.Now())
	if errView != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errView.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": view})
}

// handleMyLogs is T2's log: every call across all of the user's keys.
//
// ListPaged filters by user_id directly, so this does not fan out over the key
// list — a user with thirty keys still runs one query.
func (s *Server) handleMyLogs(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}
	from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	to, _ := strconv.ParseInt(r.URL.Query().Get("to"), 10, 64)

	// A key_id filter is honoured but must belong to this user, or the endpoint
	// would read another account's log through the shared filter.
	keyID := strings.TrimSpace(r.URL.Query().Get("key_id"))
	if keyID != "" {
		if _, owned := s.ownedKey(sess.UserID, keyID); !owned {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "key not found"})
			return
		}
	}

	logs, total, errList := s.db.RequestLogs().ListPaged(store.ListPagedInput{
		Page: page, PageSize: 25,
		UserID:     sess.UserID,
		KeyID:      keyID,
		Outcome:    r.URL.Query().Get("outcome"),
		Model:      r.URL.Query().Get("model"),
		Provider:   r.URL.Query().Get("provider"),
		RequestID:  r.URL.Query().Get("request_id"),
		FromMillis: from, ToMillis: to,
	})
	if errList != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errList.Error()})
		return
	}
	type row struct {
		portalLogView
		KeyID     string `json:"key_id"`
		KeyMasked string `json:"key_masked"`
	}
	out := make([]row, 0, len(logs))
	for _, entry := range logs {
		out = append(out, row{
			portalLogView: toPortalLogView(entry.RequestLog),
			KeyID:         entry.KeyID, KeyMasked: entry.KeyMasked,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs": out, "total": total, "page": page, "page_size": 25,
	})
}

// handleMyPackagePriority reorders the plans on one owned key.
//
// The whole order arrives in one request, not one request per plan: a drag that
// moves plan 3 to the top changes every position, and applying those one at a time
// would leave the chain in orders the owner never asked for if a later call failed.
func (s *Server) handleMyPackagePriority(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	var in struct {
		KeyID string   `json:"key_id"`
		Order []string `json:"order"` // group ids, most preferred first
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	key, owned := s.ownedKey(sess.UserID, in.KeyID)
	if !owned {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "key not found"})
		return
	}
	if len(in.Order) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "order is required"})
		return
	}

	groups, errGroups := s.db.PackageGroups().ListGroups(key.ID)
	if errGroups != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errGroups.Error()})
		return
	}
	known := make(map[string]bool, len(groups))
	for _, group := range groups {
		known[group.ID] = true
	}
	// Validate the whole list before writing any of it, so a typo in the last id
	// cannot leave the first few plans already moved.
	for _, groupID := range in.Order {
		if !known[groupID] {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "gói " + groupID + " không thuộc key này",
			})
			return
		}
	}

	// Priorities are spaced by 10 so a later single move can be slotted between
	// two plans without renumbering the rest.
	for i, groupID := range in.Order {
		if errSet := s.db.KeyPackages().SetGroupPriority(key.ID, groupID, (i+1)*10); errSet != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
			return
		}
	}
	view, errView := keyview.Build(s.db, *key, store.Now())
	if errView != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errView.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": view})
}
