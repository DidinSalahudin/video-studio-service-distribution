package publisher_test

import (
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/meta"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/tiktok"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher/youtube"
	"github.com/DidinSalahudin/service-distribution/internal/config"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFactory_RegistrationAndRetrieval(t *testing.T) {
	yt := youtube.NewYouTubePublisher("id", "sec", "http://cb", nil)
	fb := meta.NewMetaPublisher("id", "sec", "http://cb", account.PlatformFacebook, nil)
	ig := meta.NewMetaPublisher("id", "sec", "http://cb", account.PlatformInstagram, nil)
	tt := tiktok.NewTikTokPublisher("key", "sec", "http://cb", nil)

	factory := publisher.NewFactory(yt, fb, ig)
	factory.Register(tt)

	pYT, err := factory.Get(account.PlatformYouTube)
	require.NoError(t, err)
	assert.Equal(t, account.PlatformYouTube, pYT.Platform())

	pFB, err := factory.Get(account.PlatformFacebook)
	require.NoError(t, err)
	assert.Equal(t, account.PlatformFacebook, pFB.Platform())

	pIG, err := factory.Get(account.PlatformInstagram)
	require.NoError(t, err)
	assert.Equal(t, account.PlatformInstagram, pIG.Platform())

	pTT, err := factory.Get(account.PlatformTikTok)
	require.NoError(t, err)
	assert.Equal(t, account.PlatformTikTok, pTT.Platform())

	_, err = factory.Get(account.Platform("UNKNOWN"))
	assert.Error(t, err)
	assert.ErrorIs(t, err, publisher.ErrUnsupportedPlatform)
}

func TestFactoryFromConfig(t *testing.T) {
	cfg := &config.Config{}
	cfg.OAuth.GoogleClientID = "google-id"
	cfg.OAuth.MetaAppID = "meta-id"
	cfg.OAuth.TikTokClientKey = "tiktok-key"

	f := publisher.NewFactoryFromConfig(cfg, nil)
	_, errYT := f.Get(account.PlatformYouTube)
	assert.NoError(t, errYT)

	_, errFB := f.Get(account.PlatformFacebook)
	assert.NoError(t, errFB)

	_, errIG := f.Get(account.PlatformInstagram)
	assert.NoError(t, errIG)

	_, errTT := f.Get(account.PlatformTikTok)
	assert.NoError(t, errTT)
}
