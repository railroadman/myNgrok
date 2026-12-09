# Tunnel Activity Stats Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Per-tunnel daily stats (active time by per-tunnel byte threshold per minute, requests, bytes) for the last 30 days, with an owner-editable threshold and a UI page.

**Architecture:** The in-memory `tunnels.Registry` counts bytes per tunnel per wall-clock minute and accumulates per-(tunnel, UTC day) deltas; the existing 15 s `flushTraffic` loop upserts them into `tunnel_traffic_daily`. The tunnels HTTP handler serves stats and threshold updates; a new Vue view renders them.

**Tech Stack:** Go 1.x, pgx/v5, PostgreSQL, Vue 3 + TS + Vitest.

**Spec:** `docs/superpowers/specs/2026-12-09-tunnel-activity-stats-design.md`

## Global Constraints

- Default threshold 1,048,576 bytes; allowed range 1 … 34,359,738,368 (32 GiB).
- Active minute: minute bytes (request + response) **strictly greater** than threshold; adds 60 s.
- Minutes are wall-clock aligned (`unix / 60`); a minute belongs to the UTC day it started in.
- Days are UTC; API returns exactly 30 days (today and 29 before), oldest first, missing days zero-filled.
- Units in UI: 1 MB = 2^20 bytes, 1 GB = 2^30 bytes.
- No DB calls on the public request path.
- Existing per-user totals, `/api/v1/traffic` and Prometheus metrics keep working unchanged.
- Line endings: new files CRLF; edited files keep their current endings (all existing files touched here are LF).
- **No commits, no builds by the agent.** Each task ends with "hand back to user"; the user runs tests and commits.
- Postgres integration tests use `TEST_DATABASE_URL` (default `postgres://tunnel:tunnel@127.0.0.1:15432/tunnel?sslmode=disable`), same pattern as `backend/internal/tunnels/integration_test.go`.

## Review Focus

1. Non-UUID or foreign tunnel id in `/api/v1/tunnels/{id}/stats` or PATCH → 404 `NOT_FOUND`, never 500 (Task 5 test).
2. PATCH body with missing, zero, negative, fractional, string or > 32 GiB threshold → 400 `INVALID_THRESHOLD`; bad JSON → 400 `INVALID_JSON` (Task 5 test).
3. Traffic in 23:59 UTC finalized after midnight is credited to the previous day (Task 2 test).
4. A minute with traffic and no later requests is finalized by the next drain, not lost; a drain does not finalize the still-running current minute unless it is the shutdown drain (Task 2 test).
5. Tunnel closed (agent disconnected) mid-minute still has its pending bytes and active seconds drained (Task 2 test).

---

### Task 1: Migration 007

**Files:**
- Create: `backend/migrations/007_create_tunnel_traffic_daily.up.sql`, `backend/migrations/007_create_tunnel_traffic_daily.down.sql`
- Modify: `backend/migrations/migrations.go`
- Test: `backend/migrations/migrations_test.go`

**Interfaces:**
- Produces: column `tunnels.active_threshold_bytes BIGINT NOT NULL DEFAULT 1048576 CHECK (> 0)`; table `tunnel_traffic_daily(tunnel_id, day, requests_total, request_bytes, response_bytes, active_seconds, updated_at)`, PK `(tunnel_id, day)` — exact SQL in spec §Data.

- [ ] **Step 1: Write the failing test** `TestTunnelTrafficDailyMigrationIsRegisteredAndDefinesRequiredColumns` in the same style as `TestTunnelsMigrationIsRegisteredAndDefinesRequiredColumns`: finds version `007_create_tunnel_traffic_daily`, asserts the SQL contains `active_threshold_bytes`, `tunnel_traffic_daily`, `active_seconds`, `request_bytes`, `response_bytes`, `PRIMARY KEY (tunnel_id, day)`.
- [ ] **Step 2: Run** `cd backend; go test ./migrations/ -run TunnelTrafficDaily` → FAIL "not registered".
- [ ] **Step 3: Implement** the up SQL from the spec; down SQL = `DROP TABLE tunnel_traffic_daily;` then `ALTER TABLE tunnels DROP COLUMN active_threshold_bytes;`. Embed as `createTunnelTrafficDaily` and append `{Version: "007_create_tunnel_traffic_daily", UpSQL: createTunnelTrafficDaily}` to `All`.
- [ ] **Step 4: Run** `go test ./migrations/` → PASS.
- [ ] **Step 5: Hand back to user** (review + commit).

---

### Task 2: Per-minute activity counting in the registry

