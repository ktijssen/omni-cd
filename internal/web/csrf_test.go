package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"omni-cd/internal/state"
)

// Red-team findings: login CSRF (cross-site POST /login was processed) and
// logout CSRF (GET /logout logged the user out).
func TestCrossOriginProtection(t *testing.T) {
	s := &Server{appState: state.New(10, "", false, nil)}
	mux := http.NewServeMux()
	mux.HandleFunc("/login", s.handleLogin)
	mux.HandleFunc("/logout", s.handleLogout)
	h := securityHeadersMiddleware(crossOriginProtection().Handler(mux))

	tests := []struct {
		name    string
		method  string
		path    string
		headers map[string]string
		want    int
	}{
		{"cross-site login (Sec-Fetch-Site)", "POST", "/login", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, http.StatusForbidden},
		{"cross-site login (Origin only)", "POST", "/login", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"null origin login", "POST", "/login", map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"same-origin login", "POST", "/login", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://omni-cd.example"}, http.StatusUnauthorized},
		{"same-origin login, old browser", "POST", "/login", map[string]string{"Origin": "http://omni-cd.example"}, http.StatusUnauthorized},
		{"non-browser login (no headers)", "POST", "/login", nil, http.StatusUnauthorized},
		{"cross-site logout", "POST", "/logout", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"logout via GET", "GET", "/logout", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusMethodNotAllowed},
		{"same-origin logout", "POST", "/logout", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusSeeOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, "http://omni-cd.example"+tt.path, strings.NewReader("username=nobody&password=wrong"))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tt.want {
				t.Errorf("%s %s = %d, want %d (%s)", tt.method, tt.path, w.Code, tt.want, strings.TrimSpace(w.Body.String()))
			}
		})
	}
}

func TestCacheControl(t *testing.T) {
	h := securityHeadersMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for path, want := range map[string]string{
		"/api/login-config":      "no-store",
		"/login":                 "no-store",
		"/api/state":             "no-store",
		"/assets/index-Sa_Go.js": "",
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if got := w.Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control = %q, want %q", path, got, want)
		}
	}
}
