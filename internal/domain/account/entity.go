package account

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrAccountNotFound      = errors.New("social account not found")
	ErrInvalidPlatform      = errors.New("invalid or unsupported platform")
	ErrAccountAlreadyLinked = errors.New("social account is already linked to this workspace")
	ErrOAuthStateNotFound   = errors.New("oauth state token not found or expired")
	ErrTokenExpired         = errors.New("oauth token has expired")
)

type Platform string

const (
	PlatformYouTube   Platform = "YOUTUBE"
	PlatformFacebook  Platform = "FACEBOOK"
	PlatformInstagram Platform = "INSTAGRAM"
	PlatformTikTok    Platform = "TIKTOK"
)

func ParsePlatform(s string) (Platform, error) {
	upper := strings.ToUpper(strings.TrimSpace(s))
	switch Platform(upper) {
	case PlatformYouTube:
		return PlatformYouTube, nil
	case PlatformFacebook:
		return PlatformFacebook, nil
	case PlatformInstagram:
		return PlatformInstagram, nil
	case PlatformTikTok:
		return PlatformTikTok, nil
	default:
		return "", ErrInvalidPlatform
	}
}

type AccountStatus string

const (
	StatusConnected AccountStatus = "CONNECTED"
	StatusExpired   AccountStatus = "EXPIRED"
	StatusRevoked   AccountStatus = "REVOKED"
)

type SocialAccount struct {
	ID                uuid.UUID
	WorkspaceID       uuid.UUID
	Platform          Platform
	PlatformAccountID string
	AccountName       string
	AvatarURL         *string
	AccessTokenEnc    []byte
	RefreshTokenEnc   []byte
	TokenExpiresAt    *time.Time
	Scopes            []string
	Status            AccountStatus
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func (a *SocialAccount) IsTokenExpired(buffer time.Duration) bool {
	if a.TokenExpiresAt == nil {
		return false
	}
	return time.Now().Add(buffer).After(*a.TokenExpiresAt)
}

type OAuthState struct {
	ID           uuid.UUID
	WorkspaceID  uuid.UUID
	Platform     Platform
	StateToken   string
	CodeVerifier *string
	RedirectURL  string
	ExpiresAt    time.Time
	CreatedAt    time.Time
}

func (s *OAuthState) IsExpired() bool {
	return time.Now().After(s.ExpiresAt)
}