**Files:**
- Create: `backend/internal/tunnels/activity.go`, `backend/internal/tunnels/activity_test.go`
- Modify: `backend/internal/tunnels/registry.go` (struct fields, `NewRegistry`, `Open`, `RecordTraffic`)

**Interfaces:**
- Produces (package `tunnels`):
  ```go
  const DefaultActiveThresholdBytes int64 = 1 << 20
  const MaxActiveThresholdBytes   int64 = 32 << 30
  // ActiveTunnel gains: ActiveThresholdBytes int64 (<= 0 means DefaultActiveThresholdBytes)
  type DailyTraffic struct {
      RequestsTotal, RequestBytes, ResponseBytes uint64
      ActiveSeconds int64
  }
  type TunnelDay struct { TunnelID, Day string } // Day: "2006-01-02", UTC
  func (r *Registry) DrainTunnelDeltas(finalizeCurrent bool) map[TunnelDay]DailyTraffic
  func (r *Registry) SetThreshold(tunnelID string, bytes int64)
  ```
- Registry gets an unexported `now func() time.Time` (set to `time.Now` in `NewRegistry`; tests overwrite it) and a `stats map[string]*tunnelActivity` keyed by tunnel ID, independent of `byID`/`bySubdomain`.

- [ ] **Step 1: Write failing tests** in `activity_test.go`, each using a fake clock (`registry.now = func() time.Time { return clock }`) and a tunnel opened with `ActiveThresholdBytes: 1000` unless stated:
  - `TestActivityMinuteAboveThresholdCountsSixtySeconds`: at 10:00:05 record (600, 401); advance to 10:01:00; `DrainTunnelDeltas(false)` → key `{tun_1, "2026-12-09"}` has `ActiveSeconds 60, RequestsTotal 1, RequestBytes 600, ResponseBytes 401`.
  - `TestActivityMinuteAtThresholdIsNotActive`: record (500, 500) in one minute → after rollover `ActiveSeconds 0`, bytes still counted.
  - `TestActivityBytesSumAcrossRequestsInSameMinute`: three records of (0, 400) at 10:00:01/20/59 → `ActiveSeconds 60`.
  - `TestActivityDrainDoesNotFinalizeCurrentMinute`: record (2000, 0) at 10:00:10; drain at 10:00:30 → bytes present, `ActiveSeconds 0`; advance to 10:01:00, drain → `ActiveSeconds 60`, `RequestBytes 0` (bytes already drained).
  - `TestActivityShutdownDrainFinalizesCurrentMinute`: record (2000, 0) at 10:00:10; `DrainTunnelDeltas(true)` at 10:00:30 → `ActiveSeconds 60`.
  - `TestActivityMinuteBeforeMidnightCreditedToPreviousDay`: record (2000, 0) at 2026-12-09 23:59:30; drain at 2026-12-10 00:00:10 → `{tun_1,"2026-12-09"}.ActiveSeconds == 60`, no `ActiveSeconds` on `2026-12-10`.
  - `TestActivityClosedTunnelStillDrains`: record at 10:00:10, `registry.CloseSession(...)`, advance to 10:01:00, drain → `ActiveSeconds 60`.
  - `TestActivityThresholdChangeAppliesToNextMinute`: threshold 1000; record (1500, 0) at 10:00:10; `SetThreshold("tun_1", 2000)` at 10:00:20; advance to 10:01:00, drain → `ActiveSeconds 0` (threshold is read when the minute is finalized, 1500 ≤ 2000).
  - `TestActivityZeroThresholdUsesDefault`: tunnel opened without threshold; record (1<<20, 0) → not active; record (1<<20 + 1, 0) in next minute → active.
  - `TestActivityDrainRemovesIdleEntries`: after a full drain with no new traffic, a second `DrainTunnelDeltas(false)` returns an empty map.
  - Extend nothing in existing tests; they must still pass (per-user and global counters unchanged).
