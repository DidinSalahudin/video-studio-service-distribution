package tiktok

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
)

var (
	ErrExchangeCodeFailed = errors.New("tiktok api: failed to exchange authorization code")
	ErrRefreshTokenFailed = errors.New("tiktok api: failed to refresh token")
	ErrPublishInitFailed  = errors.New("tiktok api: failed to initialize video post")
	ErrVideoUploadFailed  = errors.New("tiktok api: failed to upload video binary")
)

const (
	tiktokAuthBaseURL  = "https://www.tiktok.com/v2/auth/authorize/"
	tiktokTokenURL     = "https://open.tiktokapis.com/v2/oauth/token/"
	tiktokUserInfoURL  = "https://open.tiktokapis.com/v2/user/info/"
	tiktokPublishURL   = "https://open.tiktokapis.com/v2/post/publish/video/init/"
)

var _ publisher.Publisher = (*TikTokPublisher)(nil)

type TikTokPublisher struct {
	clientKey    string
	clientSecret string
	defaultURI   string
	httpClient   *http.Client
}

func NewTikTokPublisher(clientKey, clientSecret, defaultURI string, httpClient *http.Client) *TikTokPublisher {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 300 * time.Second}
	}
	return &TikTokPublisher{
		clientKey:    clientKey,
		clientSecret: clientSecret,
		defaultURI:   defaultURI,
		httpClient:   httpClient,
	}
}

func (p *TikTokPublisher) Platform() account.Platform {
	return account.PlatformTikTok
}

func (p *TikTokPublisher) GetAuthURL(stateToken, redirectURL string) (string, error) {
	if p.clientKey == "" {
		return "", errors.New("tiktok oauth: client_key is required")
	}

	redir := redirectURL
	if redir == "" {
		redir = p.defaultURI
	}

	scopes := "user.info.basic,video.upload,video.publish"

	q := url.Values{}
	q.Set("client_key", p.clientKey)
	q.Set("scope", scopes)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redir)
	q.Set("state", stateToken)

	return fmt.Sprintf("%s?%s", tiktokAuthBaseURL, q.Encode()), nil
}

type tikTokTokenResponse struct {
	Data struct {
		OpenID           string `json:"open_id"`
		Scope            string `json:"scope"`
		AccessToken      string `json:"access_token"`
		ExpiresIn        int64  `json:"expires_in"`
		RefreshToken     string `json:"refresh_token"`
		RefreshExpiresIn int64  `json:"refresh_expires_in"`
		TokenType        string `json:"token_type"`
	} `json:"data"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type tikTokUserInfoResponse struct {
	Data struct {
		User struct {
			OpenID      string `json:"open_id"`
			UnionID     string `json:"union_id"`
			AvatarURL   string `json:"avatar_url"`
			DisplayName string `json:"display_name"`
		} `json:"user"`
	} `json:"data"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (p *TikTokPublisher) ExchangeCode(ctx context.Context, code, redirectURL string) (*publisher.TokenResult, error) {
	if p.clientKey == "" || p.clientSecret == "" {
		return nil, errors.New("tiktok oauth: client_key and client_secret are required")
	}
	redir := redirectURL
	if redir == "" {
		redir = p.defaultURI
	}

	form := url.Values{}
	form.Set("client_key", p.clientKey)
	form.Set("client_secret", p.clientSecret)
	form.Set("code", code)
	form.Set("grant_type", "authorization_code")
	form.Set("redirect_uri", redir)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tiktokTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cache-Control", "no-cache")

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

	var tokenResp tikTokTokenResponse
	if err := json.Unmarshal(respBody, &tokenResp); err != nil {
		return nil, fmt.Errorf("unmarshal token response: %w", err)
	}

	if tokenResp.Error.Code != "" && tokenResp.Error.Code != "ok" {
		return nil, fmt.Errorf("%w: %s (%s)", ErrExchangeCodeFailed, tokenResp.Error.Message, tokenResp.Error.Code)
	}

	// 2. Probe user info
	userName, avatarURL := p.probeUserInfo(ctx, tokenResp.Data.AccessToken)
	if userName == "" {
		userName = "TikTok Creator"
	}

	return &publisher.TokenResult{
		AccessToken:       tokenResp.Data.AccessToken,
		RefreshToken:      tokenResp.Data.RefreshToken,
		ExpiresIn:         time.Duration(tokenResp.Data.ExpiresIn) * time.Second,
		PlatformAccountID: tokenResp.Data.OpenID,
		AccountName:       userName,
		AvatarURL:         avatarURL,
		Scopes:            strings.Split(tokenResp.Data.Scope, ","),
	}, nil
}

func (p *TikTokPublisher) probeUserInfo(ctx context.Context, accessToken string) (string, *string) {
	reqURL := fmt.Sprintf("%s?fields=open_id,display_name,avatar_url", tiktokUserInfoURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", nil
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", nil
	}
	defer func() { _ = resp.Body.Close() }()

	var userInfoResp tikTokUserInfoResponse
	if err := json.NewDecoder(resp.Body).Decode(&userInfoResp); err != nil {
		return "", nil
	}

	var avatar *string
	if userInfoResp.Data.User.AvatarURL != "" {
		avatar = &userInfoResp.Data.User.AvatarURL
	}
	return userInfoResp.Data.User.DisplayName, avatar
}

func (p *TikTokPublisher) RefreshToken(ctx context.Context, refreshToken string) (*publisher.TokenResult, error) {
	if p.clientKey == "" || p.clientSecret == "" {
		return nil, errors.New("tiktok oauth: client_key and client_secret are required")
	}

	form := url.Values{}
	form.Set("client_key", p.clientKey)
	form.Set("client_secret", p.clientSecret)
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tiktokTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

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
		return nil, fmt.Errorf("%w: HTTP %d - %s", ErrRefreshTokenFailed, resp.StatusCode, string(respBody))
	}

	var tokenResp tikTokTokenResponse
	if err := json.Unmarshal(respBody, &tokenResp); err != nil {
		return nil, fmt.Errorf("unmarshal refresh response: %w", err)
	}

	if tokenResp.Error.Code != "" && tokenResp.Error.Code != "ok" {
		return nil, fmt.Errorf("%w: %s (%s)", ErrRefreshTokenFailed, tokenResp.Error.Message, tokenResp.Error.Code)
	}

	return &publisher.TokenResult{
		AccessToken:       tokenResp.Data.AccessToken,
		RefreshToken:      tokenResp.Data.RefreshToken,
		ExpiresIn:         time.Duration(tokenResp.Data.ExpiresIn) * time.Second,
		PlatformAccountID: tokenResp.Data.OpenID,
	}, nil
}

