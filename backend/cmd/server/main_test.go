package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/myngrok/backend/internal/config"
	"github.com/myngrok/backend/internal/database"
	"github.com/myngrok/backend/internal/tunnels"
)

func TestRunRejectsUnavailableDatabaseConfiguration(t *testing.T) {
	cfg := config.Config{DatabaseURL: ""}
	if err := run(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("run accepted an empty database URL")
	}
}

func TestRunStartsAndGracefullyStops(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://tunnel:tunnel@127.0.0.1:15432/tunnel?sslmode=disable"
	}
	cfg := config.Config{
		Environment:          "development",
		HTTPAddr:             "127.0.0.1:0",
		PublicBaseDomain:     "tunnel.example.test",
		DatabaseURL:          databaseURL,
		Auth:                 config.AuthConfig{AccessSecret: "test-access-secret", RefreshSecret: "test-refresh-secret", AccessTokenTTL: time.Hour, RefreshTokenTTL: time.Hour},
		TunnelRequestTimeout: time.Second,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil))) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned an error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop after context cancellation")
	}
}

func TestFlushTrafficToleratesNilServices(t *testing.T) {
	registry := tunnels.NewRegistry()
	registry.Open(tunnels.ActiveTunnel{ID: "tun_1", Subdomain: "one", UserID: "user_a"})
	registry.RecordTraffic("tun_1", 10, 20)
	flushTraffic(context.Background(), registry, nil, nil, true, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestFlushTrafficPersistsTunnelDailyDeltas(t *testing.T) {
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
	var userID, tokenID, agentID string
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO users (email,password_hash) VALUES ($1,'test') RETURNING id::text`, fmt.Sprintf("flush-%d@example.test", time.Now().UnixNano())).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	defer pool.Raw().Exec(context.Background(), `DELETE FROM users WHERE id=$1`, userID)
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agent_tokens (user_id,name,token_prefix,token_hash) VALUES ($1,'test','tkn_test','hash') RETURNING id::text`, userID).Scan(&tokenID); err != nil {
		t.Fatal(err)
	}
	if err := pool.Raw().QueryRow(ctx, `INSERT INTO agents (user_id,agent_token_id,instance_id,hostname,os,arch,agent_version,connected) VALUES ($1,$2,'flush','host','linux','amd64','test',TRUE) RETURNING id::text`, userID, tokenID).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	tunnelService := tunnels.NewService(pool.Raw())
	tunnel, err := tunnelService.ReopenForSession(ctx, agentID, "127.0.0.1:8080")
	if err != nil {
		t.Fatal(err)
	}
	registry := tunnels.NewRegistry()
	registry.Open(tunnels.ActiveTunnel{ID: tunnel.ID, Subdomain: tunnel.Subdomain, UserID: userID, ActiveThresholdBytes: 100})
	registry.RecordTraffic(tunnel.ID, 150, 50)
	flushTraffic(ctx, registry, nil, tunnelService, true, slog.New(slog.NewTextHandler(io.Discard, nil)))

	stats, found, err := tunnelService.Stats(ctx, userID, tunnel.ID, time.Now())
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	today := stats.Days[len(stats.Days)-1]
	if today.RequestsTotal != 1 || today.RequestBytes != 150 || today.ResponseBytes != 50 || today.ActiveSeconds != 60 {
		t.Fatalf("today=%#v", today)
	}
}
