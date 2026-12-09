package tunnels

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type Tunnel struct {
	ID           string     `json:"id"`
	Subdomain    string     `json:"subdomain"`
	LocalAddress string     `json:"localAddress"`
	Status       string     `json:"status"`
	OpenedAt     *time.Time `json:"openedAt"`
	ClosedAt     *time.Time `json:"closedAt"`
	AgentID      string     `json:"agentId"`
	UserID       string     `json:"-"`
	// ActiveThresholdBytes is the traffic a minute must exceed to count as active.
	ActiveThresholdBytes int64 `json:"activeThresholdBytes"`
}
type Service struct{ pool *pgxpool.Pool }

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool} }

// CloseAgentTunnels marks every currently open tunnel for an agent as closed.
// Runtime routes are removed separately by Registry.CloseSession.
func (s *Service) CloseAgentTunnels(ctx context.Context, agentID string) {
	if agentID == "" {
		return
	}
	_, _ = s.pool.Exec(ctx, `UPDATE tunnels SET status='closed',closed_at=NOW(),updated_at=NOW() WHERE agent_id=$1 AND status='open'`, agentID)
}

// ReopenForSession restores the most recently closed tunnel with the same
// local destination. New destinations receive a fresh public subdomain.
func (s *Service) ReopenForSession(ctx context.Context, agentID, localAddress string) (Tunnel, error) {
	var tunnel Tunnel
	err := s.pool.QueryRow(ctx, `UPDATE tunnels SET status='open',opened_at=NOW(),closed_at=NULL,updated_at=NOW() WHERE id=(SELECT id FROM tunnels WHERE agent_id=$1 AND local_address=$2 AND status='closed' ORDER BY updated_at DESC LIMIT 1) RETURNING id::text,subdomain,local_address,status,opened_at,closed_at,agent_id::text,user_id::text,active_threshold_bytes`, agentID, localAddress).Scan(&tunnel.ID, &tunnel.Subdomain, &tunnel.LocalAddress, &tunnel.Status, &tunnel.OpenedAt, &tunnel.ClosedAt, &tunnel.AgentID, &tunnel.UserID, &tunnel.ActiveThresholdBytes)
	if err == nil {
		return tunnel, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Tunnel{}, fmt.Errorf("reopen tunnel: %w", err)
	}
	subdomain, err := GenerateSubdomain()
	if err != nil {
		return Tunnel{}, err
	}
	err = s.pool.QueryRow(ctx, `INSERT INTO tunnels (user_id,agent_id,subdomain,local_address,status,opened_at) SELECT user_id,$1,$2,$3,'open',NOW() FROM agents WHERE id=$1 RETURNING id::text,subdomain,local_address,status,opened_at,closed_at,agent_id::text,user_id::text,active_threshold_bytes`, agentID, subdomain, localAddress).Scan(&tunnel.ID, &tunnel.Subdomain, &tunnel.LocalAddress, &tunnel.Status, &tunnel.OpenedAt, &tunnel.ClosedAt, &tunnel.AgentID, &tunnel.UserID, &tunnel.ActiveThresholdBytes)
	if err != nil {
		return Tunnel{}, fmt.Errorf("create tunnel: %w", err)
	}
	return tunnel, nil
}

