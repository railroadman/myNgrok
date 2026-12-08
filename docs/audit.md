# Code audit

Scope: `backend/`, `agent/`, deployment files. Date: 2026-12-08. Method: manual
review plus the Go test suite; PostgreSQL-backed tests could not be run in the
audit environment (no database), so DB code paths were reviewed, not executed.

Severity: **High** exploitable or data-loss in a normal production setup,
**Medium** weakens security or reliability, **Low** hardening.

## Fixed in this change

| Finding | Where |
|---------|-------|
| Logout never revoked the refresh token when secure cookies are on (it read `refresh_token`, login sets `__Host-refresh_token`). | `backend/internal/auth/http.go` |
| Agent error `%!w(<nil>)` for an unexpected binary frame type. | `agent/internal/gatewayclient/client.go` |

## Open findings

### High

1. **Known default JWT secrets in any environment.**
   `config.Load` falls back to `development-access-secret-change-me` /
   `development-refresh-secret-change-me` even when `APP_ENV` is not
   `development`. A production deployment that forgets the variables is
   forgeable by anyone who reads this repository. Fail startup when
   `APP_ENV != development` and a secret is unset, equals the placeholder
   (`replace-me`) or is shorter than 32 bytes.
2. **`/metrics` is public in the provided Caddy setup.**
   `deploy/caddy/Caddyfile` proxies `/metrics` on the root domain to the
   gateway, and the gateway serves it without authentication. It exposes
   session, request and traffic counters. Remove it from the public matcher or
   require a bearer token / internal listener.

### Medium

1. **Client IP is always the proxy's address behind Caddy.**
   `requestClientIP` (public rate limit) and `remoteIP` (auth rate limit and
   request log) use `RemoteAddr` only. Behind a reverse proxy every visitor
   shares one bucket: one noisy client exhausts the 120 req/min tunnel limit
   for everyone, and 10 login attempts/min is shared across all users.
   Add a trusted-proxy setting and read `X-Forwarded-For` only from it.
2. **Refresh-token rotation is not atomic.** `Service.Refresh` does a `SELECT`
   then an `UPDATE`; two concurrent requests with the same cookie can both
   succeed and mint two sessions. Use
   `UPDATE ... SET revoked_at=NOW() WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>NOW() RETURNING user_id` and treat no row as unauthorized.
   Reuse of a revoked token should also revoke that user's other tokens.
3. **Login timing reveals which emails exist.** An unknown email returns before
   bcrypt runs. Compare against a dummy hash when the user is not found.
4. **No read/write timeouts on the public server.** `http.Server` sets only
   `ReadHeaderTimeout`; a client can trickle a 32 MiB body indefinitely while
   holding a pending tunnel request. Add `ReadTimeout` (or a per-body deadline
   in the public handler).
5. **Agent heartbeat is not enforced.** The gateway pings every 20 s but never
   closes a session that stops answering, and `.env.example` documents
   `TUNNEL_SESSION_TIMEOUT` / `TUNNEL_HEARTBEAT_INTERVAL` that no code reads.
   Half-open TCP connections keep tunnels "online" until the OS gives up.
6. **Agent follows redirects of the local app.** `http.DefaultClient` in
   `StreamLocal` follows 3xx responses, so the public client never sees the
   redirect and may be sent to a different local URL. Use a client with
   `CheckRedirect` returning `http.ErrUseLastResponse` and a response-header
   timeout.
7. **Responses are fully buffered in the gateway** (up to 32 MiB per request,
   32 concurrent streams per session). Many large responses can use roughly
   1 GiB per agent. Streaming to the public client or a global memory budget
   would remove the risk.
8. **Rate-limiter maps are swept on every request** (`O(n)` under a mutex) and
   keyed by tunnel+IP, so a spray of source IPs makes each request slower.
   Sweep periodically instead.

### Low

- Tracked IDE files: `.idea/` is committed although listed in `.gitignore`;
  run `git rm -r --cached .idea`.
- Handlers `writeData`/`writeError`/`bearer` are copy-pasted across five
  packages; extract a small shared package.
- `verifyJWT` does not check the `alg` header. It is safe today because the
  signature covers the header and only HS256 is produced, but pin it.
- Registration reveals whether an email exists (`409 EMAIL_TAKEN`); acceptable
  for many products, note it if that matters.
- `ReopenForSession` can race when two sessions of one agent open the same
  address at once; protect with a unique partial index on open tunnels.
- Docker Compose ships fixed database credentials and development JWT
  secrets; fine for local use, never for a public host.

## Test coverage

Measured without a database (`go test -cover ./...`):

| Module | Coverage | Notes |
|--------|----------|-------|
| backend | ~57% | Services that talk to PostgreSQL only run in the integration tests; with the Compose database up the previous project measurement was 86%. |
| agent | ~82% | |

Added in this change: tests for auth cookie handling, 401 enforcement on all
authenticated endpoints, token helpers, client-IP extraction and agent frame
errors. Remaining gaps: `cmd/server` `run`, `agents.Service`,
`tunnels.Service`, `traffic.Service` and the authenticated happy paths need a
PostgreSQL instance; there are no tests for the findings above.
