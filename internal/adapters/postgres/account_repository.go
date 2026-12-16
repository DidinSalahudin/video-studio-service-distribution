package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AccountRepository struct {
	pool *pgxpool.Pool
}

func NewAccountRepository(pool *pgxpool.Pool) *AccountRepository {
	return &AccountRepository{pool: pool}
}

func (r *AccountRepository) SaveAccount(ctx context.Context, acc *account.SocialAccount) error {
	query := `
		INSERT INTO social_accounts (
			id, workspace_id, platform, platform_account_id, account_name,
			avatar_url, access_token_enc, refresh_token_enc, token_expires_at,
			scopes, status, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (workspace_id, platform, platform_account_id)
		DO UPDATE SET
			account_name = EXCLUDED.account_name,
			avatar_url = EXCLUDED.avatar_url,
			access_token_enc = EXCLUDED.access_token_enc,
			refresh_token_enc = EXCLUDED.refresh_token_enc,
			token_expires_at = EXCLUDED.token_expires_at,
			scopes = EXCLUDED.scopes,
			status = EXCLUDED.status,
			updated_at = NOW()
		RETURNING id, created_at, updated_at
	`

	if acc.ID == uuid.Nil {
		acc.ID = uuid.New()
	}
	now := time.Now()
	if acc.CreatedAt.IsZero() {
		acc.CreatedAt = now
	}
	acc.UpdatedAt = now

	err := r.pool.QueryRow(ctx, query,
		acc.ID, acc.WorkspaceID, string(acc.Platform), acc.PlatformAccountID, acc.AccountName,
		acc.AvatarURL, acc.AccessTokenEnc, acc.RefreshTokenEnc, acc.TokenExpiresAt,
		acc.Scopes, string(acc.Status), acc.CreatedAt, acc.UpdatedAt,
	).Scan(&acc.ID, &acc.CreatedAt, &acc.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save social account: %w", err)
	}

	return nil
}

func (r *AccountRepository) GetAccountByID(ctx context.Context, workspaceID, id uuid.UUID) (*account.SocialAccount, error) {
	query := `
		SELECT
			id, workspace_id, platform, platform_account_id, account_name,
			avatar_url, access_token_enc, refresh_token_enc, token_expires_at,
			scopes, status, created_at, updated_at
		FROM social_accounts
		WHERE ($1 = '00000000-0000-0000-0000-000000000000'::uuid OR workspace_id = $1) AND id = $2
	`

	var acc account.SocialAccount
	var platformStr, statusStr string

	err := r.pool.QueryRow(ctx, query, workspaceID, id).Scan(
		&acc.ID, &acc.WorkspaceID, &platformStr, &acc.PlatformAccountID, &acc.AccountName,
		&acc.AvatarURL, &acc.AccessTokenEnc, &acc.RefreshTokenEnc, &acc.TokenExpiresAt,
		&acc.Scopes, &statusStr, &acc.CreatedAt, &acc.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, account.ErrAccountNotFound
		}
		return nil, fmt.Errorf("get account by id: %w", err)
	}

	acc.Platform = account.Platform(platformStr)
	acc.Status = account.AccountStatus(statusStr)
	return &acc, nil
}

func (r *AccountRepository) GetAccountByPlatformID(ctx context.Context, workspaceID uuid.UUID, platform account.Platform, platformAccountID string) (*account.SocialAccount, error) {
	query := `
		SELECT
			id, workspace_id, platform, platform_account_id, account_name,
			avatar_url, access_token_enc, refresh_token_enc, token_expires_at,
			scopes, status, created_at, updated_at
		FROM social_accounts
		WHERE workspace_id = $1 AND platform = $2 AND platform_account_id = $3
	`

	var acc account.SocialAccount
	var platformStr, statusStr string

	err := r.pool.QueryRow(ctx, query, workspaceID, string(platform), platformAccountID).Scan(
		&acc.ID, &acc.WorkspaceID, &platformStr, &acc.PlatformAccountID, &acc.AccountName,
		&acc.AvatarURL, &acc.AccessTokenEnc, &acc.RefreshTokenEnc, &acc.TokenExpiresAt,
		&acc.Scopes, &statusStr, &acc.CreatedAt, &acc.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, account.ErrAccountNotFound
		}
		return nil, fmt.Errorf("get account by platform id: %w", err)
	}

	acc.Platform = account.Platform(platformStr)
	acc.Status = account.AccountStatus(statusStr)
	return &acc, nil
}

func (r *AccountRepository) ListAccounts(ctx context.Context, workspaceID uuid.UUID, platform *account.Platform) ([]account.SocialAccount, error) {
	query := `
		SELECT
			id, workspace_id, platform, platform_account_id, account_name,
			avatar_url, access_token_enc, refresh_token_enc, token_expires_at,
			scopes, status, created_at, updated_at
		FROM social_accounts
		WHERE workspace_id = $1
	`
	args := []interface{}{workspaceID}

	if platform != nil {
		query += " AND platform = $2"
		args = append(args, string(*platform))
	}

	query += " ORDER BY created_at DESC"

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	defer rows.Close()

	var accounts []account.SocialAccount
	for rows.Next() {
		var acc account.SocialAccount
		var platformStr, statusStr string

		if err := rows.Scan(
			&acc.ID, &acc.WorkspaceID, &platformStr, &acc.PlatformAccountID, &acc.AccountName,
			&acc.AvatarURL, &acc.AccessTokenEnc, &acc.RefreshTokenEnc, &acc.TokenExpiresAt,
			&acc.Scopes, &statusStr, &acc.CreatedAt, &acc.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan account: %w", err)
		}

		acc.Platform = account.Platform(platformStr)
		acc.Status = account.AccountStatus(statusStr)
		accounts = append(accounts, acc)
	}

	return accounts, nil
}

