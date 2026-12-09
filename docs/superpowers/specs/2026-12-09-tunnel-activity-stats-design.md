# Tunnel activity stats — design

Date: 2026-12-09
Status: draft, awaiting approval

## Intent

Monitoring, not billing. For each tunnel (one public subdomain) the owner wants to see,
for the last 30 days, how long the tunnel was actually working and how much traffic it moved.
"Working" means real traffic, not just an open connection: a minute counts as active only
when the tunnel moved more than a threshold amount of data in that minute. The threshold is
set per tunnel, default 1 MB.

## Goals

- Per tunnel, per UTC day: active time, requests, request bytes, response bytes.
- Active minute = tunnel traffic (request + response body bytes) in that wall-clock minute is
  strictly greater than the tunnel's threshold.
- Threshold configurable per tunnel by its owner; default 1 MiB (1,048,576 bytes).
- UI: per-tunnel page with a 30-day table (hours + GB per day, with a simple bar) and a
  threshold editor.
- Fix: chunked uploads (`Content-Length: -1`) are currently counted as 0 request bytes.

## Non-goals

- Billing-grade accuracy (header bytes, failed/timed-out requests, crash-lost minutes are not counted).
- Re-scoring past days when the threshold changes; a new threshold applies from the next minute on.
- Per-agent or per-user active time (per-user byte totals already exist in `traffic_totals` and stay as they are).
- Retention/cleanup jobs (one row per tunnel per day is small; keep forever).
- Chart libraries; bars are plain CSS.
- Multi-gateway support (project is single-instance by design).

## Anti-goals

- Slowing down the public request path (no DB calls per request).
- Breaking existing `/api/v1/traffic` totals or Prometheus metrics.

## Approaches considered

- **A. In-memory minute counter, persist daily totals — chosen.** Registry keeps per-tunnel
  bytes for the current minute; at minute rollover it decides active/inactive and adds 60 s to
  the day's delta. The existing 15 s `flushTraffic` loop upserts daily rows. Small table, cheap
  reads, little new code. Threshold changes are not retroactive; a crash loses at most the
  current minute and the unflushed 15 s.
- **B. Persist per-minute rows, compute active time at read time.** Retroactive thresholds,
  but ~43k rows/tunnel/month, cleanup job, heavier writes and queries. Rejected: cost not worth
  it for monitoring.
- **C. Prometheus labels per tunnel + Grafana.** No in-app UI, label cardinality grows with
  tunnels. Rejected.

## Design

### Data

Migration `007_create_tunnel_traffic_daily`:

```sql
ALTER TABLE tunnels ADD COLUMN active_threshold_bytes BIGINT NOT NULL DEFAULT 1048576
    CHECK (active_threshold_bytes > 0);

CREATE TABLE tunnel_traffic_daily (
    tunnel_id UUID NOT NULL REFERENCES tunnels(id) ON DELETE CASCADE,
    day DATE NOT NULL,                      -- UTC
    requests_total BIGINT NOT NULL DEFAULT 0,
    request_bytes BIGINT NOT NULL DEFAULT 0,
    response_bytes BIGINT NOT NULL DEFAULT 0,
    active_seconds BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tunnel_id, day)
);
```

Down migration drops the table and the column.

### Counting (backend/internal/tunnels/registry.go)

- `ActiveTunnel` gains `ActiveThresholdBytes int64`, loaded by `ReopenForSession`
  (both the reopen and insert queries return the column) and passed to `registry.Open` in `main.go`.
- New per-tunnel stats map, keyed by tunnel ID and **separate from routing maps**, so closing a
  tunnel mid-minute does not drop its pending bytes:
  - current minute (unix seconds / 60), bytes in current minute, threshold;
  - pending daily deltas keyed by UTC day: requests, request bytes, response bytes, active seconds.
- `RecordTraffic(tunnelID, requestBytes, responseBytes)` keeps updating global and per-user
  counters exactly as today, and additionally: if the stored minute differs from now's minute,
  finalize the stored minute first; then add bytes to the current minute and to today's delta.
- Finalize minute: if minute bytes > threshold, add 60 to `active_seconds` of the day that minute
  started in (UTC). Reset minute bytes.
- New `DrainTunnelDeltas(now)`: finalizes every stored minute that is older than now's minute,
  returns and clears pending daily deltas, and removes stats entries that have no pending data
  and no traffic in the current minute. On shutdown, called with a flag to also finalize the
  current partial minute.
- Clock is injectable (func returning `time.Time`) for tests; production uses `time.Now().UTC()`.
- `SetThreshold(tunnelID, bytes)` updates the in-memory threshold if the tunnel has an entry
  or is open; applies from the next finalized minute.

