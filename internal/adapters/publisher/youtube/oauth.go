package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
)

var (
	ErrExchangeCodeFailed   = errors.New("youtube oauth: failed to exchange authorization code")
	ErrRefreshTokenFailed   = errors.New("youtube oauth: failed to refresh token")
	ErrFetchChannelFailed   = errors.New("youtube api: failed to fetch channel information")
	ErrNoChannelFound       = errors.New("youtube api: no youtube channel found for this google account")
)

const (
	googleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL    = "https://oauth2.googleapis.com/token"
	youtubeChannelURL = "https://www.googleapis.com/youtube/v3/channels"
)

type OAuthClient struct {
	clientID     string
	clientSecret string
	defaultURI   string
	httpClient   *http.Client
}

func NewOAuthClient(clientID, clientSecret, defaultURI string, httpClient *http.Client) *OAuthClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &OAuthClient{
		clientID:     strings.TrimSpace(clientID),
		clientSecret: strings.TrimSpace(clientSecret),
		defaultURI:   strings.TrimSpace(defaultURI),
		httpClient:   httpClient,
	}
}

// GetAuthURL generates the Google OAuth 2.0 consent screen URL.
func (c *OAuthClient) GetAuthURL(stateToken, redirectURL string) (string, error) {
	if c.clientID == "" {
		return "", errors.New("youtube oauth: client_id is not configured")
	}

	targetRedirectURI := redirectURL
	if targetRedirectURI == "" {
		targetRedirectURI = c.defaultURI
	}

	params := url.Values{}
	params.Set("client_id", c.clientID)
	params.Set("redirect_uri", targetRedirectURI)
	params.Set("response_type", "code")
	params.Set("scope", "https://www.googleapis.com/auth/youtube.upload https://www.googleapis.com/auth/youtube.readonly https://www.googleapis.com/auth/userinfo.profile")
	params.Set("access_type", "offline")
	params.Set("prompt", "consent")
	params.Set("state", stateToken)

	return fmt.Sprintf("%s?%s", googleAuthURL, params.Encode()), nil
}

type googleTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// ExchangeCode exchanges an authorization code for an access token and refresh token, and fetches channel metadata.
func (c *OAuthClient) ExchangeCode(ctx context.Context, code, redirectURL string) (*publisher.TokenResult, error) {
	targetRedirectURI := redirectURL
	if targetRedirectURI == "" {
		targetRedirectURI = c.defaultURI
	}

	form := url.Values{}
	form.Set("client_id", c.clientID)
	form.Set("client_secret", c.clientSecret)
	form.Set("code", code)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", targetRedirectURI)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute token exchange: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read token response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d - %s", ErrExchangeCodeFailed, resp.StatusCode, string(bodyBytes))
	}

	var tokenResp googleTokenResponse
	if err := json.Unmarshal(bodyBytes, &tokenResp); err != nil {
		return nil, fmt.Errorf("unmarshal token response: %w", err)
	}

	if tokenResp.AccessToken == "" {
		return nil, fmt.Errorf("%w: missing access_token in response", ErrExchangeCodeFailed)
	}

	// Fetch Channel Metadata
	channelID, channelTitle, avatarURL, err := c.fetchChannelInfo(ctx, tokenResp.AccessToken)
	if err != nil {
		return nil, fmt.Errorf("fetch channel metadata: %w", err)
	}

	scopes := strings.Split(tokenResp.Scope, " ")

	return &publisher.TokenResult{
		AccessToken:       tokenResp.AccessToken,
		RefreshToken:      tokenResp.RefreshToken,
		ExpiresIn:         time.Duration(tokenResp.ExpiresIn) * time.Second,
		PlatformAccountID: channelID,
		AccountName:       channelTitle,
		AvatarURL:         avatarURL,
		Scopes:            scopes,
	}, nil
}

// RefreshToken requests a new access token using an existing refresh token.
func (c *OAuthClient) RefreshToken(ctx context.Context, refreshToken string) (*publisher.TokenResult, error) {
	if refreshToken == "" {
		return nil, errors.New("youtube oauth: refresh_token is required")
	}

	form := url.Values{}
	form.Set("client_id", c.clientID)
	form.Set("client_secret", c.clientSecret)
	form.Set("refresh_token", refreshToken)
	form.Set("grant_type", "refresh_token")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute token refresh: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read refresh response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d - %s", ErrRefreshTokenFailed, resp.StatusCode, string(bodyBytes))
	}

	var tokenResp googleTokenResponse
	if err := json.Unmarshal(bodyBytes, &tokenResp); err != nil {
		return nil, fmt.Errorf("unmarshal refresh response: %w", err)
	}

	scopes := strings.Split(tokenResp.Scope, " ")
	newRefreshToken := tokenResp.RefreshToken
	if newRefreshToken == "" {
		newRefreshToken = refreshToken // Retain existing refresh token if not returned
	}

	return &publisher.TokenResult{
		AccessToken:  tokenResp.AccessToken,
		RefreshToken: newRefreshToken,
		ExpiresIn:    time.Duration(tokenResp.ExpiresIn) * time.Second,
		Scopes:       scopes,
	}, nil
}

type youtubeChannelListResponse struct {
	Items []struct {
		ID      string `json:"id"`
		Snippet struct {
			Title      string `json:"title"`
			Thumbnails struct {
				Default struct {
					URL string `json:"url"`
				} `json:"default"`
			} `json:"thumbnails"`
		} `json:"snippet"`
	} `json:"items"`
}

func (c *OAuthClient) fetchChannelInfo(ctx context.Context, accessToken string) (string, string, *string, error) {
	reqURL := fmt.Sprintf("%s?part=snippet&mine=true", youtubeChannelURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", "", nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", "", nil, fmt.Errorf("request channels: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", "", nil, fmt.Errorf("%w: HTTP %d - %s", ErrFetchChannelFailed, resp.StatusCode, string(body))
	}

	var listResp youtubeChannelListResponse
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		return "", "", nil, fmt.Errorf("decode channels response: %w", err)
	}

	if len(listResp.Items) == 0 {
		return "", "", nil, ErrNoChannelFound
	}

	item := listResp.Items[0]
	channelID := item.ID
	channelTitle := item.Snippet.Title
	var avatarURL *string
	if item.Snippet.Thumbnails.Default.URL != "" {
		u := item.Snippet.Thumbnails.Default.URL
		avatarURL = &u
	}

	return channelID, channelTitle, avatarURL, nil
}
