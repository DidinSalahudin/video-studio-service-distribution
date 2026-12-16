package account

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type AccountRepository interface {
	SaveAccount(ctx context.Context, acc *SocialAccount) error
	GetAccountByID(ctx context.Context, workspaceID, id uuid.UUID) (*SocialAccount, error)
	GetAccountByPlatformID(ctx context.Context, workspaceID uuid.UUID, platform Platform, platformAccountID string) (*SocialAccount, error)
	ListAccounts(ctx context.Context, workspaceID uuid.UUID, platform *Platform) ([]SocialAccount, error)
	UpdateTokens(ctx context.Context, id uuid.UUID, accessTokenEnc, refreshTokenEnc []byte, expiresAt *time.Time) error
	UpdateStatus(ctx context.Context, id uuid.UUID, status AccountStatus) error
	DeleteAccount(ctx context.Context, workspaceID, id uuid.UUID) error
	ListExpiringAccounts(ctx context.Context, before time.Time, limit int) ([]SocialAccount, error)

	// OAuth State Token Management
	SaveOAuthState(ctx context.Context, state *OAuthState) error
	GetAndConsumeOAuthState(ctx context.Context, stateToken string) (*OAuthState, error)
	CleanExpiredOAuthStates(ctx context.Context) error
}
