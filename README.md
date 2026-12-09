# myNgrok

Self-hosted ngrok alternative. A public gateway routes HTTP traffic to a small
agent running on your machine over a single outbound WebSocket, so no port
forwarding, VPN or inbound firewall rule is needed.

```
Internet ──► Gateway (REST API + WebSocket + public proxy) ──ws──► Agent ──► localhost:PORT
```

- **Gateway** (Go): one process with three parts — a REST control plane
  (auth, agent tokens, agents, tunnels, traffic), a WebSocket server for agent
  sessions, and a public HTTP proxy that routes by subdomain.
- **Agent** (Go CLI): `tunnel-agent http 3000 --token <TOKEN>` opens a session,
  forwards requests to a local port and reconnects with exponential backoff.
- **Web console** (Vue 3 + TypeScript + Pinia): sign up, issue and revoke agent
  tokens, watch agents, tunnels and traffic.
- **PostgreSQL** stores users, tokens, agents, tunnels, traffic totals and daily tunnel stats.

## Features

- HTTP tunnels on random one-label subdomains (`https://k3x9a0b1cd.<base-domain>`).
- Bodies streamed as 32 KiB binary frames, multiplexed over one WebSocket by request ID.
- Agent tokens stored as SHA-256 hashes; revoking a token disconnects live sessions.
- Access JWT (HS256) + rotating refresh token in an `HttpOnly`, `SameSite=Strict`
  cookie (`__Host-` prefixed outside development).
- Per-IP rate limiting on auth routes and per-tunnel/per-client limiting on public traffic.
- Per-tunnel activity stats: daily requests, traffic (GB) and active time for the last
  30 days; a minute counts as active above a per-tunnel threshold (default 1 MB).
- Prometheus metrics at `/metrics`, liveness/readiness probes, graceful shutdown.
- Release script for Linux, macOS and Windows agent binaries.

## Quick start

Requirements: Docker, Go 1.23+, Node 20+ (frontend development only).

```bash
docker compose up --build
```

| Service    | URL                       |
|------------|---------------------------|
| Web app    | http://localhost:5173     |
| Gateway    | http://localhost:8095     |
| PostgreSQL | localhost:15432           |

1. Open the web app, register, and create an agent token under **Tokens**.
2. Start a local service, e.g. on port 3000.
3. Run the agent:

```bash
cd agent
go run ./cmd/tunnel-agent http 3000 \
  --token <AGENT_TOKEN> \
  --gateway ws://localhost:8095/api/v1/agent/connect
```

The agent prints the session ID; the public URL appears under **Tunnels**. With
the default compose setup the base domain is `tunnel.localhost`, so requests
must carry a matching `Host` header:

```bash
curl -H "Host: <subdomain>.tunnel.localhost" http://localhost:8095/
```

Windows, systemd and release-build walkthroughs: [docs/windows-agent.md](docs/windows-agent.md),
[docs/systemd-agent.md](docs/systemd-agent.md), [docs/agent-releases.md](docs/agent-releases.md).

## Configuration

Copy [`.env.example`](.env.example). The gateway reads:

| Variable                 | Default                         | Notes |
|--------------------------|---------------------------------|-------|
| `APP_ENV`                | `development`                   | Anything else enables secure cookies. |
| `HTTP_ADDR`              | `:8080`                         | |
| `PUBLIC_BASE_DOMAIN`     | `tunnel.example.test`           | Tunnels are `<sub>.<domain>`. |
| `DATABASE_URL`           | —                               | PostgreSQL DSN. |
| `JWT_ACCESS_SECRET`      | development placeholder         | **Set unique values in production.** |
| `JWT_REFRESH_SECRET`     | development placeholder         | **Set unique values in production.** |
| `ACCESS_TOKEN_TTL`       | `15m`                           | |
| `REFRESH_TOKEN_TTL`      | `720h`                          | |
| `CORS_ALLOWED_ORIGINS`   | localhost:5173 in development   | Comma separated. |
| `TUNNEL_REQUEST_TIMEOUT` | `30s`                           | Gateway wait for an agent response. |
| `LOG_LEVEL`              | `info`                          | `debug`, `info`, `warn`, `error`. |

## Production deployment

See [docs/deployment.md](docs/deployment.md) for a step-by-step single-host Docker guide and
[docs/database.md](docs/database.md) for the schema. In short: put the gateway behind a
TLS-terminating reverse proxy (a [Caddyfile](deploy/caddy/Caddyfile) is
provided), use a wildcard certificate for `*.<base-domain>`, set real JWT
secrets, and do not expose `/metrics` publicly. Read the
[audit notes](docs/audit.md) for known limitations before exposing it to the
internet.

## Development

```bash
make test              # backend + agent Go tests
cd frontend && npm ci && npm test && npm run dev
cd backend && go run ./cmd/server
```

Some backend tests need PostgreSQL on `127.0.0.1:15432` (override with
`TEST_DATABASE_URL`); start it with `docker compose up -d postgres`. Without a
database those integration tests fail while all unit tests still run.

```
backend/   gateway: cmd/server, internal/{auth,agenttokens,agents,gateway,tunnels,traffic,protocol,server,config,database}, migrations
agent/     tunnel-agent CLI and internal/gatewayclient
frontend/  Vue 3 console
docs/      backend internals, deployment, agent guides, audit
protocol/  wire protocol reference
```

Wire format: [protocol/messages.md](protocol/messages.md). Backend internals:
[docs/backend.md](docs/backend.md).

## Limitations

- HTTP only (no raw TCP/TLS tunnels, no WebSocket upgrade passthrough).
- Single gateway instance: the route registry and sessions are in memory.
- Request and response bodies are limited to 32 MiB and buffered by the gateway.
- Random subdomains per session; no custom domains or reserved names.

## Changelog and license

See [CHANGELOG.md](CHANGELOG.md). Licensed under the GNU GPL v3 — see [LICENSE](LICENSE).