- [ ] **Step 2: Run** `go test ./internal/tunnels/ -run Activity` → FAIL (undefined).
- [ ] **Step 3: Implement.** `RecordTraffic` keeps its current body and, while holding the lock and only if the tunnel exists in `byID`, calls an unexported `recordActivity(tunnelID, threshold, reqBytes, respBytes, now)`. Per tunnel keep: `minute int64` (unix/60), `minuteBytes uint64`, `threshold int64`, `pending map[string]*DailyTraffic` keyed by day. On record: if `minute != current` → finalize stored minute (if `minuteBytes > threshold` add 60 to `pending[dayOf(minute*60)]`), reset; add bytes to `minuteBytes` and to `pending[today]` (requests +1, req/resp bytes). `DrainTunnelDeltas(finalizeCurrent)`: for each entry finalize the stored minute if it is older than now's minute, or if `finalizeCurrent`; copy out non-zero pending, clear pending; delete the entry if it has no pending and `minuteBytes == 0`. `SetThreshold` updates `stats[id].threshold` and, if open, `bySubdomain[...]`.ActiveThresholdBytes. `Open` copies the tunnel's threshold (defaulted) into its stats entry if present. Day key: `time.Unix(sec,0).UTC().Format("2006-01-02")`.
- [ ] **Step 4: Run** `go test ./internal/tunnels/` → all PASS (new and existing).
- [ ] **Step 5: Hand back to user.**

> Note on the threshold-change test: the threshold is read **when the minute is finalized**. This matches "applies from the next finalized minute" in the spec and keeps one number per tunnel.

---

### Task 3: Count actual request body bytes

**Files:**
- Modify: `backend/internal/tunnels/public_handler.go` (`sendRequestBody`, `ServeHTTP`)
- Test: `backend/internal/tunnels/public_handler_test.go`

**Interfaces:**
- Changes: `func (h *PublicHandler) sendRequestBody(ctx context.Context, sessionID, requestID string, body io.Reader) (int64, error)` — returns total bytes read. `ServeHTTP` passes that count to `RecordTraffic` instead of `r.ContentLength`.

- [ ] **Step 1: Write failing test** `TestPublicHandlerRecordsActualRequestBytesForChunkedBody`: same setup as `TestPublicHandlerForwardsRequestBody` (agent goroutine drains start/chunk/end and delivers `Response{StatusCode: 200, Body: []byte("ok")}`); request body `strings.NewReader("request payload")` with `request.ContentLength = -1`; after `ServeHTTP`, `registry.TrafficMetrics()` has `RequestBytes == 15`, `ResponseBytes == 2`. Update `TestSendRequestBodySplitsBinaryFrames` to assert the returned count `== requestBodyChunkSize+5`.
- [ ] **Step 2: Run** `go test ./internal/tunnels/ -run 'RecordsActualRequestBytes|SendRequestBody'` → FAIL.
- [ ] **Step 3: Implement** the signature change.
- [ ] **Step 4: Run** `go test ./internal/tunnels/` → PASS.
- [ ] **Step 5: Hand back to user.**

---

### Task 4: Service — threshold, daily upsert, stats query

**Files:**
- Modify: `backend/internal/tunnels/service.go`
- Test: `backend/internal/tunnels/integration_test.go`

**Interfaces:**
- Consumes: `DailyTraffic` (Task 2), migration (Task 1).
- Produces:
  ```go
  // Tunnel gains: ActiveThresholdBytes int64 `json:"activeThresholdBytes"`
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
  func (s *Service) AddDailyDelta(ctx context.Context, tunnelID, day string, delta DailyTraffic) error
  func (s *Service) Stats(ctx context.Context, userID, tunnelID string, today time.Time) (TunnelStats, bool, error) // false = not found / not owned
  func (s *Service) SetThreshold(ctx context.Context, userID, tunnelID string, bytes int64) (Tunnel, bool, error)  // false = not found / not owned
  ```
- `ReopenForSession` (both queries) and `List` also return `active_threshold_bytes`.
- Ownership/lookup filters use `id::text = $n AND user_id = $m` so a non-UUID id yields "not found", not a cast error.

- [ ] **Step 1: Write failing test** `TestServicePostgresTunnelDailyStats` (setup copied from `TestServicePostgresTunnelReconnectLifecycle`, plus a second user for ownership):
  - opened tunnel has `ActiveThresholdBytes == 1048576`;
  - `AddDailyDelta(tun, "2026-12-09", {1, 10, 20, 60})` twice → `Stats(user, tun, 2026-12-09)` has 30 days, first `"2026-11-10"`, last `"2026-12-09"` with `{2, 20, 40, 120}`, all other days zero;
  - `Stats` for the other user → `found == false`; `Stats(user, "not-a-uuid", …)` → `found == false, err == nil`;
  - `SetThreshold(user, tun, 5000)` → returned tunnel and next `List` show 5000; for the other user → `false`;
  - after `CloseAgentTunnels` + `ReopenForSession`, the reopened tunnel still has 5000.
