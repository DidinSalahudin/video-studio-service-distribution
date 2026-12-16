CREATE TABLE IF NOT EXISTS publications (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL,
    clip_id UUID NOT NULL,
    title TEXT NOT NULL,
    description TEXT,
    hashtags TEXT[] DEFAULT '{}',
    scheduled_at TIMESTAMPTZ,
    status TEXT NOT NULL DEFAULT 'DRAFT',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_publications_ws_status ON publications (workspace_id, status);
CREATE INDEX IF NOT EXISTS idx_publications_scheduled ON publications (scheduled_at) WHERE status = 'SCHEDULED';
CREATE INDEX IF NOT EXISTS idx_publications_clip_id ON publications (clip_id);
