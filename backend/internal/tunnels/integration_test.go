package tunnels

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/myngrok/backend/internal/auth"
	"github.com/myngrok/backend/internal/database"
)

func TestServicePostgresTunnelReconnectLifecycle(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://tunnel:tunnel@127.0.0.1:15432/tunnel?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	email := fmt.Sprintf("tunnel-test-%d@example.test", time.Now().UnixNano())
	var userID, tokenID, agentID string
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO users (email,password_hash) VALUES ($1,'test') RETURNING id::text`, email).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	defer pool.Raw().Exec(context.Background(), `DELETE FROM users WHERE id=$1`, userID)
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agent_tokens (user_id,name,token_prefix,token_hash) VALUES ($1,'test','tkn_test','hash') RETURNING id::text`, userID).Scan(&tokenID); err != nil {
		t.Fatal(err)
	}
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agents (user_id,agent_token_id,instance_id,hostname,os,arch,agent_version,connected) VALUES ($1,$2,'instance','host','linux','amd64','test',TRUE) RETURNING id::text`, userID, tokenID).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	service := NewService(pool.Raw())
	first, err := service.ReopenForSession(ctx, agentID, "127.0.0.1:8080")
	if err != nil || first.Status != "open" || first.Subdomain == "" {
		t.Fatalf("first=%#v err=%v", first, err)
	}
	service.CloseAgentTunnels(ctx, agentID)
	second, err := service.ReopenForSession(ctx, agentID, "127.0.0.1:8080")
	if err != nil || second.ID != first.ID || second.Subdomain != first.Subdomain || second.Status != "open" {
		t.Fatalf("second=%#v first=%#v err=%v", second, first, err)
	}
	items, err := service.List(ctx, userID)
	if err != nil || len(items) != 1 || items[0].ID != first.ID {
		t.Fatalf("items=%#v err=%v", items, err)
	}
}

func TestHTTPHandlerListsAuthenticatedUserTunnels(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://tunnel:tunnel@127.0.0.1:15432/tunnel?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	authService := auth.NewService(pool.Raw(), "access", "refresh", time.Hour, time.Hour)
	email := fmt.Sprintf("tunnel-http-%d@example.test", time.Now().UnixNano())
	user, err := authService.Register(ctx, email, "secure-password")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Raw().Exec(context.Background(), `DELETE FROM users WHERE id=$1`, user.ID)
	_, tokens, err := authService.Login(ctx, email, "secure-password", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var tokenID, agentID string
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agent_tokens (user_id,name,token_prefix,token_hash) VALUES ($1,'test','tkn_test','hash') RETURNING id::text`, user.ID).Scan(&tokenID); err != nil {
		t.Fatal(err)
	}
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agents (user_id,agent_token_id,instance_id,hostname,os,arch,agent_version,connected) VALUES ($1,$2,'http-instance','win-pc','windows','amd64','test',TRUE) RETURNING id::text`, user.ID, tokenID).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	service := NewService(pool.Raw())
	opened, err := service.ReopenForSession(ctx, agentID, "127.0.0.1:3000")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHTTPHandler(service, authService, nil)

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/api/v1/tunnels", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d", unauthorized.Code)
	}

	listRequest := httptest.NewRequest(http.MethodGet, "/api/v1/tunnels", nil)
	listRequest.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	listed := httptest.NewRecorder()
	handler.ServeHTTP(listed, listRequest)
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), opened.Subdomain) {
		t.Fatalf("list status=%d body=%s", listed.Code, listed.Body.String())
	}

	wrongRoute := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/tunnels", nil)
	request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	handler.ServeHTTP(wrongRoute, request)
	if wrongRoute.Code != http.StatusNotFound {
		t.Fatalf("wrong route status=%d", wrongRoute.Code)
	}
}

func TestServicePostgresTunnelDailyStats(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://tunnel:tunnel@127.0.0.1:15432/tunnel?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UnixNano()
	var userID, otherUserID, tokenID, agentID string
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO users (email,password_hash) VALUES ($1,'test') RETURNING id::text`, fmt.Sprintf("stats-%d@example.test", stamp)).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	defer pool.Raw().Exec(context.Background(), `DELETE FROM users WHERE id=$1`, userID)
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO users (email,password_hash) VALUES ($1,'test') RETURNING id::text`, fmt.Sprintf("stats-other-%d@example.test", stamp)).Scan(&otherUserID); err != nil {
		t.Fatal(err)
	}
	defer pool.Raw().Exec(context.Background(), `DELETE FROM users WHERE id=$1`, otherUserID)
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agent_tokens (user_id,name,token_prefix,token_hash) VALUES ($1,'test','tkn_test','hash') RETURNING id::text`, userID).Scan(&tokenID); err != nil {
		t.Fatal(err)
	}
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agents (user_id,agent_token_id,instance_id,hostname,os,arch,agent_version,connected) VALUES ($1,$2,'stats-instance','host','linux','amd64','test',TRUE) RETURNING id::text`, userID, tokenID).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	service := NewService(pool.Raw())
	tunnel, err := service.ReopenForSession(ctx, agentID, "127.0.0.1:8080")
	if err != nil || tunnel.ActiveThresholdBytes != 1048576 {
		t.Fatalf("tunnel=%#v err=%v", tunnel, err)
	}

	delta := DailyTraffic{RequestsTotal: 1, RequestBytes: 10, ResponseBytes: 20, ActiveSeconds: 60}
	for range 2 {
		if err := service.AddDailyDelta(ctx, tunnel.ID, "2026-12-09", delta); err != nil {
			t.Fatal(err)
		}
	}
	stats, found, err := service.Stats(ctx, userID, tunnel.ID, time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC))
	if err != nil || !found || stats.TunnelID != tunnel.ID || stats.ActiveThresholdBytes != 1048576 || len(stats.Days) != 30 {
		t.Fatalf("stats=%#v found=%v err=%v", stats, found, err)
	}
	if stats.Days[0].Day != "2026-11-10" || stats.Days[0] != (DayStats{Day: "2026-11-10"}) {
		t.Fatalf("first day=%#v", stats.Days[0])
	}
	if last := stats.Days[29]; last != (DayStats{Day: "2026-12-09", RequestsTotal: 2, RequestBytes: 20, ResponseBytes: 40, ActiveSeconds: 120}) {
		t.Fatalf("last day=%#v", last)
	}
	if _, found, err := service.Stats(ctx, otherUserID, tunnel.ID, time.Now()); err != nil || found {
		t.Fatalf("other user found=%v err=%v", found, err)
	}
	if _, found, err := service.Stats(ctx, userID, "not-a-uuid", time.Now()); err != nil || found {
		t.Fatalf("invalid id found=%v err=%v", found, err)
	}

	updated, found, err := service.SetThreshold(ctx, userID, tunnel.ID, 5000)
	if err != nil || !found || updated.ActiveThresholdBytes != 5000 || updated.ID != tunnel.ID {
		t.Fatalf("updated=%#v found=%v err=%v", updated, found, err)
	}
	if _, found, err := service.SetThreshold(ctx, otherUserID, tunnel.ID, 7000); err != nil || found {
		t.Fatalf("other user set found=%v err=%v", found, err)
	}
	items, err := service.List(ctx, userID)
	if err != nil || len(items) != 1 || items[0].ActiveThresholdBytes != 5000 {
		t.Fatalf("items=%#v err=%v", items, err)
	}
	service.CloseAgentTunnels(ctx, agentID)
	reopened, err := service.ReopenForSession(ctx, agentID, "127.0.0.1:8080")
	if err != nil || reopened.ID != tunnel.ID || reopened.ActiveThresholdBytes != 5000 {
		t.Fatalf("reopened=%#v err=%v", reopened, err)
	}
}

func TestHTTPHandlerTunnelStatsAndThreshold(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://tunnel:tunnel@127.0.0.1:15432/tunnel?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := database.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	authService := auth.NewService(pool.Raw(), "access", "refresh", time.Hour, time.Hour)
	login := func(prefix string) (auth.User, string) {
		email := fmt.Sprintf("%s-%d@example.test", prefix, time.Now().UnixNano())
		user, err := authService.Register(ctx, email, "secure-password")
		if err != nil {
			t.Fatal(err)
		}
		_, tokens, err := authService.Login(ctx, email, "secure-password", "", "")
		if err != nil {
			t.Fatal(err)
		}
		return user, tokens.AccessToken
	}
	user, token := login("tunnel-stats-http")
	defer pool.Raw().Exec(context.Background(), `DELETE FROM users WHERE id=$1`, user.ID)
	otherUser, otherToken := login("tunnel-stats-http-other")
	defer pool.Raw().Exec(context.Background(), `DELETE FROM users WHERE id=$1`, otherUser.ID)
	var tokenID, agentID string
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agent_tokens (user_id,name,token_prefix,token_hash) VALUES ($1,'test','tkn_test','hash') RETURNING id::text`, user.ID).Scan(&tokenID); err != nil {
		t.Fatal(err)
	}
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agents (user_id,agent_token_id,instance_id,hostname,os,arch,agent_version,connected) VALUES ($1,$2,'stats-http','host','linux','amd64','test',TRUE) RETURNING id::text`, user.ID, tokenID).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	service := NewService(pool.Raw())
	opened, err := service.ReopenForSession(ctx, agentID, "127.0.0.1:3000")
	if err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry()
	registry.Open(ActiveTunnel{ID: opened.ID, Subdomain: opened.Subdomain, UserID: user.ID, ActiveThresholdBytes: opened.ActiveThresholdBytes})
	handler := NewHTTPHandler(service, authService, registry)
	call := func(method, path, accessToken, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+accessToken)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	errorCode := func(response *httptest.ResponseRecorder) string {
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(response.Body.Bytes(), &body)
		return body.Error.Code
	}

	statsResponse := call(http.MethodGet, "/api/v1/tunnels/"+opened.ID+"/stats", token, "")
	var stats struct {
		Data TunnelStats `json:"data"`
	}
	if err := json.Unmarshal(statsResponse.Body.Bytes(), &stats); err != nil || statsResponse.Code != http.StatusOK || len(stats.Data.Days) != 30 || stats.Data.ActiveThresholdBytes != 1048576 {
		t.Fatalf("stats status=%d body=%s err=%v", statsResponse.Code, statsResponse.Body.String(), err)
	}

	patched := call(http.MethodPatch, "/api/v1/tunnels/"+opened.ID, token, `{"activeThresholdBytes": 2097152}`)
	var updated struct {
		Data Tunnel `json:"data"`
	}
	if err := json.Unmarshal(patched.Body.Bytes(), &updated); err != nil || patched.Code != http.StatusOK || updated.Data.ActiveThresholdBytes != 2097152 {
		t.Fatalf("patch status=%d body=%s err=%v", patched.Code, patched.Body.String(), err)
	}
	if active, _ := registry.Get(opened.Subdomain); active.ActiveThresholdBytes != 2097152 {
		t.Fatalf("registry threshold=%d", active.ActiveThresholdBytes)
	}

	for _, body := range []string{`{}`, `{"activeThresholdBytes":0}`, `{"activeThresholdBytes":-1}`, `{"activeThresholdBytes":1.5}`, `{"activeThresholdBytes":"5"}`, `{"activeThresholdBytes":34359738369}`} {
		response := call(http.MethodPatch, "/api/v1/tunnels/"+opened.ID, token, body)
		if response.Code != http.StatusBadRequest || errorCode(response) != "INVALID_THRESHOLD" {
			t.Fatalf("body %s: status=%d response=%s", body, response.Code, response.Body.String())
		}
	}
	if response := call(http.MethodPatch, "/api/v1/tunnels/"+opened.ID, token, `not json`); response.Code != http.StatusBadRequest || errorCode(response) != "INVALID_JSON" {
		t.Fatalf("bad json: status=%d response=%s", response.Code, response.Body.String())
	}

	for _, attempt := range []struct{ method, path, token, body string }{
		{http.MethodGet, "/api/v1/tunnels/not-a-uuid/stats", token, ""},
		{http.MethodPatch, "/api/v1/tunnels/not-a-uuid", token, `{"activeThresholdBytes":5}`},
		{http.MethodGet, "/api/v1/tunnels/" + opened.ID + "/stats", otherToken, ""},
		{http.MethodPatch, "/api/v1/tunnels/" + opened.ID, otherToken, `{"activeThresholdBytes":5}`},
		{http.MethodDelete, "/api/v1/tunnels/" + opened.ID, token, ""},
		{http.MethodGet, "/api/v1/tunnels/" + opened.ID + "/stats/extra", token, ""},
	} {
		response := call(attempt.method, attempt.path, attempt.token, attempt.body)
		if response.Code != http.StatusNotFound || errorCode(response) != "NOT_FOUND" {
			t.Fatalf("%s %s: status=%d response=%s", attempt.method, attempt.path, response.Code, response.Body.String())
		}
	}
}
