package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"omni-cd/internal/state"
)

func mustPrefixes(t *testing.T, cidrs ...string) []netip.Prefix {
	t.Helper()
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		out[i] = netip.MustParsePrefix(c)
	}
	return out
}

func TestClientIP(t *testing.T) {
	proxies := mustPrefixes(t, "10.0.0.0/8", "172.16.0.0/12")
	tests := []struct {
		name    string
		remote  string
		xff     []string // one entry per header
		trusted []netip.Prefix
		want    string
	}{
		{name: "no trusted proxies ignores XFF", remote: "172.18.0.1:1234", xff: []string{"203.0.113.7"}, want: "172.18.0.1"},
		{name: "loopback is not trusted by default", remote: "127.0.0.1:1234", xff: []string{"203.0.113.7"}, want: "127.0.0.1"},
		{name: "untrusted peer ignores XFF", remote: "192.168.1.50:1234", xff: []string{"203.0.113.7"}, trusted: proxies, want: "192.168.1.50"},
		{name: "no XFF from trusted proxy", remote: "10.0.0.2:1234", trusted: proxies, want: "10.0.0.2"},
		{name: "single hop behind proxy", remote: "10.0.0.2:1234", xff: []string{"198.51.100.4"}, trusted: proxies, want: "198.51.100.4"},
		// The proxy appends the real client; a value the client sent itself
		// on the left must not be used (red-team finding: leftmost was used).
		{name: "spoofed leftmost entry ignored", remote: "10.0.0.2:1234", xff: []string{"203.0.113.7, 198.51.100.4"}, trusted: proxies, want: "198.51.100.4"},
		{name: "chain of trusted proxies", remote: "10.0.0.2:1234", xff: []string{"203.0.113.7, 198.51.100.4, 172.16.5.5"}, trusted: proxies, want: "198.51.100.4"},
		{name: "several XFF headers", remote: "10.0.0.2:1234", xff: []string{"203.0.113.7", "198.51.100.4"}, trusted: proxies, want: "198.51.100.4"},
		{name: "garbage stops at last trusted hop", remote: "10.0.0.2:1234", xff: []string{"not-an-ip, 172.16.5.5"}, trusted: proxies, want: "172.16.5.5"},
		{name: "all hops trusted", remote: "10.0.0.2:1234", xff: []string{"10.1.1.1"}, trusted: proxies, want: "10.1.1.1"},
		{name: "IPv4-mapped IPv6", remote: "[::ffff:10.0.0.2]:1234", xff: []string{"::ffff:198.51.100.4"}, trusted: proxies, want: "198.51.100.4"},
		{name: "IPv6 proxy", remote: "[fd00::1]:1234", xff: []string{"2001:db8::7"}, trusted: mustPrefixes(t, "fd00::/8"), want: "2001:db8::7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, _ := http.NewRequest("POST", "/login", nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := clientIP(r, tt.trusted); got != tt.want {
				t.Errorf("clientIP = %q, want %q", got, tt.want)
			}
		})
	}
}

// Rotating X-Forwarded-For values must not reset the login lockout when the
// peer is not a trusted proxy (red-team finding: unlimited guesses).
func TestLoginLockout_IgnoresSpoofedXFF(t *testing.T) {
	s := &Server{appState: state.New(10, "", false, nil)}
	codes := make([]int, 0, maxLoginFailures+1)
	for i := 0; i <= maxLoginFailures; i++ {
		r := httptest.NewRequest("POST", "/login", strings.NewReader("username=nobody&password=wrong"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.RemoteAddr = "172.18.0.1:4321"
		r.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i+1))
		w := httptest.NewRecorder()
		s.handleLogin(w, r)
		codes = append(codes, w.Code)
	}
	if last := codes[len(codes)-1]; last != http.StatusTooManyRequests {
		t.Errorf("attempt %d got %d, want 429 (codes %v)", len(codes), last, codes)
	}
}

func TestRoleAtLeast(t *testing.T) {
	tests := []struct {
		role, minRole string
		want          bool
	}{
		{"admin", "admin", true},
		{"admin", "viewer", true},
		{"admin", "none", true},
		{"viewer", "viewer", true},
		{"viewer", "none", true},
		{"viewer", "admin", false},
		{"none", "none", true},
		{"none", "viewer", false},
		{"none", "admin", false},
		// Unknown role maps to 0 (same as "none")
		{"", "none", true},
		{"", "viewer", false},
		{"", "admin", false},
	}
	for _, tt := range tests {
		got := roleAtLeast(tt.role, tt.minRole)
		if got != tt.want {
			t.Errorf("roleAtLeast(%q, %q) = %v, want %v", tt.role, tt.minRole, got, tt.want)
		}
	}
}
