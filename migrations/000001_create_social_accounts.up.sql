CREATE EXTENSION IF NOT EXISTS "pgcrypto";

CREATE TABLE IF NOT EXISTS social_accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL,
    platform TEXT NOT NULL,
    platform_account_id TEXT NOT NULL,
    account_name TEXT NOT NULL,
    avatar_url TEXT,
    access_token_enc BYTEA NOT NULL,
    refresh_token_enc BYTEA,
    token_expires_at TIMESTAMPTZ,
    scopes TEXT[] DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'CONNECTED',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_social_accounts_ws_platform_acc UNIQUE (workspace_id, platform, platform_account_id)
);

CREATE INDEX IF NOT EXISTS idx_social_accounts_ws_platform ON social_accounts (workspace_id, platform);
CREATE INDEX IF NOT EXISTS idx_social_accounts_token_exp ON social_accounts (token_expires_at) WHERE status = 'CONNECTED';
