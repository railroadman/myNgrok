# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added
- `CHANGELOG.md`, a rewritten `README.md` and `docs/audit.md` (security and
  reliability audit with prioritized findings).
- Unit tests that run without PostgreSQL: auth cookie/refresh/logout/`me`
  handling, token hashing helpers, authentication enforcement on the agent
  token, agents, tunnels and traffic endpoints, public client-IP extraction,
  and agent handling of invalid binary frames.
- **Per-tunnel activity stats**: for each tunnel and UTC day the gateway records
  requests, request/response body bytes and active time. A wall-clock minute
  counts as active (60 s) when the tunnel's traffic in it exceeds its threshold
  (default 1 MiB, editable per tunnel by its owner). Counted in memory and
  flushed every 15 s into the new `tunnel_traffic_daily` table (migration 007,
  which also adds `tunnels.active_threshold_bytes`).
- `GET /api/v1/tunnels/{id}/stats` (last 30 UTC days, zero-filled) and
  `PATCH /api/v1/tunnels/{id}` (`activeThresholdBytes`); tunnel list items now
  include `activeThresholdBytes`. CORS allows `PATCH`.
- Tunnel stats page (`/app/tunnels/:id`, linked from the tunnel list): 30-day
  table of active hours, GB and requests with a bar per day, and a threshold
  editor in MB.
- Production deployment for a single Linux host: `deploy/docker-compose.prod.yml`,
  `deploy/.env.production.example`, a step-by-step `docs/deployment.md` and a
  schema reference in `docs/database.md`.

### Fixed
- Chunked public requests (`Content-Length: -1`) were counted as 0 request bytes
  in traffic totals; the gateway now counts the body bytes it actually reads.
- Logout did not revoke the refresh token outside development: the handler read
  the `refresh_token` cookie while login sets `__Host-refresh_token` when secure
  cookies are enabled, so the token stayed valid until expiry.
- Agent reported `%!w(<nil>)` instead of a useful message when the gateway sent
  a binary frame of an unexpected type.

## [0.1.0] - 2026-09-04

Initial implementation, built incrementally (see
`ngrok_clone_implementation_plan.md`).

### Added
- **Gateway**: typed environment configuration, JSON logging, graceful shutdown,
  `/health/live`, `/health/ready`, Prometheus `/metrics`, request IDs, security
  headers, CORS allow-list.
- **Persistence**: PostgreSQL pool and embedded migration runner; tables for
  users, refresh tokens, agent tokens, agents, tunnels and traffic totals.
- **Auth**: register, login, refresh (rotating), logout, `me`; bcrypt passwords,
  HS256 access JWTs, hashed refresh tokens in `HttpOnly` strict cookies, per-IP
  rate limiting.
- **Agent tokens**: create, list and revoke; SHA-256 hashed at rest; revocation
  disconnects active sessions.
- **Agent protocol v1**: WebSocket handshake, heartbeat, JSON control messages
  and 32 KiB binary body frames multiplexed by request ID; request/response
  streaming with size and stream-count limits.
- **Tunnels**: random ten-character subdomains, in-memory route registry,
  reopen-on-reconnect, public host routing, public HTTP proxy with timeouts,
  cancellation, hop-by-hop header filtering, `X-Forwarded-*` headers and
  per-tunnel/client rate limiting.
- **Traffic**: in-memory counters flushed to PostgreSQL every 15 s and on
  shutdown; `GET /api/v1/traffic`.
- **Agent CLI**: `tunnel-agent version` and `tunnel-agent http <port|host:port>`
  with automatic reconnect and exponential backoff; cross-platform release
  script.
- **Web console**: Vue 3 + TypeScript + Pinia app with login, registration,
  dashboard, agents, tunnels and tokens views.
- **Deployment**: Docker Compose stack, Caddy and systemd examples, Windows and
  release documentation.
