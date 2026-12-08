package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// reachesService reports whether the handler called into the (nil-pool)
// service, which panics. It lets cookie lookup be tested without PostgreSQL.
func reachesService(t *testing.T, handler *HTTPHandler, request *http.Request) (reached bool) {
	t.Helper()
	defer func() {
		if recover() != nil {
			reached = true
		}
	}()
	handler.ServeHTTP(httptest.NewRecorder(), request)
	return false
}

func TestLogoutWithoutCookieClearsBothCookieNames(t *testing.T) {
	handler := NewHTTPHandler(NewService(nil, "a", "r", 0, 0), true)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("status=%d", response.Code)
	}
	cleared := map[string]bool{}
	for _, cookie := range response.Result().Cookies() {
		if cookie.MaxAge < 0 && cookie.Value == "" {
			cleared[cookie.Name] = true
		}
	}
	if !cleared[refreshCookieName] || !cleared[secureRefreshCookieName] {
		t.Fatalf("cleared=%v", cleared)
	}
}

func TestLogoutReadsTheCookieNameUsedByLogin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		secure bool
		cookie string
	}{
		{"secure mode reads __Host cookie", true, secureRefreshCookieName},
		{"development mode reads plain cookie", false, refreshCookieName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewHTTPHandler(NewService(nil, "a", "r", 0, 0), tc.secure)
			request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
			request.AddCookie(&http.Cookie{Name: tc.cookie, Value: "raw"})
			if !reachesService(t, handler, request) {
				t.Fatal("logout ignored the refresh cookie, so the token would not be revoked")
			}
		})
	}
}

func TestLogoutIgnoresCookieFromTheOtherMode(t *testing.T) {
	handler := NewHTTPHandler(NewService(nil, "a", "r", 0, 0), true)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	request.AddCookie(&http.Cookie{Name: refreshCookieName, Value: "raw"})
	if reachesService(t, handler, request) {
		t.Fatal("secure handler must not accept the unprefixed cookie")
	}
}

func TestRefreshWithoutCookieIsUnauthorizedAndClearsCookies(t *testing.T) {
	handler := NewHTTPHandler(NewService(nil, "a", "r", 0, 0), false)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil))
	if response.Code != http.StatusUnauthorized || !strings.Contains(response.Body.String(), "UNAUTHORIZED") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(response.Result().Cookies()) != 2 {
		t.Fatalf("cookies=%v", response.Result().Cookies())
	}
}

func TestMeRejectsMissingAndMalformedBearer(t *testing.T) {
	handler := NewHTTPHandler(NewService(nil, "a", "r", 0, 0), false)
	for _, header := range []string{"", "Bearer ", "Bearer not.a.jwt", "Basic abc"} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		if header != "" {
			request.Header.Set("Authorization", header)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("header %q: status=%d", header, response.Code)
		}
	}
}

func TestBearerAndRemoteIPHelpers(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Authorization", "Bearer  abc  ")
	if got := bearer(request); got != "abc" {
		t.Fatalf("bearer=%q", got)
	}
	request.RemoteAddr = "203.0.113.7:51000"
	if got := remoteIP(request); got != "203.0.113.7" {
		t.Fatalf("remoteIP=%q", got)
	}
	request.RemoteAddr = "no-port"
	if got := remoteIP(request); got != "" {
		t.Fatalf("remoteIP without port=%q", got)
	}
}

func TestHashTokenIsDeterministicAndKeyed(t *testing.T) {
	a := hashToken("raw", []byte("secret-a"))
	if a != hashToken("raw", []byte("secret-a")) {
		t.Fatal("hash is not deterministic")
	}
	if a == hashToken("raw", []byte("secret-b")) || a == hashToken("other", []byte("secret-a")) {
		t.Fatal("hash must depend on both token and secret")
	}
	if strings.Contains(a, "raw") {
		t.Fatal("hash leaks the raw token")
	}
}

func TestRandomTokenIsUniqueAndURLSafe(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		token, err := randomToken()
		if err != nil || len(token) < 43 || strings.ContainsAny(token, "+/=") || seen[token] {
			t.Fatalf("token=%q err=%v", token, err)
		}
		seen[token] = true
	}
}

func TestNormalizeEmailTrimsAndLowercases(t *testing.T) {
	if got := normalizeEmail("  User@Example.COM "); got != "user@example.com" {
		t.Fatalf("got %q", got)
	}
}
