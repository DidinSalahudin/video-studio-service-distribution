package account_test

import (
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/stretchr/testify/assert"
)

func TestParsePlatform(t *testing.T) {
	tests := []struct {
		input    string
		expected account.Platform
		err      bool
	}{
		{"YOUTUBE", account.PlatformYouTube, false},
		{"youtube", account.PlatformYouTube, false},
		{"YouTube ", account.PlatformYouTube, false},
		{"facebook", account.PlatformFacebook, false},
		{"instagram", account.PlatformInstagram, false},
		{"tiktok", account.PlatformTikTok, false},
		{"twitter", "", true},
		{"unknown", "", true},
		{"", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			p, err := account.ParsePlatform(tt.input)
			if tt.err {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, p)
			}
		})
	}
}

func TestSocialAccount_IsTokenExpired(t *testing.T) {
	t.Run("nil expires at returns false", func(t *testing.T) {
		acc := account.SocialAccount{TokenExpiresAt: nil}
		assert.False(t, acc.IsTokenExpired(5*time.Minute))
	})

	t.Run("past expiration returns true", func(t *testing.T) {
		past := time.Now().Add(-10 * time.Minute)
		acc := account.SocialAccount{TokenExpiresAt: &past}
		assert.True(t, acc.IsTokenExpired(5*time.Minute))
	})

	t.Run("within buffer returns true", func(t *testing.T) {
		in3Min := time.Now().Add(3 * time.Minute)
		acc := account.SocialAccount{TokenExpiresAt: &in3Min}
		assert.True(t, acc.IsTokenExpired(5*time.Minute))
	})

	t.Run("far future returns false", func(t *testing.T) {
		in1Hour := time.Now().Add(1 * time.Hour)
		acc := account.SocialAccount{TokenExpiresAt: &in1Hour}
		assert.False(t, acc.IsTokenExpired(5*time.Minute))
	})
}

func TestOAuthState_IsExpired(t *testing.T) {
	t.Run("future state not expired", func(t *testing.T) {
		state := account.OAuthState{ExpiresAt: time.Now().Add(10 * time.Minute)}
		assert.False(t, state.IsExpired())
	})

	t.Run("past state is expired", func(t *testing.T) {
		state := account.OAuthState{ExpiresAt: time.Now().Add(-1 * time.Minute)}
		assert.True(t, state.IsExpired())
	})
}
