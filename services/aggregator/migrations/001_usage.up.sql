CREATE SCHEMA IF NOT EXISTS usage;

-- Raw events. PRIMARY KEY (tenant_id, event_id) is deduplication:
-- another entry of the same event is rejected with ON CONFLICT DO NOTHING.
CREATE TABLE usage.events (
    tenant_id   TEXT        NOT NULL,
    event_id    TEXT        NOT NULL,
    meter       TEXT        NOT NULL,
    quantity    BIGINT      NOT NULL CHECK (quantity > 0),
    event_time  TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    late        BOOLEAN     NOT NULL DEFAULT FALSE,
    properties  JSONB       NOT NULL DEFAULT '{}',
    PRIMARY KEY (tenant_id, event_id)
);

-- Hourly aggregates per event-time window (UTC).
CREATE TABLE usage.aggregates (
    tenant_id    TEXT        NOT NULL,
    meter        TEXT        NOT NULL,
    bucket_start TIMESTAMPTZ NOT NULL,
    quantity     BIGINT      NOT NULL,
    event_count  BIGINT      NOT NULL,
    PRIMARY KEY (tenant_id, meter, bucket_start)
);

-- Record of late events; billing (Phase 4) decides on the correction.
CREATE TABLE usage.late_events (
    tenant_id   TEXT        NOT NULL,
    event_id    TEXT        NOT NULL,
    meter       TEXT        NOT NULL,
    quantity    BIGINT      NOT NULL,
    event_time  TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, event_id)
);