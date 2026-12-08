package tunnels

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/myngrok/backend/internal/auth"
)

func TestHTTPHandlerRejectsUnauthenticatedRequests(t *testing.T) {
	handler := NewHTTPHandler(nil, auth.NewService(nil, "access", "refresh", 0, 0))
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
