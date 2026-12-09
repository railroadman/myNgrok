# Database

PostgreSQL 16. The schema is owned by the SQL migrations in
[`backend/migrations`](../backend/migrations); this page is a reference.

## How the schema is created

You do not run SQL by hand. On every start the gateway:

1. creates `schema_migrations (version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ)` if missing;
2. applies every migration from `backend/migrations` that is not yet recorded there, in order
   (`001` … `007`), each exactly once.

Only the **database and its user** must exist beforehand:

- **Docker (default):** the `postgres` container creates database `tunnel` and user `tunnel`
  from `POSTGRES_DB` / `POSTGRES_USER` / `POSTGRES_PASSWORD`. Nothing else to do.
- **Standalone PostgreSQL:** create them once as a superuser:

  ```sql
  CREATE ROLE tunnel LOGIN PASSWORD 'change-me';
  CREATE DATABASE tunnel OWNER tunnel;
  \c tunnel
  CREATE EXTENSION IF NOT EXISTS pgcrypto;  -- migration 001 needs it; requires superuser
  ```

  Then point `DATABASE_URL` at it, e.g.
  `postgres://tunnel:change-me@db-host:5432/tunnel?sslmode=require`.

To build the schema without starting the gateway (e.g. to inspect it), apply the
`*.up.sql` files in numeric order:

```bash
for f in backend/migrations/*.up.sql; do psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f "$f"; done
```

Do not mix this with the gateway on the same database: the loop does not record
versions in `schema_migrations`, so the gateway would try to apply them again.

## Diagram

```mermaid
erDiagram
    users ||--o{ refresh_tokens : has
    users ||--o{ agent_tokens : owns
    users ||--o{ agents : owns
    users ||--o{ tunnels : owns
    users ||--o| traffic_totals : "traffic per user"
    agent_tokens ||--o{ agents : authenticates
    agents ||--o{ tunnels : serves
    tunnels ||--o{ tunnel_traffic_daily : "stats per UTC day"
```

All foreign keys cascade on delete, except `agents.agent_token_id` (`ON DELETE RESTRICT`).

## Tables

| Table | Migration | Purpose | Key columns |
|-------|-----------|---------|-------------|
| `users` | 002 | Accounts | `id` UUID PK, `email` unique, `password_hash` (bcrypt), `status` (`active`/`disabled`/`deleted`), `last_login_at` |
| `refresh_tokens` | 002 | Login sessions | `user_id` → users, `token_hash` unique, `expires_at`, `revoked_at`, `user_agent`, `ip_address` |
| `agent_tokens` | 003 | Credentials for `tunnel-agent` | `user_id` → users, `name`, `token_prefix`, `token_hash` unique (SHA-256), `expires_at`, `revoked_at` |
| `agents` | 004 | Machines that connected | `user_id`, `agent_token_id`, `instance_id` (unique per user), `hostname`, `os`, `arch`, `agent_version`, `connected`, `last_seen_at` |
| `tunnels` | 005, 007 | Public subdomains | `user_id`, `agent_id`, `subdomain` unique, `local_address`, `status` (`open`/`closed`), `opened_at`, `closed_at`, `active_threshold_bytes` (default 1048576) |
| `traffic_totals` | 006 | Lifetime traffic per user | `user_id` PK, `requests_total`, `request_bytes`, `response_bytes` |
| `tunnel_traffic_daily` | 007 | Traffic and active time per tunnel per UTC day | PK (`tunnel_id`, `day`), `requests_total`, `request_bytes`, `response_bytes`, `active_seconds` |
| `schema_migrations` | gateway | Applied migration versions | `version` PK, `applied_at` |

Byte counters count HTTP bodies only (no headers). Traffic is written by the gateway
every 15 s and on graceful shutdown; up to 15 s can be lost if the process is killed.

## Useful commands (Docker production stack)

Shell into the database:

```bash
docker compose -f deploy/docker-compose.prod.yml --env-file deploy/.env.production exec postgres psql -U tunnel -d tunnel
```

Per-tunnel activity for the last 30 days:

```sql
SELECT t.subdomain, d.day,
       round(d.active_seconds / 3600.0, 2)                          AS active_hours,
       round((d.request_bytes + d.response_bytes) / 1073741824.0, 2) AS traffic_gb,
       d.requests_total
FROM tunnel_traffic_daily d
JOIN tunnels t ON t.id = d.tunnel_id
WHERE d.day >= CURRENT_DATE - 29
ORDER BY t.subdomain, d.day;
```

Applied migrations:

```sql
SELECT version, applied_at FROM schema_migrations ORDER BY version;
```

Backup and restore are covered in [deployment.md](deployment.md#backups).
