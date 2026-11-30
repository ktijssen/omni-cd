package web

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"omni-cd/internal/auth"
)

const (
	sessionCookieName = "omnicd_session"
	sessionDuration   = 24 * time.Hour
	maxLoginFailures  = 5
	loginLockDuration = 15 * time.Minute
)

// loadSessions reads persisted sessions and populates the in-memory map,
// skipping any that have already expired.
func (s *Server) loadSessions() {
	if s.sessionRepo == nil {
		return
	}
	saved, err := s.sessionRepo.LoadSessions()
	if err != nil {
		slog.Warn("Could not load sessions", "err", err, "component", "Auth")
		return
	}
	loaded := 0
	for token, info := range saved {
		if time.Since(info.LoginTime) < sessionDuration {
			s.sessions.Store(token, info)
			loaded++
		}
	}
	slog.Info("Loaded persisted sessions", "count", loaded, "component", "Auth")
}

// saveSessions persists all active, non-expired sessions so they survive restarts.
func (s *Server) saveSessions() {
	if s.sessionRepo == nil {
		return
	}
	m := make(map[string]sessionInfo)
	s.sessions.Range(func(key, value any) bool {
		info := value.(sessionInfo)
		if time.Since(info.LoginTime) < sessionDuration {
			m[key.(string)] = info
		}
		return true
	})
	if err := s.sessionRepo.SaveSessions(m); err != nil {
		slog.Warn("Could not save sessions", "err", err, "component", "Auth")
	}
}

// loginBucket tracks failed login attempts for one IP address.
type loginBucket struct {
	mu          sync.Mutex
	failures    int
	lockedUntil time.Time
	lastSeen    time.Time
}

// isSecure returns true when the request arrived over TLS or via an
// HTTPS-terminated reverse proxy (X-Forwarded-Proto: https).
func isSecure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// clientIP returns the address used for login and webhook rate limiting.
func (s *Server) clientIP(r *http.Request) string {
	return clientIP(r, s.trustedProxies)
}

// clientIP extracts the client IP. X-Forwarded-For is only used when the
// TCP peer is a trusted proxy, and is then read from the right: each trusted
// proxy appends the address it received the request from, so the first
// untrusted address from the right is the real client. Entries to the left of
// it were sent by the client itself and can be anything, so they are never
// used. Without trusted proxies the header is ignored entirely.
func clientIP(r *http.Request, trusted []netip.Prefix) string {
	remoteHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		remoteHost = r.RemoteAddr
	}
	if !isTrustedProxy(remoteHost, trusted) {
		return remoteHost
	}
	// Several X-Forwarded-For headers count as one comma-separated list.
	var hops []string
	for _, h := range r.Header.Values("X-Forwarded-For") {
		for _, hop := range strings.Split(h, ",") {
			if hop = strings.TrimSpace(hop); hop != "" {
				hops = append(hops, hop)
			}
		}
	}
	client := remoteHost
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(hops[i])
		if err != nil {
			// Garbage in the chain: stop at the last address we could trust.
			return client
		}
		client = addr.Unmap().String()
		if !isTrustedProxy(client, trusted) {
			return client
		}
	}
	return client
}

// isTrustedProxy reports whether addr is inside one of the trusted prefixes.
func isTrustedProxy(addr string, trusted []netip.Prefix) bool {
	if len(trusted) == 0 {
		return false
	}
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	for _, p := range trusted {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// generateToken produces a cryptographically random 32-byte hex session token.
func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// requireAuth wraps a handler and redirects to /login if no valid session is present.
// API calls (paths starting with /api/ or /ws) get a 401 instead of a redirect.
// Auth is skipped entirely when authDisabled is true.
// When no users are configured yet, all requests are redirected to /setup.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.authDisabled {
			next(w, r)
			return
		}
		// No local users configured and OIDC is not active — force first-time setup.
		if s.authStore != nil && s.authStore.IsEmpty() && !s.oidcEnabled() {
			if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/setup", http.StatusFound)
			return
		}
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || !s.validSession(cookie.Value) {
			if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		// OIDC users with "none" role are authenticated but not authorised.
		// Redirect them to /unauthorized for any page, or 403 for API/ws.
		if role := s.sessionRole(r); role == "none" {
			if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			if r.URL.Path != "/unauthorized" {
				http.Redirect(w, r, "/unauthorized", http.StatusFound)
				return
			}
		}
		next(w, r)
	}
}

