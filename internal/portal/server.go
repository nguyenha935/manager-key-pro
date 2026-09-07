// Package portal runs the user-facing HTTP listener. It is separate from the
// CPA management routes because users POST (register, login, buy packages) and
// CPA management routes require the management key.
package portal

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/brand"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"golang.org/x/crypto/argon2"
)

//go:embed web_index.html
var portalUIHTML string

// Config bundles the portal runtime settings.
type Config struct {
	Listen string // e.g. "127.0.0.1:8788"
	// Path is the prefix the page and its API both answer under, e.g. "/user".
	// Every route is registered twice, bare and prefixed, so a single
	// reverse-proxy rule for ^/user carries the page AND its calls here.
	Path             string
	BaseURL          string // e.g. "https://api.nguyenthanhha.com"
	TelegramBotToken string
	RegistrationOpen bool
	RequireApproval  bool
	MinPasswordLen   int
	LoginLockAfter   int
	SessionTTLDays   int
	SecretKey        []byte // AES-256 key for reveal; shared with plugin
	WebhookSecret    string // shared secret for POST /webhook/recharge
}

// Server owns the listener, DB handle, and in-memory session map.
type Server struct {
	db       *store.DB
	cfg      Config
	srv      *http.Server
	mu       sync.RWMutex
	sessions map[string]*session
}

type session struct {
	TokenHash string
	UserID    string
	ExpiresAt time.Time
}

// New creates the portal server.
func New(db *store.DB, cfg Config) *Server {
	if cfg.Listen == "" {
		// All interfaces, not loopback. A plugin installed on a server and left at
		// its defaults must be reachable at http://<ip>:8788/user — binding to
		// 127.0.0.1 meant a fresh install had no working user page at all, and
		// getting one required editing config before anything worked.
		cfg.Listen = ":8788"
	}
	if cfg.MinPasswordLen <= 0 {
		cfg.MinPasswordLen = 8
	}
	if cfg.LoginLockAfter <= 0 {
		cfg.LoginLockAfter = 5
	}
	if cfg.SessionTTLDays <= 0 {
		cfg.SessionTTLDays = 14
	}
	cfg.Path = NormalizeMountPath(cfg.Path)
	return &Server{
		db:       db,
		cfg:      cfg,
		sessions: make(map[string]*session),
	}
}

// NormalizeMountPath reduces a configured prefix to "" or "/x" with no trailing
// slash, so route patterns can concatenate it without doubling separators. "/"
// means the site root, which is the same as no prefix at all.
func NormalizeMountPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || trimmed == "/" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	return strings.TrimRight(trimmed, "/")
}

// MountPath is the prefix this server answers under, "" when it serves the root.
func (s *Server) MountPath() string { return s.cfg.Path }

