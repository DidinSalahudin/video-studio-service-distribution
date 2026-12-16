package publisher

import (
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/meta"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/tiktok"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/youtube"
	"github.com/DidinSalahudin/service-distribution/internal/config"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	domainpub "github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
)

var (
	ErrUnsupportedPlatform = errors.New("unsupported publishing platform")
	ErrPlatformNotConfigured = errors.New("platform credentials not configured")
)

type Factory struct {
	mu         sync.RWMutex
	publishers map[account.Platform]domainpub.Publisher
}

func NewFactory(publishers ...domainpub.Publisher) *Factory {
	f := &Factory{
		publishers: make(map[account.Platform]domainpub.Publisher),
	}
	for _, p := range publishers {
		if p != nil {
			f.publishers[p.Platform()] = p
		}
	}
	return f
}

// NewFactoryFromConfig instantiates publishers for all configured platforms.
func NewFactoryFromConfig(cfg *config.Config, httpClient *http.Client) *Factory {
	f := &Factory{
		publishers: make(map[account.Platform]domainpub.Publisher),
	}

	// 1. YouTube
	if cfg.OAuth.GoogleClientID != "" {
		f.publishers[account.PlatformYouTube] = youtube.NewYouTubePublisher(
			cfg.OAuth.GoogleClientID,
			cfg.OAuth.GoogleClientSecret,
			cfg.OAuth.GoogleRedirectURI,
			httpClient,
		)
	}

	// 2. Meta (Facebook & Instagram)
	if cfg.OAuth.MetaAppID != "" {
		f.publishers[account.PlatformFacebook] = meta.NewMetaPublisher(
			cfg.OAuth.MetaAppID,
			cfg.OAuth.MetaAppSecret,
			cfg.OAuth.MetaRedirectURI,
			account.PlatformFacebook,
			httpClient,
		)
		f.publishers[account.PlatformInstagram] = meta.NewMetaPublisher(
			cfg.OAuth.MetaAppID,
			cfg.OAuth.MetaAppSecret,
			cfg.OAuth.MetaRedirectURI,
			account.PlatformInstagram,
			httpClient,
		)
	}

	// 3. TikTok
	if cfg.OAuth.TikTokClientKey != "" {
		f.publishers[account.PlatformTikTok] = tiktok.NewTikTokPublisher(
			cfg.OAuth.TikTokClientKey,
			cfg.OAuth.TikTokClientSecret,
			cfg.OAuth.TikTokRedirectURI,
			httpClient,
		)
	}

	return f
}

func (f *Factory) Register(p domainpub.Publisher) {
	if p == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.publishers[p.Platform()] = p
}

func (f *Factory) Get(platform account.Platform) (domainpub.Publisher, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	p, exists := f.publishers[platform]
	if !exists {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedPlatform, platform)
	}
	return p, nil
}
