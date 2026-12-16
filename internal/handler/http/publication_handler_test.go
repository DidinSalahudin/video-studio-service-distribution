package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	internalhttp "github.com/DidinSalahudin/service-distribution/internal/handler/http"
	"github.com/DidinSalahudin/service-distribution/internal/handler/http/middleware"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockPubStore struct {
	pubs    map[uuid.UUID]*publication.Publication
	targets map[uuid.UUID][]publication.PublicationTarget
	logs    map[uuid.UUID][]publication.PublicationLog
}

func (m *mockPubStore) CreatePublication(ctx context.Context, pub *publication.Publication, targets []publication.PublicationTarget) error {
	m.pubs[pub.ID] = pub
	m.targets[pub.ID] = targets
	return nil
}

func (m *mockPubStore) GetPublicationByID(ctx context.Context, wsID, id uuid.UUID) (*publication.Publication, error) {
	p, ok := m.pubs[id]
	if !ok || p.WorkspaceID != wsID {
		return nil, publication.ErrPublicationNotFound
	}
	return p, nil
}

func (m *mockPubStore) GetPublicationDetail(ctx context.Context, wsID, id uuid.UUID) (*publication.Publication, []publication.PublicationTarget, []publication.PublicationLog, error) {
	p, ok := m.pubs[id]
	if !ok || p.WorkspaceID != wsID {
		return nil, nil, nil, publication.ErrPublicationNotFound
	}
	return p, m.targets[id], m.logs[id], nil
}

func (m *mockPubStore) ListPublications(ctx context.Context, filter publication.PublicationFilter) ([]publication.Publication, int, error) {
	var list []publication.Publication
	for _, p := range m.pubs {
		if p.WorkspaceID == filter.WorkspaceID {
			list = append(list, *p)
		}
	}
	return list, len(list), nil
}

func (m *mockPubStore) ListSummariesByClipIDs(ctx context.Context, workspaceID uuid.UUID, clipIDs []uuid.UUID) (map[uuid.UUID]publication.ClipPublicationSummary, error) {
	wanted := make(map[uuid.UUID]struct{}, len(clipIDs))
	for _, cid := range clipIDs {
		wanted[cid] = struct{}{}
	}
	result := make(map[uuid.UUID]publication.ClipPublicationSummary)
	for _, p := range m.pubs {
		if p.WorkspaceID != workspaceID || p.Status == publication.StatusCancelled {
			continue
		}
		if _, ok := wanted[p.ClipID]; !ok {
			continue
		}
		summary := result[p.ClipID]
		summary.ClipID = p.ClipID
		for _, t := range m.targets[p.ID] {
			summary.Targets = append(summary.Targets, publication.ClipPublicationTargetSummary{
				PublicationID:   p.ID,
				TargetID:        t.ID,
				Platform:        t.Platform,
				Status:          t.Status,
				PlatformPostURL: t.PlatformPostURL,
				ScheduledAt:     p.ScheduledAt,
			})
		}
		result[p.ClipID] = summary
	}
	for cid, s := range result {
		publication.FinalizeClipSummary(&s)
		result[cid] = s
	}
	return result, nil
}

func (m *mockPubStore) UpdatePublicationStatus(ctx context.Context, id uuid.UUID, status publication.PublicationStatus) error {
	if p, ok := m.pubs[id]; ok {
		p.Status = status
	}
	return nil
}

func (m *mockPubStore) UpdatePublicationVideoURL(ctx context.Context, id uuid.UUID, videoURL string) error {
	if p, ok := m.pubs[id]; ok {
		v := videoURL
		p.VideoURL = &v
	}
	return nil
}

func (m *mockPubStore) UpdateTargetStatus(ctx context.Context, id uuid.UUID, status publication.TargetStatus, postID, postURL, errMessage *string) error {
	return nil
}

func (m *mockPubStore) DeletePublication(ctx context.Context, wsID, id uuid.UUID) error {
	delete(m.pubs, id)
	return nil
}

type mockAccountResolver struct {
	account  *account.SocialAccount
	accounts map[uuid.UUID]*account.SocialAccount
}

func (m *mockAccountResolver) GetAccountByID(ctx context.Context, wsID, id uuid.UUID) (*account.SocialAccount, error) {
	if m.accounts != nil {
		if acc, ok := m.accounts[id]; ok && acc.WorkspaceID == wsID {
			return acc, nil
		}
	}
	if m.account == nil || m.account.ID != id || m.account.WorkspaceID != wsID {
		return nil, account.ErrAccountNotFound
	}
	return m.account, nil
}