// Start begins listening. Non-blocking; errors are logged, not returned.
func (s *Server) Start() {
	mux := http.NewServeMux()
	// route registers one handler at both spellings of its path. Behind a proxy
	// rule for ^/user the browser's GET /me/keys arrives as /user/me/keys; on a
	// bare install it arrives as /me/keys. Both must reach the same handler, or
	// the page loads and every call it makes 404s.
	route := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, handler)
		if s.cfg.Path == "" {
			return
		}
		method, path, found := strings.Cut(pattern, " ")
		if !found {
			return
		}
		mux.HandleFunc(method+" "+s.cfg.Path+path, handler)
	}
	route("POST /auth/register", s.handleRegister)
	route("POST /auth/login", s.handleLogin)
	route("POST /auth/logout", s.handleLogout)
	route("POST /auth/telegram", s.handleTelegramLogin)
	route("GET /me", s.handleMe)
	route("GET /me/keys", s.handleMyKeys)
	route("POST /me/keys/update", s.handleMyKeyUpdate)
	route("GET /me/wallet", s.handleMyWallet)
	route("GET /me/usage", s.handleMyUsage)
	route("GET /me/stats", s.handleMyStats)
	route("GET /me/keys/logs", s.handleMyKeyLogs)
	route("GET /me/keys/logs/detail", s.handleMyKeyLogDetail)
	// T3: one owned key in full, its plan ordering, and T2's log across all keys.
	route("GET /me/keys/detail", s.handleMyKeyDetail)
	// Owner reveal: the page puts a working Copy button next to the key. Audited
	// server-side like the admin endpoint; scoped to the session's own keys.
	route("POST /me/keys/reveal", s.handleMyKeyReveal)
	route("GET /me/logs", s.handleMyLogs)
	route("POST /me/keys/packages/priority", s.handleMyPackagePriority)
	route("POST /me/keys/packages/remove", s.handleMyKeyPackageRemove)
	route("GET /me/referrals", s.handleMyReferrals)
	route("POST /me/link-telegram", s.handleLinkTelegram)
	route("POST /me/set-password", s.handleSetPassword)
	route("GET /me/sessions", s.handleMySessions)
	route("POST /me/logout-others", s.handleLogoutOthers)
	route("GET /me/packages", s.handlePublicPackages)
	route("POST /me/orders", s.handleBuyPackage)
	route("GET /me/orders", s.handleMyOrders)
	route("POST /webhook/recharge", s.handleWebhookRecharge)
	// The logo. Registered through route() like the API calls so it resolves under
	// the path prefix as well, and more specific than the "GET /" below so the mux
	// does not answer it with the page HTML.
	route("GET /brand/{file}", s.handleBrandAsset)
	// The page and every tier of it live at one path. "/" keeps working for
	// installs whose reverse proxy sends the site root here.
	mux.HandleFunc("GET /", s.handleIndex)
	if s.cfg.Path != "" {
		mux.HandleFunc("GET "+s.cfg.Path, s.handleIndex)
		mux.HandleFunc("GET "+s.cfg.Path+"/", s.handleIndex)
	}
	// T1: no session, the presented key is the proof.
	route("GET /v1/key/check", s.handleKeyCheck)
	route("GET /v1/key/logs", s.handleKeyLogs)
	route("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok","service":"manager-key-pro-portal"}`))
	})

	s.srv = &http.Server{
		Addr:         s.cfg.Listen,
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		log.Printf("[mkp-portal] listening on %s", s.cfg.Listen)
		if err := s.srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("[mkp-portal] listener error: %v", err)
		}
	}()
}

// SetBaseURL updates the public address after start. A quick tunnel only learns
// its URL a second or two after the listener is already serving, and referral
// links are built from this value.
func (s *Server) SetBaseURL(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.BaseURL = url
}

// BaseURL is the public address as currently known.
func (s *Server) BaseURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.BaseURL
}

// Stop shuts down the listener gracefully.
func (s *Server) Stop() {
	if s.srv != nil {
		s.srv.Close()
	}
}

// --- Auth handlers ---

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.RegistrationOpen {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "registration_closed"})
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	// store.Create cũng kiểm tên (đó là chốt duy nhất mọi đường tạo user đi qua),
	// nhưng lỗi từ đó rơi vào nhánh 500 phía dưới. Kiểm lại ở đây để tên sai là
	// 400 — lỗi của người gửi, không phải lỗi của máy.
	if errName := store.ValidateUsername(in.Username); errName != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": errName.Error()})
		return
	}
	if len(in.Password) < s.cfg.MinPasswordLen {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "password too short"})
		return
	}
	// Hash password with argon2id.
	hash := hashPassword(in.Password)
	u, err := s.db.Users().Create(in.Username, hash, "", "user")
	if err != nil {
		if err == store.ErrDuplicate {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "username taken"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if s.cfg.RequireApproval {
		// Set status to pending.
		s.db.Users().SetStatus(u.ID, "pending")
		writeJSON(w, http.StatusCreated, map[string]any{
			"id": u.ID, "username": u.Username, "status": "pending",
			"message": "Account created. Waiting for admin approval.",
		})
		return
	}
	// Auto-approve: create session.
	token := s.createSessionFrom(u.ID, clientIP(r), r.UserAgent())
	s.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": u.ID, "username": u.Username, "status": u.Status,
		"referral_code": u.ReferralCode, "session_token": token,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	u, err := s.db.Users().ByUsername(in.Username)
	if err != nil {
		if store.IsNotFound(err) {
			// Do not reveal whether username exists.
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Check lockout.
	if u.LockedUntil > 0 && store.Now() < u.LockedUntil {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "account locked"})
		return
	}
	// Check password.
	if !verifyPassword(u.PasswordHash, in.Password) {
		// Record failed login.
		lockedUntil, _ := s.db.Users().RecordFailedLogin(u.ID, s.cfg.LoginLockAfter, 15*60*1000)
		if lockedUntil > 0 {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "account locked"})
			return
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}
	if u.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "account not active", "status": u.Status})
		return
	}
	s.db.Users().RecordLogin(u.ID)
	token := s.createSessionFrom(u.ID, clientIP(r), r.UserAgent())
	s.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"id": u.ID, "username": u.Username, "role": u.Role,
		"referral_code": u.ReferralCode, "session_token": token,
	})
}

// setSessionCookie mirrors the session token into an HttpOnly cookie.
//
// extractToken has always accepted a cookie, but nothing ever set one, so the page
// had to keep the token in localStorage — reachable by any script that gets onto
// the page. HttpOnly puts it out of reach, and it also means a reload or a shared
// /user link arrives already logged in.
//
// The token is still returned in the body: a script calling the API directly cannot
// read the cookie and needs the Bearer form.
//
// Secure is set only when the request actually arrived over HTTPS. Setting it
// unconditionally would silently drop the cookie for a fresh install reached at
// http://<ip>:8788, which is exactly the case that has to work out of the box.
func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     "mkp_session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   s.cfg.SessionTTLDays * 24 * 3600,
	})
}

// clearSessionCookie expires the cookie on logout. Without it a logged-out browser
// keeps presenting a token the server has already forgotten, and every request
// looks like a session that expired rather than one that ended.
func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     "mkp_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   requestIsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// requestIsHTTPS reports whether the browser's connection was encrypted. The
// portal sits behind cloudflared in the deployed setup, so the TLS ends at the
// proxy and r.TLS is nil for a request that WAS https — X-Forwarded-Proto is the
// only evidence left.
func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSessionCookie(w, r)
	token := extractToken(r)
	if token != "" {
		sum := sha256.Sum256([]byte(token))
		tokenHash := hex.EncodeToString(sum[:])
		s.mu.Lock()
		delete(s.sessions, tokenHash)
		s.mu.Unlock()
		_ = s.db.Sessions().Delete(tokenHash)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged out"})
}

// --- Session management ---

// createSession mints a login token. The session is persisted to the DB (so
// it survives a restart) and cached in memory; r.RemoteAddr/r.UserAgent are
// captured by the callers that have the request.
func (s *Server) createSession(userID string) string {
	return s.createSessionFrom(userID, "", "")
}

func (s *Server) createSessionFrom(userID, ip, userAgent string) string {
	// Generate 32 random bytes for the token.
	buf := make([]byte, 32)
	rand.Read(buf)
	token := hex.EncodeToString(buf)
	sum := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(sum[:])

	expires := time.Now().Add(time.Duration(s.cfg.SessionTTLDays) * 24 * time.Hour)
	s.mu.Lock()
	s.sessions[tokenHash] = &session{
		TokenHash: tokenHash,
		UserID:    userID,
		ExpiresAt: expires,
	}
	s.mu.Unlock()
	if errPersist := s.db.Sessions().CreateSession(store.Session{
		TokenHash: tokenHash, UserID: userID, IP: ip, UserAgent: userAgent,
		CreatedAt: store.Now(), ExpiresAt: expires.UnixMilli(),
	}); errPersist != nil {
		// A failed persist downgrades to the old in-memory-only behaviour
		// rather than failing the login.
		log.Printf("[mkp-portal] persist session: %v", errPersist)
	}
	return token
}

func (s *Server) getSession(r *http.Request) (*session, bool) {
	token := extractToken(r)
	if token == "" {
		return nil, false
	}
	sum := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(sum[:])
	s.mu.RLock()
	sess, ok := s.sessions[tokenHash]
	s.mu.RUnlock()
	if !ok {
		// Cache miss: the session may predate this process (persisted login).
		persisted, errLoad := s.db.Sessions().ByToken(tokenHash)
		if errLoad != nil || persisted == nil {
			return nil, false
		}
		sess = &session{
			TokenHash: persisted.TokenHash,
			UserID:    persisted.UserID,
			ExpiresAt: time.UnixMilli(persisted.ExpiresAt),
		}
		s.mu.Lock()
		s.sessions[tokenHash] = sess
		s.mu.Unlock()
	}
	if time.Now().After(sess.ExpiresAt) {
		s.mu.Lock()
		delete(s.sessions, tokenHash)
		s.mu.Unlock()
		_ = s.db.Sessions().Delete(tokenHash)
		return nil, false
	}
	return sess, true
}

func extractToken(r *http.Request) string {
	// Try Authorization: Bearer <token>
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimPrefix(auth, "Bearer ")
	}
	// Try cookie.
	cookie, err := r.Cookie("mkp_session")
	if err == nil {
		return cookie.Value
	}
	return ""
}

// --- Password hashing with argon2id ---

func hashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	hash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=4$%s$%s",
		hex.EncodeToString(salt), hex.EncodeToString(hash))
}

func verifyPassword(stored, password string) bool {
	if stored == "" {
		return false
	}
	// Parse stored hash: $argon2id$v=19$m=65536,t=3,p=4$<salt>$<hash>
	parts := strings.Split(stored, "$")
	if len(parts) != 6 {
		return false
	}
	saltHex := parts[4]
	expectedHashHex := parts[5]
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return false
	}
	expectedHash, err := hex.DecodeString(expectedHashHex)
	if err != nil {
		return false
	}
	actualHash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
	if len(actualHash) != len(expectedHash) {
		return false
	}
	for i := range actualHash {
		if actualHash[i] != expectedHash[i] {
			return false
		}
	}
	return true
}

// clientIP prefers X-Forwarded-For (portal sits behind a reverse proxy).
func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if i := strings.Index(fwd, ","); i > 0 {
			return strings.TrimSpace(fwd[:i])
		}
		return strings.TrimSpace(fwd)
	}
	if i := strings.LastIndex(r.RemoteAddr, ":"); i > 0 {
		return r.RemoteAddr[:i]
	}
	return r.RemoteAddr
}

// handleBrandAsset serves the Manager Key Pro logo to the portal page.
//
// Both web surfaces read from internal/brand, so the portal and the admin UI
// cannot end up showing different artwork.
func (s *Server) handleBrandAsset(w http.ResponseWriter, r *http.Request) {
	data, contentType, ok := brand.Asset(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	// The artwork is immutable and named for the variant it carries, so it may be
	// cached; without this the page re-fetches the mark on every navigation.
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(data)
}
