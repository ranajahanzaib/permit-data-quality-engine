package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	sessionCookieName = "permitsignal_session"
	sessionDuration   = 8 * time.Hour
	passwordRounds    = 210_000
)

type role string

const (
	roleAdministrator   role = "administrator"
	roleDataEngineer    role = "data_engineer"
	roleQualityReviewer role = "quality_reviewer"
	roleReadOnlyAnalyst role = "read_only_analyst"
)

type authUser struct {
	Username           string
	Role               role
	Salt, PasswordHash []byte
}
type authPrincipal struct {
	Username  string    `json:"username"`
	Role      role      `json:"role"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}
type loginThrottle struct {
	StartedAt time.Time
	Failures  int
}
type principalContextKey struct{}

func loadAuthUsers() (map[string]authUser, error) {
	definitions := []struct {
		username string
		role     role
		env      string
	}{
		{"admin", roleAdministrator, "PERMITSIGNAL_ADMIN_PASSWORD"},
		{"data-engineer", roleDataEngineer, "PERMITSIGNAL_DATA_ENGINEER_PASSWORD"},
		{"quality-reviewer", roleQualityReviewer, "PERMITSIGNAL_QUALITY_REVIEWER_PASSWORD"},
		{"analyst", roleReadOnlyAnalyst, "PERMITSIGNAL_ANALYST_PASSWORD"},
	}
	users := make(map[string]authUser, len(definitions))
	for _, definition := range definitions {
		password := os.Getenv(definition.env)
		if len(password) < 12 {
			return nil, fmt.Errorf("%s must contain at least 12 characters", definition.env)
		}
		salt := make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
		users[definition.username] = authUser{Username: definition.username, Role: definition.role, Salt: salt, PasswordHash: derivePassword(password, salt, passwordRounds)}
	}
	return users, nil
}

func derivePassword(password string, salt []byte, rounds int) []byte {
	// PBKDF2-HMAC-SHA256, one 32-byte output block.
	mac := hmac.New(sha256.New, []byte(password))
	mac.Write(salt)
	mac.Write([]byte{0, 0, 0, 1})
	u := mac.Sum(nil)
	result := append([]byte(nil), u...)
	for i := 1; i < rounds; i++ {
		mac.Reset()
		mac.Write(u)
		u = mac.Sum(nil)
		for j := range result {
			result[j] ^= u[j]
		}
	}
	return result
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	address := clientAddress(r)
	if !s.allowLoginAttempt(address) {
		writeError(w, 429, "too many login attempts")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request loginRequest
	if err := decoder.Decode(&request); err != nil || len(request.Username) > 80 || len(request.Password) > 1024 {
		writeError(w, 400, "invalid login request")
		return
	}
	user, exists := s.users[request.Username]
	if !exists {
		user = s.dummyUser
	}
	derived := derivePassword(request.Password, user.Salt, passwordRounds)
	if subtle.ConstantTimeCompare(derived, user.PasswordHash) != 1 || !exists {
		writeError(w, 401, "invalid username or password")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		writeError(w, 500, "session could not be created")
		return
	}
	tokenText := hex.EncodeToString(token)
	digest := sha256.Sum256([]byte(tokenText))
	expires := time.Now().UTC().Add(sessionDuration)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "authentication unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM auth_sessions WHERE expires_at<=now()`); err != nil {
		writeError(w, 503, "authentication unavailable")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO auth_sessions(token_sha256,username,role,expires_at) VALUES($1,$2,$3,$4)`, hex.EncodeToString(digest[:]), user.Username, string(user.Role), expires); err != nil {
		writeError(w, 503, "authentication unavailable")
		return
	}
	details, _ := json.Marshal(map[string]any{"role": user.Role})
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'auth.login','user',$1,$2)`, user.Username, details); err != nil {
		writeError(w, 503, "authentication unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "authentication unavailable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: tokenText, Path: "/", Expires: expires, MaxAge: int(sessionDuration.Seconds()), HttpOnly: true, Secure: s.secureCookie, SameSite: http.SameSiteStrictMode})
	s.resetLoginAttempts(address)
	writeJSON(w, 200, authPrincipal{Username: user.Username, Role: user.Role, ExpiresAt: expires})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		digest := sha256.Sum256([]byte(cookie.Value))
		_, _ = s.db.Exec(r.Context(), `WITH revoked AS (DELETE FROM auth_sessions WHERE token_sha256=$1 RETURNING username) INSERT INTO audit_events(actor,action,target_type,target_id,details) SELECT username,'auth.logout','user',username,'{}'::jsonb FROM revoked`, hex.EncodeToString(digest[:]))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(1, 0), HttpOnly: true, Secure: s.secureCookie, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	principal, ok := r.Context().Value(principalContextKey{}).(authPrincipal)
	if !ok {
		writeError(w, 401, "authentication required")
		return
	}
	writeJSON(w, 200, principal)
}

