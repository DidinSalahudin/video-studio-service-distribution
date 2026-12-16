package meta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
)

var (
	ErrExchangeCodeFailed = errors.New("meta api: failed to exchange authorization code")
	ErrAccountDiscovery   = errors.New("meta api: failed to discover account information")
	ErrPublishFailed      = errors.New("meta api: failed to publish video")
)

const (
	metaGraphBaseURL = "https://graph.facebook.com/v19.0"
	metaOAuthURL     = "https://www.facebook.com/v19.0/dialog/oauth"
)

var _ publisher.Publisher = (*MetaPublisher)(nil)

type MetaPublisher struct {
	appID       string
	appSecret   string
	defaultURI  string
	platform    account.Platform
	httpClient  *http.Client
	graphAPIURL string
	dialogURL   string
}

func NewMetaPublisher(appID, appSecret, defaultURI string, platform account.Platform, httpClient *http.Client) *MetaPublisher {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 300 * time.Second}
	}
	return &MetaPublisher{
		appID:       appID,
		appSecret:   appSecret,
		defaultURI:  defaultURI,
		platform:    platform,
		httpClient:  httpClient,
		graphAPIURL: metaGraphBaseURL,
		dialogURL:   metaOAuthURL,
	}
}

func (p *MetaPublisher) Platform() account.Platform {
	return p.platform
}

func (p *MetaPublisher) GetAuthURL(stateToken, redirectURL string) (string, error) {
	if p.appID == "" {
		return "", errors.New("meta oauth: app_id is required")
	}

	redir := redirectURL
	if redir == "" {
		redir = p.defaultURI
	}

	scopes := []string{
		"pages_show_list",
		"pages_read_engagement",
		"pages_manage_posts",
		"publish_video",
	}
	if p.platform == account.PlatformInstagram {
		scopes = append(scopes, "instagram_basic", "instagram_content_publish")
	}

	q := url.Values{}
	q.Set("client_id", p.appID)
	q.Set("redirect_uri", redir)
	q.Set("state", stateToken)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(scopes, ","))

	return fmt.Sprintf("%s?%s", p.dialogURL, q.Encode()), nil
}

type metaTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"` // in seconds (typically 5184000 = 60 days for long-lived)
}

