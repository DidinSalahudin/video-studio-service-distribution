package youtube

import (
	"context"
	"net/http"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
)

var _ publisher.Publisher = (*YouTubePublisher)(nil)

type YouTubePublisher struct {
	oauthClient *OAuthClient
	uploader    *VideoUploader
}

func NewYouTubePublisher(clientID, clientSecret, defaultURI string, httpClient *http.Client) *YouTubePublisher {
	return &YouTubePublisher{
		oauthClient: NewOAuthClient(clientID, clientSecret, defaultURI, httpClient),
		uploader:    NewVideoUploader(httpClient),
	}
}

func (p *YouTubePublisher) Platform() account.Platform {
	return account.PlatformYouTube
}

func (p *YouTubePublisher) GetAuthURL(stateToken, redirectURL string) (string, error) {
	return p.oauthClient.GetAuthURL(stateToken, redirectURL)
}

func (p *YouTubePublisher) ExchangeCode(ctx context.Context, code, redirectURL string) (*publisher.TokenResult, error) {
	return p.oauthClient.ExchangeCode(ctx, code, redirectURL)
}

func (p *YouTubePublisher) RefreshToken(ctx context.Context, refreshToken string) (*publisher.TokenResult, error) {
	return p.oauthClient.RefreshToken(ctx, refreshToken)
}

func (p *YouTubePublisher) PublishVideo(ctx context.Context, req publisher.PublishVideoRequest) (*publisher.PublishVideoResult, error) {
	return p.uploader.UploadVideo(ctx, req)
}
