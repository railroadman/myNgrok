package tunnels

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/myngrok/backend/internal/auth"
)

func TestHTTPHandlerRejectsUnauthenticatedRequests(t *testing.T) {
	handler := NewHTTPHandler(nil, auth.NewService(nil, "access", "refresh", 0, 0), nil)
	for _, header := range []string{"", "Bearer ", "Bearer not.a.jwt"} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/tunnels", nil)
		if header != "" {
			request.Header.Set("Authorization", header)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized || !strings.Contains(response.Body.String(), "UNAUTHORIZED") {
			t.Fatalf("header %q: status=%d body=%s", header, response.Code, response.Body.String())
		}
		if response.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("content-type=%q", response.Header().Get("Content-Type"))
		}
	}
}

func TestHTTPHandlerRejectsUnauthenticatedStatsAndThresholdRequests(t *testing.T) {
	handler := NewHTTPHandler(nil, auth.NewService(nil, "access", "refresh", 0, 0), nil)
	for _, request := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/v1/tunnels/tun_1/stats", nil),
		httptest.NewRequest(http.MethodPatch, "/api/v1/tunnels/tun_1", strings.NewReader(`{"activeThresholdBytes":1}`)),
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: status=%d", request.Method, request.URL.Path, response.Code)
		}
	}
}