type metaAccountsResponse struct {
	Data []struct {
		ID                      string `json:"id"`
		Name                    string `json:"name"`
		AccessToken             string `json:"access_token"`
		InstagramBusinessAccount *struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"instagram_business_account,omitempty"`
	} `json:"data"`
}

type metaMeResponse struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Picture *struct {
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
	} `json:"picture,omitempty"`
}

func (p *MetaPublisher) ExchangeCode(ctx context.Context, code, redirectURL string) (*publisher.TokenResult, error) {
	if p.appID == "" || p.appSecret == "" {
		return nil, errors.New("meta oauth: app_id and app_secret are required")
	}
	redir := redirectURL
	if redir == "" {
		redir = p.defaultURI
	}

	// 1. Exchange code for short-lived access token
	tokenEndpoint := fmt.Sprintf("%s/oauth/access_token", p.graphAPIURL)
	q := url.Values{}
	q.Set("client_id", p.appID)
	q.Set("client_secret", p.appSecret)
	q.Set("redirect_uri", redir)
	q.Set("code", code)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?%s", tokenEndpoint, q.Encode()), nil)
	if err != nil {
		return nil, fmt.Errorf("create token request: %w", err)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read token response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d - %s", ErrExchangeCodeFailed, resp.StatusCode, string(respBody))
	}

	var tokenResp metaTokenResponse
	if err := json.Unmarshal(respBody, &tokenResp); err != nil {
		return nil, fmt.Errorf("unmarshal token response: %w", err)
	}

	// 2. Discover user/page/IG account info
	return p.discoverAccount(ctx, tokenResp.AccessToken, tokenResp.ExpiresIn)
}

func (p *MetaPublisher) discoverAccount(ctx context.Context, accessToken string, expiresIn int64) (*publisher.TokenResult, error) {
	// First probe /me
	meURL := fmt.Sprintf("%s/me?fields=id,name,picture&access_token=%s", p.graphAPIURL, url.QueryEscape(accessToken))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, meURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create me request: %w", err)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute me request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var meResp metaMeResponse
	if err := json.NewDecoder(resp.Body).Decode(&meResp); err != nil {
		return nil, fmt.Errorf("decode me response: %w", err)
	}

	var avatarURL *string
	if meResp.Picture != nil && meResp.Picture.Data.URL != "" {
		avatarURL = &meResp.Picture.Data.URL
	}

	accountID := meResp.ID
	accountName := meResp.Name

	// If Instagram or page specific, probe /me/accounts
	accURL := fmt.Sprintf("%s/me/accounts?fields=id,name,access_token,instagram_business_account{id,username}&access_token=%s", p.graphAPIURL, url.QueryEscape(accessToken))
	accReq, err := http.NewRequestWithContext(ctx, http.MethodGet, accURL, nil)
	if err == nil {
		if accResp, err := p.httpClient.Do(accReq); err == nil {
			defer func() { _ = accResp.Body.Close() }()
			var accountsResp metaAccountsResponse
			if err := json.NewDecoder(accResp.Body).Decode(&accountsResp); err == nil && len(accountsResp.Data) > 0 {
				if p.platform == account.PlatformInstagram {
					for _, page := range accountsResp.Data {
						if page.InstagramBusinessAccount != nil {
							accountID = page.InstagramBusinessAccount.ID
							accountName = page.InstagramBusinessAccount.Username
							break
						}
					}
				} else {
					// Facebook Page
					accountID = accountsResp.Data[0].ID
					accountName = accountsResp.Data[0].Name
					if accountsResp.Data[0].AccessToken != "" {
						accessToken = accountsResp.Data[0].AccessToken
					}
				}
			}
		}
	}

	expiresDuration := time.Duration(expiresIn) * time.Second
	if expiresDuration <= 0 {
		expiresDuration = 60 * 24 * time.Hour // Default 60 days for Meta long-lived tokens
	}

	return &publisher.TokenResult{
		AccessToken:       accessToken,
		RefreshToken:      accessToken, // Meta uses long-lived access token as refresh token
		ExpiresIn:         expiresDuration,
		PlatformAccountID: accountID,
		AccountName:       accountName,
		AvatarURL:         avatarURL,
		Scopes:            []string{"pages_manage_posts", "publish_video"},
	}, nil
}

func (p *MetaPublisher) RefreshToken(ctx context.Context, refreshToken string) (*publisher.TokenResult, error) {
	if p.appID == "" || p.appSecret == "" {
		return nil, errors.New("meta oauth: app_id and app_secret are required")
	}

	refreshURL := fmt.Sprintf("%s/oauth/access_token", p.graphAPIURL)
	q := url.Values{}
	q.Set("grant_type", "fb_exchange_token")
	q.Set("client_id", p.appID)
	q.Set("client_secret", p.appSecret)
	q.Set("fb_exchange_token", refreshToken)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?%s", refreshURL, q.Encode()), nil)
	if err != nil {
		return nil, fmt.Errorf("create refresh request: %w", err)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute token refresh: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read refresh response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("meta token refresh failed: HTTP %d - %s", resp.StatusCode, string(respBody))
	}

	var tokenResp metaTokenResponse
	if err := json.Unmarshal(respBody, &tokenResp); err != nil {
		return nil, fmt.Errorf("unmarshal refresh response: %w", err)
	}

	expiresDuration := time.Duration(tokenResp.ExpiresIn) * time.Second
	if expiresDuration <= 0 {
		expiresDuration = 60 * 24 * time.Hour
	}

	return &publisher.TokenResult{
		AccessToken:  tokenResp.AccessToken,
		RefreshToken: tokenResp.AccessToken,
		ExpiresIn:    expiresDuration,
	}, nil
}

type metaPublishVideoResponse struct {
	ID string `json:"id"`
}

func (p *MetaPublisher) PublishVideo(ctx context.Context, req publisher.PublishVideoRequest) (*publisher.PublishVideoResult, error) {
	if req.AccessToken == "" {
		return nil, errors.New("meta publisher: access_token is required")
	}
	if req.VideoReader == nil {
		return nil, errors.New("meta publisher: video reader cannot be nil")
	}

	// Prepare multipart video upload
	bodyBuf := &bytes.Buffer{}
	writer := multipart.NewWriter(bodyBuf)

	_ = writer.WriteField("title", req.Title)
	_ = writer.WriteField("description", req.Description)

	part, err := writer.CreateFormFile("source", "video.mp4")
	if err != nil {
		return nil, fmt.Errorf("create form file: %w", err)
	}

	if _, err := io.Copy(part, req.VideoReader); err != nil {
		return nil, fmt.Errorf("copy video stream to form: %w", err)
	}

	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close multipart writer: %w", err)
	}

	uploadURL := fmt.Sprintf("%s/me/videos", p.graphAPIURL)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, bodyBuf)
	if err != nil {
		return nil, fmt.Errorf("create upload request: %w", err)
	}

	httpReq.Header.Set("Authorization", "Bearer "+req.AccessToken)
	httpReq.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("execute video upload: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read upload response: %w", err)
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("%w: HTTP %d - %s", ErrPublishFailed, resp.StatusCode, string(respBody))
	}

	var pubResp metaPublishVideoResponse
	if err := json.Unmarshal(respBody, &pubResp); err != nil {
		return nil, fmt.Errorf("unmarshal upload response: %w", err)
	}

	postURL := fmt.Sprintf("https://facebook.com/%s", pubResp.ID)
	if p.platform == account.PlatformInstagram {
		postURL = fmt.Sprintf("https://instagram.com/reel/%s", pubResp.ID)
	}

	return &publisher.PublishVideoResult{
		PlatformPostID:  pubResp.ID,
		PlatformPostURL: postURL,
		PublishedAt:     time.Now(),
	}, nil
}