func (r *AccountRepository) UpdateTokens(ctx context.Context, id uuid.UUID, accessTokenEnc, refreshTokenEnc []byte, expiresAt *time.Time) error {
	query := `
		UPDATE social_accounts
		SET access_token_enc = $2,
		    refresh_token_enc = COALESCE($3, refresh_token_enc),
		    token_expires_at = $4,
		    status = 'CONNECTED',
		    updated_at = NOW()
		WHERE id = $1
	`
	tag, err := r.pool.Exec(ctx, query, id, accessTokenEnc, refreshTokenEnc, expiresAt)
	if err != nil {
		return fmt.Errorf("update tokens: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return account.ErrAccountNotFound
	}
	return nil
}

func (r *AccountRepository) UpdateStatus(ctx context.Context, id uuid.UUID, status account.AccountStatus) error {
	query := `
		UPDATE social_accounts
		SET status = $2, updated_at = NOW()
		WHERE id = $1
	`
	tag, err := r.pool.Exec(ctx, query, id, string(status))
	if err != nil {
		return fmt.Errorf("update status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return account.ErrAccountNotFound
	}
	return nil
}

func (r *AccountRepository) DeleteAccount(ctx context.Context, workspaceID, id uuid.UUID) error {
	query := `DELETE FROM social_accounts WHERE workspace_id = $1 AND id = $2`
	tag, err := r.pool.Exec(ctx, query, workspaceID, id)
	if err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return account.ErrAccountNotFound
	}
	return nil
}

func (r *AccountRepository) ListExpiringAccounts(ctx context.Context, before time.Time, limit int) ([]account.SocialAccount, error) {
	query := `
		SELECT
			id, workspace_id, platform, platform_account_id, account_name,
			avatar_url, access_token_enc, refresh_token_enc, token_expires_at,
			scopes, status, created_at, updated_at
		FROM social_accounts
		WHERE status = 'CONNECTED' AND token_expires_at <= $1 AND refresh_token_enc IS NOT NULL
		ORDER BY token_expires_at ASC
		LIMIT $2
	`
	rows, err := r.pool.Query(ctx, query, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list expiring accounts: %w", err)
	}
	defer rows.Close()

	var accounts []account.SocialAccount
	for rows.Next() {
		var acc account.SocialAccount
		var platformStr, statusStr string

		if err := rows.Scan(
			&acc.ID, &acc.WorkspaceID, &platformStr, &acc.PlatformAccountID, &acc.AccountName,
			&acc.AvatarURL, &acc.AccessTokenEnc, &acc.RefreshTokenEnc, &acc.TokenExpiresAt,
			&acc.Scopes, &statusStr, &acc.CreatedAt, &acc.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan expiring account: %w", err)
		}

		acc.Platform = account.Platform(platformStr)
		acc.Status = account.AccountStatus(statusStr)
		accounts = append(accounts, acc)
	}
	return accounts, nil
}

func (r *AccountRepository) SaveOAuthState(ctx context.Context, state *account.OAuthState) error {
	query := `
		INSERT INTO oauth_states (
			id, workspace_id, platform, state_token, code_verifier,
			redirect_url, expires_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`
	if state.ID == uuid.Nil {
		state.ID = uuid.New()
	}
	if state.CreatedAt.IsZero() {
		state.CreatedAt = time.Now()
	}

	_, err := r.pool.Exec(ctx, query,
		state.ID, state.WorkspaceID, string(state.Platform), state.StateToken,
		state.CodeVerifier, state.RedirectURL, state.ExpiresAt, state.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("save oauth state: %w", err)
	}
	return nil
}

func (r *AccountRepository) GetAndConsumeOAuthState(ctx context.Context, stateToken string) (*account.OAuthState, error) {
	query := `
		DELETE FROM oauth_states
		WHERE state_token = $1 AND expires_at > NOW()
		RETURNING id, workspace_id, platform, state_token, code_verifier, redirect_url, expires_at, created_at
	`
	var state account.OAuthState
	var platformStr string

	err := r.pool.QueryRow(ctx, query, stateToken).Scan(
		&state.ID, &state.WorkspaceID, &platformStr, &state.StateToken,
		&state.CodeVerifier, &state.RedirectURL, &state.ExpiresAt, &state.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, account.ErrOAuthStateNotFound
		}
		return nil, fmt.Errorf("consume oauth state: %w", err)
	}

	state.Platform = account.Platform(platformStr)
	return &state, nil
}

func (r *AccountRepository) CleanExpiredOAuthStates(ctx context.Context) error {
	query := `DELETE FROM oauth_states WHERE expires_at <= NOW()`
	_, err := r.pool.Exec(ctx, query)
	if err != nil {
		return fmt.Errorf("clean expired oauth states: %w", err)
	}
	return nil
}
