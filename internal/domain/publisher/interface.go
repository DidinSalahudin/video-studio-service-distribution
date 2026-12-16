package publisher

import (
	"context"
	"io"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/google/uuid"
)

type TokenResult struct {
	AccessToken       string
	RefreshToken      string
	ExpiresIn         time.Duration
	PlatformAccountID string
	AccountName       string
	AvatarURL         *string
	Scopes            []string
}

type PublishVideoRequest struct {
	TargetID         uuid.UUID
	AccessToken      string
	Title            string
	Description      string
	Hashtags         []string
	VideoReader      io.Reader
	VideoSizeBytes   int64
	ContentType      string
	IsShorts         bool // True for 9:16 vertical shorts <= 180s
	Config           map[string]interface{}
}

type PublishVideoResult struct {
	PlatformPostID  string
	PlatformPostURL string
	PublishedAt     time.Time
}

type Publisher interface {
	Platform() account.Platform
	GetAuthURL(stateToken, redirectURL string) (string, error)
	ExchangeCode(ctx context.Context, code, redirectURL string) (*TokenResult, error)
	RefreshToken(ctx context.Context, refreshToken string) (*TokenResult, error)
	PublishVideo(ctx context.Context, req PublishVideoRequest) (*PublishVideoResult, error)
}