func TestPublicationHandler(t *testing.T) {
	jwtSecret := "test-secret-at-least-32-bytes-long!"
	wsID := uuid.New()
	otherWSID := uuid.New()
	token := generateJWT(jwtSecret, wsID)
	otherToken := generateJWT(jwtSecret, otherWSID)

	accID := uuid.New()
	igAccID := uuid.New()
	acc := &account.SocialAccount{
		ID:          accID,
		WorkspaceID: wsID,
		Platform:    account.PlatformYouTube,
	}
	igAcc := &account.SocialAccount{
		ID:          igAccID,
		WorkspaceID: wsID,
		Platform:    account.PlatformInstagram,
	}

	pubStore := &mockPubStore{
		pubs:    make(map[uuid.UUID]*publication.Publication),
		targets: make(map[uuid.UUID][]publication.PublicationTarget),
		logs:    make(map[uuid.UUID][]publication.PublicationLog),
	}
	accResolver := &mockAccountResolver{
		account: acc,
		accounts: map[uuid.UUID]*account.SocialAccount{
			accID:   acc,
			igAccID: igAcc,
		},
	}

	clipID := uuid.New()
	expectedResolvedURL := "http://localhost:19000/clips/ws-1/job-1/segment_0.mp4"
	cmsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Path, "/api/v1/clips/")
		assert.NotEmpty(t, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"id":         clipID.String(),
			"output_url": expectedResolvedURL,
		})
	}))
	defer cmsServer.Close()

	handler := internalhttp.NewPublicationHandler(pubStore, accResolver, nil).WithCMSBaseURL(cmsServer.URL)

	app := fiber.New()
	api := app.Group("/api/v1")
	api.Use(middleware.NewAuthMiddleware(jwtSecret))
	api.Get("/publications/by-clips", handler.GetByClips)
	api.Post("/publications/batch", handler.BatchCreatePublications)
	api.Post("/publications", handler.CreatePublication)
	api.Get("/publications", handler.ListPublications)
	api.Get("/publications/:id", handler.GetPublication)
	api.Post("/publications/:id/retry", handler.RetryPublication)
	api.Delete("/publications/:id", handler.CancelPublication)

	var createdPubID string

	t.Run("create publication resolves video_url and returns snake_case JSON", func(t *testing.T) {
		reqBody := internalhttp.CreatePublicationRequest{
			ClipID:      clipID,
			Title:       "Podcast Highlight #shorts",
			Description: "Episode 10",
			Hashtags:    []string{"shorts", "podcast"},
			Targets: []internalhttp.CreatePublicationTargetInput{
				{
					SocialAccountID: accID,
					PlatformSpecificConfig: map[string]interface{}{
						"privacy": "public",
					},
				},
			},
		}

		bodyBytes, _ := json.Marshal(reqBody)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications", bytes.NewReader(bodyBytes))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusAccepted, resp.StatusCode)
		assert.Equal(t, 1, len(pubStore.pubs))

		rawResp, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		var parsed struct {
			Data map[string]interface{} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rawResp, &parsed))
		assert.NotEmpty(t, parsed.Data["id"])
		assert.Equal(t, "Podcast Highlight #shorts", parsed.Data["title"])
		assert.Equal(t, "PROCESSING", parsed.Data["status"])
		assert.Equal(t, expectedResolvedURL, parsed.Data["video_url"])
		assert.NotEmpty(t, parsed.Data["created_at"])
		createdPubID = parsed.Data["id"].(string)
	})

	t.Run("list publications returns snake_case fields", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/publications", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		rawResp, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		var parsed struct {
			Data []map[string]interface{} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rawResp, &parsed))
		require.Len(t, parsed.Data, 1)
		assert.Equal(t, createdPubID, parsed.Data[0]["id"])
		assert.Equal(t, "Podcast Highlight #shorts", parsed.Data[0]["title"])
		assert.Equal(t, "PROCESSING", parsed.Data[0]["status"])
		assert.NotEmpty(t, parsed.Data[0]["created_at"])
	})

	t.Run("get publication detail returns snake_case publication and targets", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/publications/"+createdPubID, nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		rawResp, err := io.ReadAll(resp.Body)
		require.NoError(t, err)

		var parsed struct {
			Data struct {
				Publication map[string]interface{}   `json:"publication"`
				Targets     []map[string]interface{} `json:"targets"`
				Logs        []map[string]interface{} `json:"logs"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rawResp, &parsed))
		assert.Equal(t, createdPubID, parsed.Data.Publication["id"])
		require.Len(t, parsed.Data.Targets, 1)
		assert.NotEmpty(t, parsed.Data.Targets[0]["id"])
		assert.Equal(t, "YOUTUBE", parsed.Data.Targets[0]["platform"])
		assert.Equal(t, "PENDING", parsed.Data.Targets[0]["status"])
	})

	t.Run("retry publication backfills missing video_url from CMS Core", func(t *testing.T) {
		pubUUID, err := uuid.Parse(createdPubID)
		require.NoError(t, err)
		pubStore.pubs[pubUUID].VideoURL = nil
		pubStore.targets[pubUUID][0].Status = publication.TargetFailed

		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/"+createdPubID+"/retry", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusAccepted, resp.StatusCode)
		require.NotNil(t, pubStore.pubs[pubUUID].VideoURL)
		assert.Equal(t, expectedResolvedURL, *pubStore.pubs[pubUUID].VideoURL)
	})

	t.Run("by-clips returns empty map on empty query and is not caught by :id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/publications/by-clips", nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var parsed struct {
			Data map[string]publication.ClipPublicationSummary `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&parsed))
		assert.Empty(t, parsed.Data)
	})

	t.Run("by-clips computes mixed status, unpublished clips, and isolates workspaces", func(t *testing.T) {
		unpublishedClipID := uuid.New()
		mixedClipID := uuid.New()
		mixedPubID := uuid.New()
		ytURL := "https://youtube.com/shorts/abc"
		pubStore.pubs[mixedPubID] = &publication.Publication{
			ID:          mixedPubID,
			WorkspaceID: wsID,
			ClipID:      mixedClipID,
			Title:       "Mixed Clip",
			Status:      publication.StatusPartiallyFailed,
		}
		pubStore.targets[mixedPubID] = []publication.PublicationTarget{
			{
				ID:              uuid.New(),
				PublicationID:   mixedPubID,
				SocialAccountID: accID,
				Platform:        account.PlatformYouTube,
				Status:          publication.TargetPublished,
				PlatformPostURL: &ytURL,
			},
			{
				ID:              uuid.New(),
				PublicationID:   mixedPubID,
				SocialAccountID: igAccID,
				Platform:        account.PlatformInstagram,
				Status:          publication.TargetFailed,
			},
		}

		req := httptest.NewRequest(http.MethodGet, "/api/v1/publications/by-clips?clip_ids="+mixedClipID.String()+","+unpublishedClipID.String(), nil)
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var parsed struct {
			Data map[string]publication.ClipPublicationSummary `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&parsed))
		assert.Equal(t, publication.PublishStatePartialFailed, parsed.Data[mixedClipID.String()].PublishState)
		assert.Equal(t, 1, parsed.Data[mixedClipID.String()].PublishedCount)
		assert.Len(t, parsed.Data[mixedClipID.String()].Targets, 2)
		assert.Equal(t, publication.PublishStateUnpublished, parsed.Data[unpublishedClipID.String()].PublishState)
		assert.Empty(t, parsed.Data[unpublishedClipID.String()].Targets)

		// Workspace isolation check
		isoReq := httptest.NewRequest(http.MethodGet, "/api/v1/publications/by-clips?clip_ids="+mixedClipID.String(), nil)
		isoReq.Header.Set("Authorization", "Bearer "+otherToken)
		isoResp, err := app.Test(isoReq)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, isoResp.StatusCode)

		var isoParsed struct {
			Data map[string]publication.ClipPublicationSummary `json:"data"`
		}
		require.NoError(t, json.NewDecoder(isoResp.Body).Decode(&isoParsed))
		assert.Equal(t, publication.PublishStateUnpublished, isoParsed.Data[mixedClipID.String()].PublishState)
	})

	t.Run("batch create supports future schedules, partial failures, and enforces 20 item limit", func(t *testing.T) {
		futureTime := time.Now().Add(2 * time.Hour).UTC()
		pastTime := time.Now().Add(-1 * time.Hour).UTC()

		batchBody := internalhttp.BatchCreatePublicationsRequest{
			Items: []internalhttp.CreatePublicationRequest{
				{
					ClipID:      uuid.New(),
					Title:       "Scheduled Clip 1",
					ScheduledAt: &futureTime,
					Targets:     []internalhttp.CreatePublicationTargetInput{{SocialAccountID: accID}},
				},
				{
					ClipID:      uuid.New(),
					Title:       "Past Schedule Fails",
					ScheduledAt: &pastTime,
					Targets:     []internalhttp.CreatePublicationTargetInput{{SocialAccountID: accID}},
				},
			},
		}
		rawBytes, _ := json.Marshal(batchBody)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/batch", bytes.NewReader(rawBytes))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")

		resp, err := app.Test(req)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var parsed struct {
			Data struct {
				Created []publication.Publication            `json:"created"`
				Failed  []internalhttp.BatchCreateFailureItem `json:"failed"`
			} `json:"data"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&parsed))
		require.Len(t, parsed.Data.Created, 1)
		assert.Equal(t, publication.StatusScheduled, parsed.Data.Created[0].Status)
		require.Len(t, parsed.Data.Failed, 1)
		assert.Equal(t, 1, parsed.Data.Failed[0].Index)

		// >20 limit
		tooMany := internalhttp.BatchCreatePublicationsRequest{
			Items: make([]internalhttp.CreatePublicationRequest, 21),
		}
		tooManyBytes, _ := json.Marshal(tooMany)
		limitReq := httptest.NewRequest(http.MethodPost, "/api/v1/publications/batch", bytes.NewReader(tooManyBytes))
		limitReq.Header.Set("Authorization", "Bearer "+token)
		limitReq.Header.Set("Content-Type", "application/json")

		limitResp, err := app.Test(limitReq)
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, limitResp.StatusCode)
	})
}
