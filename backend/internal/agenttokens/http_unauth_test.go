package agenttokens

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/myngrok/backend/internal/auth"
)

func TestHTTPHandlerRequiresAuthenticationOnEveryRoute(t *testing.T) {
	handler := NewHTTPHandler(nil, auth.NewService(nil, "access", "refresh", 0, 0), nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/agent-tokens"},
		{http.MethodPost, "/api/v1/agent-tokens"},
		{http.MethodDelete, "/api/v1/agent-tokens/some-id"},
		{http.MethodGet, "/api/v1/agent-tokens/unknown/route"},
	} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"name":"x"}`))
		request.Header.Set("Authorization", "Bearer garbage")
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized || !strings.Contains(response.Body.String(), "UNAUTHORIZED") {
			t.Fatalf("%s %s: status=%d body=%s", tc.method, tc.path, response.Code, response.Body.String())
		}
	}
}

func TestHashIsSHA256HexAndDoesNotLeakTheToken(t *testing.T) {
	got := hash("tkn_secret")
	if len(got) != 64 || strings.Contains(got, "secret") || got != hash("tkn_secret") || got == hash("tkn_other") {
		t.Fatalf("hash=%q", got)
	}
	// Known SHA-256 of the empty string guards against an algorithm change,
	// which would silently invalidate every stored agent token.
	if hash("") != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("hash of empty input=%q", hash(""))
	}
}

func TestBearerExtractsTrimmedToken(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer  abc ")
	if got := bearer(request); got != "abc" {
		t.Fatalf("bearer=%q", got)
	}
}