type tikTokPublishInitRequest struct {
	PostInfo struct {
		Title                  string `json:"title"`
		PrivacyLevel           string `json:"privacy_level"`
		DisableDuet            bool   `json:"disable_duet"`
		DisableComment         bool   `json:"disable_comment"`
		DisableStitch          bool   `json:"disable_stitch"`
		VideoCoverTimestampMs  int    `json:"video_cover_timestamp_ms"`
	} `json:"post_info"`
	SourceInfo struct {
		Source          string `json:"source"`
		VideoSize       int64  `json:"video_size"`
		ChunkSize       int64  `json:"chunk_size"`
		TotalChunkCount int    `json:"total_chunk_count"`
	} `json:"source_info"`
}

type tikTokPublishInitResponse struct {
	Data struct {
		PublishID string `json:"publish_id"`
		UploadURL string `json:"upload_url"`
	} `json:"data"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (p *TikTokPublisher) PublishVideo(ctx context.Context, req publisher.PublishVideoRequest) (*publisher.PublishVideoResult, error) {
	if req.AccessToken == "" {
		return nil, errors.New("tiktok publisher: access_token is required")
	}
	if req.VideoReader == nil {
		return nil, errors.New("tiktok publisher: video reader cannot be nil")
	}

	// 1. Initialize Publish Session
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "TikTok Video"
	}
	if len(req.Hashtags) > 0 {
		var tags []string
		for _, t := range req.Hashtags {
			if !strings.HasPrefix(t, "#") {
				t = "#" + t
			}
			tags = append(tags, t)
		}
		title = fmt.Sprintf("%s %s", title, strings.Join(tags, " "))
	}

	privacyLevel := "PUBLIC_TO_EVERYONE"
	if req.Config != nil {
		if priv, ok := req.Config["privacy_level"].(string); ok && priv != "" {
			privacyLevel = priv
		}
	}

	initReqBody := tikTokPublishInitRequest{}
	initReqBody.PostInfo.Title = title
	initReqBody.PostInfo.PrivacyLevel = privacyLevel
	initReqBody.PostInfo.VideoCoverTimestampMs = 1000

	videoSize := req.VideoSizeBytes
	if videoSize <= 0 {
		videoSize = 10 * 1024 * 1024 // Default fallback
	}
	initReqBody.SourceInfo.Source = "FILE_UPLOAD"
	initReqBody.SourceInfo.VideoSize = videoSize
	initReqBody.SourceInfo.ChunkSize = videoSize
	initReqBody.SourceInfo.TotalChunkCount = 1

	bodyBytes, err := json.Marshal(initReqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal init request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, tiktokPublishURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create init request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+req.AccessToken)
	httpReq.Header.Set("Content-Type", "application/json; charset=UTF-8")

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("execute init request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read init response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d - %s", ErrPublishInitFailed, resp.StatusCode, string(respBody))
	}

	var initResp tikTokPublishInitResponse
	if err := json.Unmarshal(respBody, &initResp); err != nil {
		return nil, fmt.Errorf("unmarshal init response: %w", err)
	}

	if initResp.Error.Code != "" && initResp.Error.Code != "ok" {
		return nil, fmt.Errorf("%w: %s (%s)", ErrPublishInitFailed, initResp.Error.Message, initResp.Error.Code)
	}

	// 2. Upload video binary to upload_url
	if initResp.Data.UploadURL != "" {
		uploadReq, err := http.NewRequestWithContext(ctx, http.MethodPut, initResp.Data.UploadURL, req.VideoReader)
		if err != nil {
			return nil, fmt.Errorf("create binary upload request: %w", err)
		}

		contentType := req.ContentType
		if contentType == "" {
			contentType = "video/mp4"
		}
		uploadReq.Header.Set("Content-Type", contentType)
		uploadReq.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", videoSize-1, videoSize))
		uploadReq.ContentLength = videoSize

		uploadResp, err := p.httpClient.Do(uploadReq)
		if err != nil {
			return nil, fmt.Errorf("execute binary upload: %w", err)
		}
		defer func() { _ = uploadResp.Body.Close() }()

		if uploadResp.StatusCode != http.StatusOK && uploadResp.StatusCode != http.StatusCreated && uploadResp.StatusCode != http.StatusNoContent && uploadResp.StatusCode != http.StatusPartialContent {
			upBody, _ := io.ReadAll(uploadResp.Body)
			return nil, fmt.Errorf("%w: HTTP %d - %s", ErrVideoUploadFailed, uploadResp.StatusCode, string(upBody))
		}
	}

	postURL := fmt.Sprintf("https://www.tiktok.com/@creator/video/%s", initResp.Data.PublishID)
	return &publisher.PublishVideoResult{
		PlatformPostID:  initResp.Data.PublishID,
		PlatformPostURL: postURL,
		PublishedAt:     time.Now(),
	}, nil
}