func (s *server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/auth/login" && r.Header.Get("Origin") != "" && !s.validMutationOrigin(r) {
			writeError(w, 403, "request origin is not allowed")
			return
		}
		if publicAuthPath(r) {
			next.ServeHTTP(w, r)
			return
		}
		principal, err := s.authenticate(r)
		if err != nil {
			writeError(w, 401, "authentication required")
			return
		}
		if isMutation(r) && !s.validMutationOrigin(r) {
			writeError(w, 403, "request origin is not allowed")
			return
		}
		if !roleMayAccess(principal.Role, r.Method, r.URL.Path) {
			writeError(w, 403, "role is not authorized for this operation")
			return
		}
		ctx := context.WithValue(r.Context(), principalContextKey{}, principal)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *server) authenticate(r *http.Request) (authPrincipal, error) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || len(cookie.Value) != 64 {
		return authPrincipal{}, errors.New("missing session")
	}
	digest := sha256.Sum256([]byte(cookie.Value))
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	var principal authPrincipal
	err = s.db.QueryRow(ctx, `SELECT username,role,expires_at FROM auth_sessions WHERE token_sha256=$1 AND expires_at>now()`, hex.EncodeToString(digest[:])).Scan(&principal.Username, &principal.Role, &principal.ExpiresAt)
	return principal, err
}

func publicAuthPath(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == "/healthz" || r.URL.Path == "/readyz" || r.URL.Path == "/metrics") ||
		r.Method == http.MethodPost && (r.URL.Path == "/v1/auth/login" || r.URL.Path == "/v1/auth/logout")
}

func roleMayAccess(userRole role, method, path string) bool {
	if method == http.MethodGet || method == http.MethodHead {
		return true
	}
	if method == http.MethodPost && path == "/v1/quality/preview" {
		return true
	}
	if userRole == roleAdministrator {
		return true
	}
	if method == http.MethodPatch && strings.HasPrefix(path, "/v1/incidents/") {
		return userRole == roleQualityReviewer
	}
	if method == http.MethodPost && strings.HasPrefix(path, "/v1/schema-reviews/") && strings.HasSuffix(path, "/approve") {
		return userRole == roleDataEngineer || userRole == roleQualityReviewer
	}
	if method == http.MethodPost && (strings.HasPrefix(path, "/v1/duplicates/") && strings.HasSuffix(path, "/merge") || strings.HasPrefix(path, "/v1/merges/") && strings.HasSuffix(path, "/reverse")) {
		return userRole == roleQualityReviewer
	}
	if method == http.MethodPatch && strings.HasPrefix(path, "/v1/duplicates/") {
		return userRole == roleQualityReviewer
	}
	if userRole != roleDataEngineer {
		return false
	}
	return method == http.MethodPost && (path == "/v1/sources" || path == "/v1/reports" || path == "/v1/duplicates/discover" || strings.HasPrefix(path, "/v1/sources/") && strings.HasSuffix(path, "/sync") || strings.HasPrefix(path, "/v1/jobs/") && (strings.HasSuffix(path, "/cancel") || strings.HasSuffix(path, "/retry")) || strings.HasPrefix(path, "/v1/runs/") && strings.HasSuffix(path, "/replay")) ||
		method == http.MethodPatch && strings.HasPrefix(path, "/v1/sources/") && !strings.HasSuffix(path, "/schedule") ||
		method == http.MethodPut && strings.HasPrefix(path, "/v1/sources/") && strings.HasSuffix(path, "/schedule")
}

func isMutation(r *http.Request) bool {
	return r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch || r.Method == http.MethodDelete
}

func (s *server) validMutationOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	for _, allowed := range s.allowedOrigins {
		if origin == allowed {
			return true
		}
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Scheme != "http" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (host != "localhost" && net.ParseIP(host) == nil) || port == "" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsLoopback() {
		return false
	}
	var portNumber int
	if _, err := fmt.Sscanf(port, "%d", &portNumber); err != nil {
		return false
	}
	return portNumber >= 3000 && portNumber <= 3200
}

func (s *server) allowLoginAttempt(address string) bool {
	now := time.Now()
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if len(s.loginAttempts) > 10000 {
		for key, value := range s.loginAttempts {
			if now.Sub(value.StartedAt) > 15*time.Minute {
				delete(s.loginAttempts, key)
			}
		}
	}
	value := s.loginAttempts[address]
	if now.Sub(value.StartedAt) > 15*time.Minute {
		value = loginThrottle{StartedAt: now}
	}
	if value.Failures >= 10 {
		s.loginAttempts[address] = value
		return false
	}
	value.Failures++
	s.loginAttempts[address] = value
	return true
}
func (s *server) resetLoginAttempts(address string) {
	s.loginMu.Lock()
	delete(s.loginAttempts, address)
	s.loginMu.Unlock()
}
func clientAddress(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}
func parseAllowedOrigins(raw string) []string {
	allowed := []string{}
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			allowed = append(allowed, item)
		}
	}
	return allowed
}
func makeDummyAuthUser() authUser {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	return authUser{Username: "invalid", Role: roleReadOnlyAnalyst, Salt: salt, PasswordHash: derivePassword("fixed-dummy-secret", salt, passwordRounds)}
}
func principalFromRequest(r *http.Request) authPrincipal {
	principal, _ := r.Context().Value(principalContextKey{}).(authPrincipal)
	return principal
}
