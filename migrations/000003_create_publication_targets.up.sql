CREATE TABLE IF NOT EXISTS publication_targets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    publication_id UUID NOT NULL REFERENCES publications(id) ON DELETE CASCADE,
    social_account_id UUID NOT NULL REFERENCES social_accounts(id) ON DELETE RESTRICT,
    platform TEXT NOT NULL,
    platform_specific_config JSONB DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'PENDING',
    platform_post_id TEXT,
    platform_post_url TEXT,
    error_message TEXT,
    retry_count INT NOT NULL DEFAULT 0,
    published_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_pub_targets_pub_id ON publication_targets (publication_id);
CREATE INDEX IF NOT EXISTS idx_pub_targets_account_id ON publication_targets (social_account_id);
CREATE INDEX IF NOT EXISTS idx_pub_targets_status ON publication_targets (status);