func (s *Service) List(ctx context.Context, userID string) ([]Tunnel, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text,subdomain,local_address,status,opened_at,closed_at,agent_id::text,active_threshold_bytes FROM tunnels WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list tunnels: %w", err)
	}
	defer rows.Close()
	items := make([]Tunnel, 0)
	for rows.Next() {
		var item Tunnel
		if err := rows.Scan(&item.ID, &item.Subdomain, &item.LocalAddress, &item.Status, &item.OpenedAt, &item.ClosedAt, &item.AgentID, &item.ActiveThresholdBytes); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type DayStats struct {
	Day           string `json:"day"`
	RequestsTotal uint64 `json:"requestsTotal"`
	RequestBytes  uint64 `json:"requestBytes"`
	ResponseBytes uint64 `json:"responseBytes"`
	ActiveSeconds int64  `json:"activeSeconds"`
}

type TunnelStats struct {
	TunnelID             string     `json:"tunnelId"`
	ActiveThresholdBytes int64      `json:"activeThresholdBytes"`
	Days                 []DayStats `json:"days"`
}

const statsDays = 30

// AddDailyDelta adds a drained delta to the tunnel's row for one UTC day.
func (s *Service) AddDailyDelta(ctx context.Context, tunnelID, day string, delta DailyTraffic) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO tunnel_traffic_daily (tunnel_id, day, requests_total, request_bytes, response_bytes, active_seconds, updated_at)
		VALUES ($1, $2::date, $3, $4, $5, $6, NOW())
		ON CONFLICT (tunnel_id, day) DO UPDATE SET
			requests_total = tunnel_traffic_daily.requests_total + EXCLUDED.requests_total,
			request_bytes  = tunnel_traffic_daily.request_bytes  + EXCLUDED.request_bytes,
			response_bytes = tunnel_traffic_daily.response_bytes + EXCLUDED.response_bytes,
			active_seconds = tunnel_traffic_daily.active_seconds + EXCLUDED.active_seconds,
			updated_at = NOW()
	`, tunnelID, day, delta.RequestsTotal, delta.RequestBytes, delta.ResponseBytes, delta.ActiveSeconds)
	if err != nil {
		return fmt.Errorf("add tunnel daily delta: %w", err)
	}
	return nil
}

// Stats returns the last 30 UTC days up to today, oldest first, with missing
// days zero-filled. found is false when the tunnel does not exist or belongs
// to another user; a malformed id is reported the same way.
func (s *Service) Stats(ctx context.Context, userID, tunnelID string, today time.Time) (TunnelStats, bool, error) {
	stats := TunnelStats{Days: make([]DayStats, 0, statsDays)}
	err := s.pool.QueryRow(ctx, `SELECT id::text, active_threshold_bytes FROM tunnels WHERE id::text=$1 AND user_id=$2`, tunnelID, userID).Scan(&stats.TunnelID, &stats.ActiveThresholdBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return TunnelStats{}, false, nil
	}
	if err != nil {
		return TunnelStats{}, false, fmt.Errorf("load tunnel: %w", err)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT d::date::text, COALESCE(t.requests_total,0), COALESCE(t.request_bytes,0), COALESCE(t.response_bytes,0), COALESCE(t.active_seconds,0)
		FROM generate_series($2::date - ($3::int - 1), $2::date, interval '1 day') AS d
		LEFT JOIN tunnel_traffic_daily t ON t.tunnel_id = $1::uuid AND t.day = d::date
		ORDER BY d
	`, stats.TunnelID, today.UTC().Format("2006-01-02"), statsDays)
	if err != nil {
		return TunnelStats{}, false, fmt.Errorf("load tunnel stats: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var day DayStats
		if err := rows.Scan(&day.Day, &day.RequestsTotal, &day.RequestBytes, &day.ResponseBytes, &day.ActiveSeconds); err != nil {
			return TunnelStats{}, false, err
		}
		stats.Days = append(stats.Days, day)
	}
	if err := rows.Err(); err != nil {
		return TunnelStats{}, false, err
	}
	return stats, true, nil
}

// SetThreshold stores a new active threshold for a tunnel the user owns.
func (s *Service) SetThreshold(ctx context.Context, userID, tunnelID string, bytes int64) (Tunnel, bool, error) {
	var tunnel Tunnel
	err := s.pool.QueryRow(ctx, `UPDATE tunnels SET active_threshold_bytes=$3, updated_at=NOW() WHERE id::text=$1 AND user_id=$2 RETURNING id::text,subdomain,local_address,status,opened_at,closed_at,agent_id::text,user_id::text,active_threshold_bytes`, tunnelID, userID, bytes).
		Scan(&tunnel.ID, &tunnel.Subdomain, &tunnel.LocalAddress, &tunnel.Status, &tunnel.OpenedAt, &tunnel.ClosedAt, &tunnel.AgentID, &tunnel.UserID, &tunnel.ActiveThresholdBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tunnel{}, false, nil
	}
	if err != nil {
		return Tunnel{}, false, fmt.Errorf("set tunnel threshold: %w", err)
	}
	return tunnel, true, nil
}
