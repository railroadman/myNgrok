package tunnels

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestClientIPUsesRemoteAddrAndIgnoresForwardedHeaders(t *testing.T) {
	for _, tc := range []struct{ remote, want string }{
		{"203.0.113.7:4321", "203.0.113.7"},
		{"[2001:db8::1]:4321", "2001:db8::1"},
		{"no-port", "no-port"},
		{"", "unknown"},
	} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = tc.remote
		request.Header.Set("X-Forwarded-For", "198.51.100.9")
		if got := requestClientIP(request); got != tc.want {
			t.Fatalf("remote %q: got %q want %q", tc.remote, got, tc.want)
		}
	}
}