- [ ] **Step 2: Run** `go test ./internal/tunnels/ -run DailyStats` (Postgres up) → FAIL.
- [ ] **Step 3: Implement.** Upsert: `INSERT … VALUES ($1,$2::date,…) ON CONFLICT (tunnel_id, day) DO UPDATE SET col = tunnel_traffic_daily.col + EXCLUDED.col, updated_at = NOW()`. Stats: first load threshold with the ownership filter; then `SELECT d::date::text, COALESCE(…,0)… FROM generate_series($2::date - 29, $2::date, interval '1 day') d LEFT JOIN tunnel_traffic_daily t ON t.tunnel_id=$1 AND t.day=d::date ORDER BY d`, with `today` passed as `today.UTC().Format("2006-01-02")`.
- [ ] **Step 4: Run** `go test ./internal/tunnels/` → PASS.
- [ ] **Step 5: Hand back to user.**

---

### Task 5: HTTP routes — stats and threshold PATCH

**Files:**
- Modify: `backend/internal/tunnels/http.go`, `backend/internal/server/handler.go`, `backend/internal/server/cors.go`
- Test: `backend/internal/tunnels/integration_test.go`, `backend/internal/tunnels/http_unauth_test.go`, `backend/internal/server/handler_test.go`, `backend/internal/server/cors_test.go`

**Interfaces:**
- Consumes: `Service.Stats`, `Service.SetThreshold` (Task 4), `Registry.SetThreshold`, `MaxActiveThresholdBytes` (Task 2).
- Changes: `func NewHTTPHandler(service *Service, authenticator *auth.Service, registry *Registry) *HTTPHandler` — update all callers (`main.go`, tests); `registry` may be nil in tests.
- Routes: `GET /api/v1/tunnels` (unchanged + field), `GET /api/v1/tunnels/{id}/stats`, `PATCH /api/v1/tunnels/{id}` body `{"activeThresholdBytes": <int>}`; anything else under the prefix → 404 `NOT_FOUND`.
- `handler.go` registers `/api/v1/tunnels/` → tunnels handler. `cors.go` methods become `GET, POST, PATCH, DELETE, OPTIONS`.

- [ ] **Step 1: Write failing tests.**
  - `TestHTTPHandlerTunnelStatsAndThreshold` (Postgres, setup as `TestHTTPHandlerListsAuthenticatedUserTunnels`, registry with the tunnel opened): GET stats → 200, JSON `data.days` length 30, `data.activeThresholdBytes == 1048576`; PATCH `{"activeThresholdBytes": 2097152}` → 200 with `activeThresholdBytes 2097152`, and the registry entry's threshold is updated (check via `registry.Get(subdomain)`).
  - Same test, table of bad PATCH bodies → 400 `INVALID_THRESHOLD`: `{}`, `{"activeThresholdBytes":0}`, `-1`, `1.5`, `"5"`, `34359738369`; body `not json` → 400 `INVALID_JSON`.
  - Same test: GET stats and PATCH for `/api/v1/tunnels/not-a-uuid` and for another user's tunnel → 404 `NOT_FOUND`; `DELETE /api/v1/tunnels/{id}` → 404.
  - `http_unauth_test.go`: stats and PATCH without token → 401.
  - `handler_test.go`: a request to `/api/v1/tunnels/x/stats` reaches the tunnels handler (stub handler records the hit), not the public handler.
  - `cors_test.go`: preflight response `Access-Control-Allow-Methods` contains `PATCH`.
- [ ] **Step 2: Run** `go test ./internal/tunnels/ ./internal/server/` → FAIL.
- [ ] **Step 3: Implement.** Decode PATCH with `MaxBytesReader(16<<10)` into `struct{ ActiveThresholdBytes *json.Number }` (`decoder.UseNumber()`), then `Int64()`; reject nil, parse error, `< 1`, `> MaxActiveThresholdBytes`. On success call service then `registry.SetThreshold` if registry != nil. Stats uses `time.Now()`.
- [ ] **Step 4: Run** `go test ./internal/tunnels/ ./internal/server/` → PASS.
- [ ] **Step 5: Hand back to user.**

---

### Task 6: Wiring in main.go

**Files:**
- Modify: `backend/cmd/server/main.go` (`registry.Open` call at the open-tunnel callback, `NewHTTPHandler` call, `flushTraffic`, shutdown flush)
- Test: `backend/cmd/server/main_test.go`

