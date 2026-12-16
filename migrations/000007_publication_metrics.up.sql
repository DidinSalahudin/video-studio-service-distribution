CREATE TABLE IF NOT EXISTS publication_metrics (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    publication_target_id UUID NOT NULL UNIQUE REFERENCES publication_targets(id) ON DELETE CASCADE,
    workspace_id UUID NOT NULL,
    platform VARCHAR(32) NOT NULL,
    views BIGINT NOT NULL DEFAULT 0,
    likes BIGINT NOT NULL DEFAULT 0,
    comments BIGINT NOT NULL DEFAULT 0,
    shares BIGINT NOT NULL DEFAULT 0,
    saves BIGINT NOT NULL DEFAULT 0,
    watch_time_seconds BIGINT NOT NULL DEFAULT 0,
    avg_view_duration_seconds DOUBLE PRECISION NOT NULL DEFAULT 0,
    ctr_percent DOUBLE PRECISION NULL,
    engagement_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    sync_status VARCHAR(32) NOT NULL DEFAULT 'PENDING',
    sync_error TEXT NULL,
    is_manual_override BOOLEAN NOT NULL DEFAULT FALSE,
    last_synced_at TIMESTAMPTZ NULL,
    raw_metrics_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS publication_metrics_snapshots (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    publication_target_id UUID NOT NULL REFERENCES publication_targets(id) ON DELETE CASCADE,
    workspace_id UUID NOT NULL,
    snapshot_date DATE NOT NULL,
    views BIGINT NOT NULL DEFAULT 0,
    likes BIGINT NOT NULL DEFAULT 0,
    comments BIGINT NOT NULL DEFAULT 0,
    shares BIGINT NOT NULL DEFAULT 0,
    engagement_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_pub_metrics_snapshot_day UNIQUE (publication_target_id, snapshot_date)
);

CREATE INDEX IF NOT EXISTS idx_pub_metrics_ws_platform ON publication_metrics (workspace_id, platform);
CREATE INDEX IF NOT EXISTS idx_pub_snapshots_ws_date ON publication_metrics_snapshots (workspace_id, snapshot_date DESC);
CREATE INDEX IF NOT EXISTS idx_publications_ws_clip ON publications (workspace_id, clip_id);