// sessionInfo holds per-session metadata.
type sessionInfo = auth.Session

// validSession returns true if the token is an active, unexpired session.
func (s *Server) validSession(token string) bool {
	if token == "" {
		return false
	}
	v, ok := s.sessions.Load(token)
	if !ok {
		return false
	}
	if time.Since(v.(sessionInfo).LoginTime) >= sessionDuration {
		s.sessions.Delete(token)
		return false
	}
	return true
}

// sessionUsername returns the display name for the session cookie in r, or empty string.
func (s *Server) sessionUsername(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	v, ok := s.sessions.Load(cookie.Value)
	if !ok {
		return ""
	}
	return v.(sessionInfo).DisplayName
}

// sessionIdentity returns the login identifier for the session cookie in r, or empty string.
func (s *Server) sessionIdentity(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	v, ok := s.sessions.Load(cookie.Value)
	if !ok {
		return ""
	}
	return v.(sessionInfo).Username
}

// sessionRole returns the role for the session in r.
// Local-auth sessions have an empty Role field and are always treated as "admin".
func (s *Server) sessionRole(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	v, ok := s.sessions.Load(cookie.Value)
	if !ok {
		return ""
	}
	info := v.(sessionInfo)
	if info.AuthMethod == "oidc" {
		return info.Role
	}
	return "admin" // local-auth users are always admin
}

// roleAtLeast returns true when role meets or exceeds minRole in the hierarchy.
// Hierarchy (ascending): none < viewer < admin.
func roleAtLeast(role, minRole string) bool {
	levels := map[string]int{"none": 0, "viewer": 1, "admin": 2}
	return levels[role] >= levels[minRole]
}

// requireRole wraps a handler and enforces a minimum role level.
// It calls requireAuth first, so unauthenticated requests are redirected to /login.
// If the session role is below minRole, API requests get 403 and page requests
// are redirected to /unauthorized.
func (s *Server) requireRole(minRole string, next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if s.authDisabled {
			next(w, r)
			return
		}
		role := s.sessionRole(r)
		if !roleAtLeast(role, minRole) {
			if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			http.Redirect(w, r, "/unauthorized", http.StatusFound)
			return
		}
		next(w, r)
	})
}

// loginBucketFor returns the rate-limit bucket for the given IP, creating it if needed.
func (s *Server) loginBucketFor(ip string) *loginBucket {
	v, _ := s.loginBuckets.LoadOrStore(ip, &loginBucket{lastSeen: time.Now()})
	bucket := v.(*loginBucket)
	bucket.mu.Lock()
	bucket.lastSeen = time.Now()
	bucket.mu.Unlock()
	return bucket
}

// webhookBucketFor returns the rate-limit bucket for the given IP used to
// throttle bad-signature webhook attempts. Distinct from loginBuckets so the
// two surfaces have independent lockouts.
func (s *Server) webhookBucketFor(ip string) *loginBucket {
	v, _ := s.webhookBuckets.LoadOrStore(ip, &loginBucket{lastSeen: time.Now()})
	bucket := v.(*loginBucket)
	bucket.mu.Lock()
	bucket.lastSeen = time.Now()
	bucket.mu.Unlock()
	return bucket
}

// recordWebhookFailure increments the failure counter for an IP and, after
// 10 consecutive bad signatures, applies a 15-minute lockout.
func (s *Server) recordWebhookFailure(bucket *loginBucket, ip, reason string) {
	bucket.mu.Lock()
	bucket.failures++
	failures := bucket.failures
	if failures >= 10 {
		bucket.lockedUntil = time.Now().Add(15 * time.Minute)
		bucket.failures = 0
	}
	bucket.mu.Unlock()
	slog.Warn("Webhook auth failure", "component", "Web", "ip", ip, "reason", reason, "failures", failures)
}

// cleanupLoginBuckets periodically removes stale rate-limit buckets to prevent
// unbounded memory growth when many distinct IPs attempt logins or send
// webhook requests.
func (s *Server) cleanupLoginBuckets() {
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		cutoff := time.Now().Add(-30 * time.Minute)
		purge := func(m *sync.Map) {
			m.Range(func(key, value any) bool {
				bucket := value.(*loginBucket)
				bucket.mu.Lock()
				stale := bucket.lastSeen.Before(cutoff)
				bucket.mu.Unlock()
				if stale {
					m.Delete(key)
				}
				return true
			})
		}
		purge(&s.loginBuckets)
		purge(&s.webhookBuckets)
	}
}
