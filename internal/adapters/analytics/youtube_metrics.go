package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultYouTubeVideosURL = "https://www.googleapis.com/youtube/v3/videos"

type YouTubeMetricsFetcher struct {
	baseURL    string
	httpClient *http.Client
}

func NewYouTubeMetricsFetcher(baseURL string, httpClient *http.Client) *YouTubeMetricsFetcher {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		trimmed = defaultYouTubeVideosURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &YouTubeMetricsFetcher{
		baseURL:    trimmed,
		httpClient: httpClient,
	}
}

type youtubeVideosResponse struct {
	Items []struct {
		ID         string `json:"id"`
		Statistics struct {
			ViewCount     string `json:"viewCount"`
			LikeCount     string `json:"likeCount"`
			CommentCount  string `json:"commentCount"`
			FavoriteCount string `json:"favoriteCount"`
		} `json:"statistics"`
		ContentDetails struct {
			Duration string `json:"duration"`
		} `json:"contentDetails"`
		Status struct {
			PrivacyStatus string `json:"privacyStatus"`
			UploadStatus  string `json:"uploadStatus"`
		} `json:"status"`
	} `json:"items"`
}

type youtubeAPIErrorResponse struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Reason  string `json:"reason"`
			Domain  string `json:"domain"`
			Message string `json:"message"`
		} `json:"errors"`
	} `json:"error"`
}

func (f *YouTubeMetricsFetcher) FetchMetrics(ctx context.Context, accessToken, platformPostID string) (*MetricsResult, error) {
	postID := strings.TrimSpace(platformPostID)
	if postID == "" {
		return nil, fmt.Errorf("%w: empty platform post id", ErrVideoNotFound)
	}
	token := strings.TrimSpace(accessToken)
	if token == "" {
		return nil, fmt.Errorf("%w: missing access token", ErrUnauthorized)
	}

	params := url.Values{}
	params.Set("part", "statistics,contentDetails,status")
	params.Set("id", postID)
	reqURL := fmt.Sprintf("%s?%s", f.baseURL, params.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create youtube metrics request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: request youtube api: %v", ErrUpstreamAPI, err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: read youtube api response: %v", ErrUpstreamAPI, err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, classifyYouTubeHTTPError(resp.StatusCode, body)
	}

	var parsed youtubeVideosResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("%w: decode youtube videos json: %v", ErrUpstreamAPI, err)
	}
	if len(parsed.Items) == 0 {
		return nil, fmt.Errorf("%w: video %s returned 0 items", ErrVideoNotFound, postID)
	}

	item := parsed.Items[0]
	views := parseInt64OrZero(item.Statistics.ViewCount)
	likes := parseInt64OrZero(item.Statistics.LikeCount)
	comments := parseInt64OrZero(item.Statistics.CommentCount)

	rawMap := make(map[string]any)
	_ = json.Unmarshal(body, &rawMap)

	return &MetricsResult{
		Views:          views,
		Likes:          likes,
		Comments:       comments,
		Shares:         0,
		Saves:          0,
		EngagementRate: ComputeEngagementRate(views, likes, comments, 0),
		SyncStatus:     SyncStatusSynced,
		RawJSON:        rawMap,
	}, nil
}

func parseInt64OrZero(s string) int64 {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0
	}
	v, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func classifyYouTubeHTTPError(statusCode int, body []byte) error {
	var errResp youtubeAPIErrorResponse
	_ = json.Unmarshal(body, &errResp)
	msg := strings.TrimSpace(errResp.Error.Message)
	if msg == "" {
		msg = strings.TrimSpace(string(body))
	}

	switch statusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: HTTP 401 - %s", ErrUnauthorized, msg)
	case http.StatusForbidden:
		for _, item := range errResp.Error.Errors {
			if strings.EqualFold(item.Reason, "quotaExceeded") ||
				strings.EqualFold(item.Reason, "dailyLimitExceeded") ||
				strings.EqualFold(item.Reason, "rateLimitExceeded") {
				return fmt.Errorf("%w: %s", ErrQuotaExceeded, msg)
			}
		}
		if strings.Contains(strings.ToLower(msg), "quota") {
			return fmt.Errorf("%w: %s", ErrQuotaExceeded, msg)
		}
		return fmt.Errorf("%w: HTTP 403 - %s", ErrUnauthorized, msg)
	case http.StatusNotFound:
		return fmt.Errorf("%w: HTTP 404 - %s", ErrVideoNotFound, msg)
	default:
		return fmt.Errorf("%w: HTTP %d - %s", ErrUpstreamAPI, statusCode, msg)
	}
}
