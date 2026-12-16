package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
)

var (
	ErrInitiateUploadFailed = errors.New("youtube api: failed to initiate resumable upload session")
	ErrVideoUploadFailed    = errors.New("youtube api: failed to upload video stream")
)

const (
	youtubeResumableInitiateURL = "https://www.googleapis.com/upload/youtube/v3/videos?uploadType=resumable&part=snippet,status"
	youtubeMaxTitleRunes        = 100
)

type VideoUploader struct {
	httpClient *http.Client
}

func NewVideoUploader(httpClient *http.Client) *VideoUploader {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 300 * time.Second} // 5 minutes timeout for video streaming
	}
	return &VideoUploader{httpClient: httpClient}
}

type videoMetadataPayload struct {
	Snippet videoSnippetPayload `json:"snippet"`
	Status  videoStatusPayload  `json:"status"`
}

type videoSnippetPayload struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Tags        []string `json:"tags,omitempty"`
	CategoryID  string   `json:"categoryId,omitempty"`
}

type videoStatusPayload struct {
	PrivacyStatus           string `json:"privacyStatus"`
	SelfDeclaredMadeForKids bool   `json:"selfDeclaredMadeForKids"`
}

type youtubeVideoInsertResponse struct {
	ID string `json:"id"`
}

func sanitizeYouTubeTags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	cleaned := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, tag := range raw {
		t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(tag), "#"))
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		cleaned = append(cleaned, t)
	}
	return cleaned
}

func formatYouTubeTitle(title, desc string, isShorts bool) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Video Clip"
	}
	const shortsSuffix = " #shorts"
	needShortsSuffix := isShorts &&
		!strings.Contains(strings.ToLower(title), "#shorts") &&
		!strings.Contains(strings.ToLower(desc), "#shorts")

	if needShortsSuffix {
		maxBase := youtubeMaxTitleRunes - len([]rune(shortsSuffix))
		runes := []rune(title)
		if len(runes) > maxBase {
			title = strings.TrimSpace(string(runes[:maxBase]))
		}
		return title + shortsSuffix
	}

	runes := []rune(title)
	if len(runes) > youtubeMaxTitleRunes {
		return strings.TrimSpace(string(runes[:youtubeMaxTitleRunes]))
	}
	return title
}

// UploadVideo executes a resumable chunked streaming upload to YouTube.
func (u *VideoUploader) UploadVideo(ctx context.Context, req publisher.PublishVideoRequest) (*publisher.PublishVideoResult, error) {
	if req.AccessToken == "" {
		return nil, errors.New("youtube uploader: access_token is required")
	}
	if req.VideoReader == nil {
		return nil, errors.New("youtube uploader: video reader cannot be nil")
	}

	desc := strings.TrimSpace(req.Description)
	title := formatYouTubeTitle(req.Title, desc, req.IsShorts)

	privacy := "public"
	categoryID := "22" // 22 = People & Blogs default
	madeForKids := false

	if req.Config != nil {
		if p, ok := req.Config["privacy"].(string); ok && p != "" {
			privacy = strings.ToLower(p)
		}
		if c, ok := req.Config["category_id"].(string); ok && c != "" {
			categoryID = c
		}
		if m, ok := req.Config["made_for_kids"].(bool); ok {
			madeForKids = m
		}
	}

	metadata := videoMetadataPayload{
		Snippet: videoSnippetPayload{
			Title:       title,
			Description: desc,
			Tags:        sanitizeYouTubeTags(req.Hashtags),
			CategoryID:  categoryID,
		},
		Status: videoStatusPayload{
			PrivacyStatus:           privacy,
			SelfDeclaredMadeForKids: madeForKids,
		},
	}

	// 1. Initiate Resumable Upload Session
	uploadURL, err := u.initiateSession(ctx, req.AccessToken, req.VideoSizeBytes, req.ContentType, metadata)
	if err != nil {
		return nil, fmt.Errorf("initiate upload session: %w", err)
	}

	// 2. Stream Video Binary
	videoID, err := u.streamVideo(ctx, uploadURL, req.AccessToken, req.VideoReader, req.VideoSizeBytes, req.ContentType)
	if err != nil {
		return nil, fmt.Errorf("stream video binary: %w", err)
	}

	postURL := fmt.Sprintf("https://www.youtube.com/watch?v=%s", videoID)
	if req.IsShorts {
		postURL = fmt.Sprintf("https://youtube.com/shorts/%s", videoID)
	}

	return &publisher.PublishVideoResult{
		PlatformPostID:  videoID,
		PlatformPostURL: postURL,
		PublishedAt:     time.Now(),
	}, nil
}

func (u *VideoUploader) initiateSession(
	ctx context.Context,
	accessToken string,
	contentLength int64,
	contentType string,
	metadata videoMetadataPayload,
) (string, error) {
	bodyBytes, err := json.Marshal(metadata)
	if err != nil {
		return "", fmt.Errorf("marshal metadata: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, youtubeResumableInitiateURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("create initiate request: %w", err)
	}

	if contentType == "" {
		contentType = "video/mp4"
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(contentLength, 10))
	req.Header.Set("X-Upload-Content-Type", contentType)

	resp, err := u.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("execute initiate request: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("%w: HTTP %d - %s", ErrInitiateUploadFailed, resp.StatusCode, string(respBody))
	}

	uploadURL := resp.Header.Get("Location")
	if uploadURL == "" {
		return "", fmt.Errorf("%w: missing Location header in response", ErrInitiateUploadFailed)
	}

	return uploadURL, nil
}

func (u *VideoUploader) streamVideo(
	ctx context.Context,
	uploadURL string,
	accessToken string,
	reader io.Reader,
	contentLength int64,
	contentType string,
) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, reader)
	if err != nil {
		return "", fmt.Errorf("create stream request: %w", err)
	}

	if contentType == "" {
		contentType = "video/mp4"
	}

	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", contentType)
	if contentLength > 0 {
		req.ContentLength = contentLength
	}

	resp, err := u.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("execute stream put: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read stream response: %w", err)
	}

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("%w: HTTP %d - %s", ErrVideoUploadFailed, resp.StatusCode, string(respBody))
	}

	var insertResp youtubeVideoInsertResponse
	if err := json.Unmarshal(respBody, &insertResp); err != nil {
		return "", fmt.Errorf("unmarshal video response: %w", err)
	}

	if insertResp.ID == "" {
		return "", fmt.Errorf("%w: missing video id in response", ErrVideoUploadFailed)
	}

	return insertResp.ID, nil
}
