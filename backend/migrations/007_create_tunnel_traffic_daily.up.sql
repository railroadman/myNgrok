ALTER TABLE tunnels ADD COLUMN active_threshold_bytes BIGINT NOT NULL DEFAULT 1048576
    CHECK (active_threshold_bytes > 0);

CREATE TABLE tunnel_traffic_daily (
    tunnel_id UUID NOT NULL REFERENCES tunnels(id) ON DELETE CASCADE,
    day DATE NOT NULL,
    requests_total BIGINT NOT NULL DEFAULT 0,
    request_bytes BIGINT NOT NULL DEFAULT 0,
    response_bytes BIGINT NOT NULL DEFAULT 0,
    active_seconds BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tunnel_id, day)
);