### Request bytes fix (backend/internal/tunnels/public_handler.go)

`sendRequestBody` returns the number of body bytes it actually read; `ServeHTTP` passes that
to `RecordTraffic` instead of `r.ContentLength`. Response bytes stay `len(response.Body)`.
Only successful responses are recorded (unchanged behavior). This also corrects per-user totals.

### Persisting (backend/cmd/server/main.go + tunnels service)

`flushTraffic` additionally calls `registry.DrainTunnelDeltas(now)` and, per (tunnel, day),
`tunnelService.AddDailyDelta(ctx, tunnelID, day, delta)` — an `INSERT … ON CONFLICT (tunnel_id, day)
DO UPDATE SET col = col + EXCLUDED.col`. Same best-effort semantics as today: failures are logged,
the delta is dropped. The final shutdown flush finalizes the partial minute.

### API (backend/internal/tunnels/http.go)

All routes authenticated; the tunnel must belong to the caller, else 404 `NOT_FOUND`.
`backend/internal/server/handler.go` must also register `/api/v1/tunnels/` (today only the exact
path is routed, so sub-paths would fall through to the public handler), and `cors.go` must add `PATCH`
to `Access-Control-Allow-Methods` (today `GET, POST, DELETE, OPTIONS`).

- `GET /api/v1/tunnels` — each item gains `activeThresholdBytes`.
- `GET /api/v1/tunnels/{id}/stats` — last 30 UTC days including today, oldest first, missing days
  filled with zeros:
  ```json
  {"data": {"tunnelId": "…", "activeThresholdBytes": 1048576, "days": [
    {"day": "2026-11-10", "requestsTotal": 0, "requestBytes": 0, "responseBytes": 0, "activeSeconds": 0}
  ]}}
  ```
- `PATCH /api/v1/tunnels/{id}` with `{"activeThresholdBytes": <int>}` — must be > 0 and
  ≤ 32 GiB, else 400 `INVALID_THRESHOLD`. Updates the DB column and the registry. Returns the tunnel.

### UI (frontend)

- Route `/app/tunnels/:id` → new `TunnelStatsView.vue`. Subdomain in the Tunnels table links to it.
- Header: subdomain, status, local address; totals over 30 days (active hours, GB).
- Threshold editor: number input in MB (decimal allowed, stored as bytes = MB × 1,048,576), Save button,
  inline error on 400.
- Table, newest day first: Date | Active (h:mm) | Traffic (GB, 2 decimals) | Requests, with a
  CSS bar per row proportional to that day's bytes relative to the 30-day max.
- Units: binary throughout (1 MB = 2^20 bytes, 1 GB = 2^30 bytes), labeled MB/GB.

## Testing

- Registry unit tests (fake clock): minute below/at/above threshold (strictly greater counts);
  rollover across minutes; minute attributed to the day it started in across UTC midnight;
  tunnel closed mid-minute still finalized on drain; threshold change applies to next minute;
  shutdown drain finalizes partial minute; per-user and global counters unchanged.
- Public handler test: chunked request body (`ContentLength = -1`) records actual byte count.
- Service integration test (Postgres): `AddDailyDelta` upsert accumulates; stats query fills 30 days.
- HTTP tests: stats/patch return 404 for another user's tunnel; invalid threshold → 400;
  list includes `activeThresholdBytes`.
- Frontend test: `TunnelStatsView` renders rows, hours/GB formatting, threshold save calls PATCH.

## Constraints

- No DB access on the public request path; registry work stays O(1) per request under the existing mutex.
- New files use CRLF; edited files keep their existing line endings.
- Builds, test runs and commits are done by the user.

## Calls made by the designer (check these)

1. Day boundaries are UTC.
2. Binary units: 1 MB = 1,048,576 bytes; 1 GB = 2^30 bytes.
3. "More than 1 MB" is strict: exactly 1 MiB in a minute is not active.
4. Minutes are wall-clock aligned (e.g. 14:03:00–14:03:59), not sliding windows.
5. A request's bytes land in the minute it completed (body cap 32 MiB and 30 s timeout keep the skew small).
6. Failed and timed-out requests are not counted (same as existing totals).
7. Threshold editable only by the tunnel's owner, range 1 byte to 32 GiB.
8. Daily rows kept forever; API shows a fixed 30 days.
9. Stats live on a separate per-tunnel page, not inline in the Tunnels table.

## Left to the builder

Exact Go type/func names, query text, component markup and styling (follow existing views).