**Interfaces:**
- Consumes: `DrainTunnelDeltas`, `AddDailyDelta`, `Tunnel.ActiveThresholdBytes`, new `NewHTTPHandler` signature.
- Changes: `func flushTraffic(ctx context.Context, registry *tunnels.Registry, trafficService *traffic.Service, tunnelService *tunnels.Service, finalizeCurrent bool, logger *slog.Logger)` — ticker calls with `false`, the `ctx.Done()` branch with `true`. For each drained `(TunnelDay, DailyTraffic)` call `AddDailyDelta`; log errors as `"tunnel traffic flush failed"` with `tunnel_id`, `day`, `error`; continue.

- [ ] **Step 1: Write failing test** `TestFlushTrafficToleratesNilServices`: `flushTraffic(ctx, tunnels.NewRegistry(), nil, nil, true, logger)` does not panic (nil `tunnelService` skips tunnel deltas, nil `trafficService` skips user deltas — each guarded separately).
- [ ] **Step 2: Run** `go test ./cmd/server/ -run FlushTraffic` → FAIL (signature).
- [ ] **Step 3: Implement**; pass `ActiveThresholdBytes: tunnel.ActiveThresholdBytes` into `registry.Open`; pass `registry` to `tunnels.NewHTTPHandler`.
- [ ] **Step 4: Run** `go vet ./... && go test ./...` in `backend` → PASS.
- [ ] **Step 5: Hand back to user.**

---

### Task 7: Frontend — tunnel stats page

**Files:**
- Create: `frontend/src/views/TunnelStatsView.vue`, `frontend/src/views/TunnelStatsView.test.ts`, `frontend/src/utils/format.ts`, `frontend/src/utils/format.test.ts`
- Modify: `frontend/src/router/index.ts`, `frontend/src/views/TunnelsView.vue` (subdomain becomes `RouterLink` to `/app/tunnels/${id}`), `frontend/src/views/TunnelsView.test.ts`

**Interfaces:**
- Consumes: `GET /api/v1/tunnels` (for subdomain/status/localAddress of this id), `GET /api/v1/tunnels/{id}/stats`, `PATCH /api/v1/tunnels/{id}` — shapes in Task 4/5.
- Produces (`format.ts`):
  ```ts
  export const MB = 1048576, GB = 1073741824
  export function formatHours(seconds: number): string   // 0 → "0:00", 3660 → "1:01", 90000 → "25:00"
  export function formatGB(bytes: number): string        // 0 → "0.00", 1610612736 → "1.50"
  export function mbToBytes(mb: number): number          // Math.round(mb * MB); 0.5 → 524288
  export function bytesToMb(bytes: number): number       // 1048576 → 1
  ```
- Route: `{ path: 'tunnels/:id', component: TunnelStatsView }` under `/app`.

- [ ] **Step 1: Write failing tests.**
  - `format.test.ts`: the example values above.
  - `TunnelStatsView.test.ts` (mock `api` like `TunnelsView.test.ts`; route param `id: 'tun_1'`): renders subdomain; 30-day totals (e.g. days with `activeSeconds` 3600 and 1800 → "1:30"; bytes 1 GiB total → "1.00"); table rows newest first (first row date = last API day); threshold input prefilled with `1` for 1048576; entering `2.5` and clicking Save calls `api('/api/v1/tunnels/tun_1', { method: 'PATCH', body: '{"activeThresholdBytes":2621440}', … })`; entering `0` shows an inline error and does not call PATCH; a rejected PATCH shows the API error message.
  - `TunnelsView.test.ts`: subdomain renders as a link to `/app/tunnels/tun_1` (use `RouterLinkStub`).
- [ ] **Step 2: Run** `cd frontend; npx vitest run src/utils src/views/TunnelStatsView.test.ts src/views/TunnelsView.test.ts` → FAIL.
- [ ] **Step 3: Implement.** Follow `TunnelsView.vue` structure and classes (`eyebrow`, `table-wrap`, `badge`). Table columns: Date | Active (h:mm) | Traffic (GB) | Requests; each row has a bar `<span class="bar" :style="{ width: pct + '%' }">` where pct = day bytes / max day bytes × 100 (0 when max is 0). Threshold label "Active when traffic in a minute exceeds (MB)".
- [ ] **Step 4: Run** `npx vitest run` → PASS; `npx vue-tsc --noEmit` if configured (else skip).
- [ ] **Step 5: Hand back to user.**

---

## Self-review notes

- Spec coverage: data (T1), counting (T2), byte fix (T3), persistence (T4 upsert + T6 flush), API (T5), routing/CORS (T5), UI (T7), tests per spec §Testing across tasks.
- Threshold timing resolved: read at minute finalization (T2 note).
