package worker_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/adapters/crypto"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/queue"
	"github.com/DidinSalahudin/service-distribution/internal/adapters/webhook"
	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	domainpub "github.com/DidinSalahudin/service-distribution/internal/domain/publisher"
	"github.com/DidinSalahudin/service-distribution/internal/handler/worker"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Mock Storage
type mockStorage struct {
	content     []byte
	err         error
	objects     map[string][]byte
	lastBucket  string
	lastKey     string
}

func (m *mockStorage) GetObjectStream(ctx context.Context, bucket, key string) (io.ReadCloser, int64, string, error) {
	m.lastBucket = bucket
	m.lastKey = key
	if m.objects != nil {
		if data, ok := m.objects[bucket+"/"+key]; ok {
			return io.NopCloser(bytes.NewReader(data)), int64(len(data)), "video/mp4", nil
		}
		return nil, 0, "", errors.New("stat object: The specified key does not exist.")
	}
	if m.err != nil {
		return nil, 0, "", m.err
	}
	return io.NopCloser(bytes.NewReader(m.content)), int64(len(m.content)), "video/mp4", nil
}

// Mock Publisher
type mockPublisher struct {
	platform   account.Platform
	publishRes *domainpub.PublishVideoResult
	publishErr error
}

func (m *mockPublisher) Platform() account.Platform { return m.platform }
func (m *mockPublisher) GetAuthURL(state, redir string) (string, error) { return "http://auth", nil }
func (m *mockPublisher) ExchangeCode(ctx context.Context, code, redir string) (*domainpub.TokenResult, error) {
	return nil, nil
}
func (m *mockPublisher) RefreshToken(ctx context.Context, refreshToken string) (*domainpub.TokenResult, error) {
	return &domainpub.TokenResult{
		AccessToken: "refreshed-token",
		ExpiresIn:   time.Hour,
	}, nil
}
func (m *mockPublisher) PublishVideo(ctx context.Context, req domainpub.PublishVideoRequest) (*domainpub.PublishVideoResult, error) {
	if m.publishErr != nil {
		return nil, m.publishErr
	}
	return m.publishRes, nil
}

// Mock Publication Repo
type mockPubRepo struct {
	pub          *publication.Publication
	targets      map[uuid.UUID]*publication.PublicationTarget
	logs         []*publication.PublicationLog
	statusUpdate publication.PublicationStatus
}

func (m *mockPubRepo) GetPublicationByID(ctx context.Context, wsID, id uuid.UUID) (*publication.Publication, error) {
	if m.pub == nil || m.pub.ID != id {
		return nil, publication.ErrPublicationNotFound
	}
	return m.pub, nil
}

func (m *mockPubRepo) GetTargetByID(ctx context.Context, id uuid.UUID) (*publication.PublicationTarget, error) {
	t, ok := m.targets[id]
	if !ok {
		return nil, publication.ErrTargetNotFound
	}
	return t, nil
}

func (m *mockPubRepo) ListTargetsByPublication(ctx context.Context, pubID uuid.UUID) ([]publication.PublicationTarget, error) {
	var list []publication.PublicationTarget
	for _, t := range m.targets {
		if t.PublicationID == pubID {
			list = append(list, *t)
		}
	}
	return list, nil
}

func (m *mockPubRepo) UpdateTargetStatus(ctx context.Context, id uuid.UUID, status publication.TargetStatus, postID, postURL, errMessage *string) error {
	if t, ok := m.targets[id]; ok {
		t.Status = status
		t.PlatformPostID = postID
		t.PlatformPostURL = postURL
		t.ErrorMessage = errMessage
	}
	return nil
}

func (m *mockPubRepo) IncrementTargetRetry(ctx context.Context, id uuid.UUID) error {
	if t, ok := m.targets[id]; ok {
		t.RetryCount++
	}
	return nil
}

func (m *mockPubRepo) UpdatePublicationStatus(ctx context.Context, id uuid.UUID, status publication.PublicationStatus) error {
	m.statusUpdate = status
	if m.pub != nil && m.pub.ID == id {
		m.pub.Status = status
	}
	return nil
}

func (m *mockPubRepo) AppendLog(ctx context.Context, log *publication.PublicationLog) error {
	m.logs = append(m.logs, log)
	return nil
}

// Mock Account Repo
type mockAccountRepo struct {
	acc *account.SocialAccount
}

func (m *mockAccountRepo) GetAccountByID(ctx context.Context, wsID, id uuid.UUID) (*account.SocialAccount, error) {
	if m.acc == nil || m.acc.ID != id {
		return nil, account.ErrAccountNotFound
	}
	return m.acc, nil
}

func (m *mockAccountRepo) UpdateTokens(ctx context.Context, id uuid.UUID, accessTokenEnc, refreshTokenEnc []byte, expiresAt *time.Time) error {
	if m.acc != nil && m.acc.ID == id {
		m.acc.AccessTokenEnc = accessTokenEnc
		m.acc.RefreshTokenEnc = refreshTokenEnc
		m.acc.TokenExpiresAt = expiresAt
	}
	return nil
}

func TestPublishTaskHandler_HandlePublishExecute(t *testing.T) {
	ctx := context.Background()
	vaultKey := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	vault, err := crypto.NewVault(vaultKey)
	require.NoError(t, err)

	encToken, err := vault.Encrypt("ya29.live-token")
	require.NoError(t, err)

	pubID := uuid.New()
	targetID := uuid.New()
	accID := uuid.New()
	wsID := uuid.New()
	clipID := uuid.New()

	mockPub := &publication.Publication{
		ID:          pubID,
		WorkspaceID: wsID,
		ClipID:      clipID,
		Title:       "Test Clip",
		Status:      publication.StatusProcessing,
	}

	mockTarget := &publication.PublicationTarget{
		ID:              targetID,
		PublicationID:   pubID,
		SocialAccountID: accID,
		Platform:        account.PlatformYouTube,
		Status:          publication.TargetPending,
	}

	mockAcc := &account.SocialAccount{
		ID:             accID,
		WorkspaceID:    wsID,
		Platform:       account.PlatformYouTube,
		AccountName:    "Channel One",
		AccessTokenEnc: encToken,
		Status:         account.StatusConnected,
	}

	t.Run("success publishing executes flow and updates status", func(t *testing.T) {
		repo := &mockPubRepo{
			pub:     mockPub,
			targets: map[uuid.UUID]*publication.PublicationTarget{targetID: mockTarget},
		}
		accRepo := &mockAccountRepo{acc: mockAcc}
		storage := &mockStorage{content: []byte("video data")}
		mockPubAdapter := &mockPublisher{
			platform: account.PlatformYouTube,
			publishRes: &domainpub.PublishVideoResult{
				PlatformPostID:  "yt999",
				PlatformPostURL: "https://youtube.com/shorts/yt999",
				PublishedAt:     time.Now(),
			},
		}
		factory := publisher.NewFactory(mockPubAdapter)
		notifier := webhook.NewNotifier("", "", nil)

		h := worker.NewPublishTaskHandler(
			repo, accRepo, storage, factory, nil, notifier, vault, "clips", nil,
		)

		payload, _ := json.Marshal(queue.PublishExecutePayload{
			PublicationID: pubID,
			TargetID:      targetID,
		})
		task := asynq.NewTask(queue.TypePublishExecute, payload)

		err := h.HandlePublishExecute(ctx, task)
		require.NoError(t, err)

		// Assertions
		assert.Equal(t, publication.TargetPublished, mockTarget.Status)
		assert.Equal(t, "yt999", *mockTarget.PlatformPostID)
		assert.Equal(t, "https://youtube.com/shorts/yt999", *mockTarget.PlatformPostURL)
		assert.Equal(t, publication.StatusCompleted, repo.statusUpdate)
		assert.NotEmpty(t, repo.logs)
	})

	t.Run("resolves real MinIO object key from publication video_url", func(t *testing.T) {
		videoURL := "http://localhost:19000/clips/22222222-2222-2222-2222-222222222222/94349718-81a9-45ee-a468-cced38bec0ff/segment_0.mp4"
		pubWithURL := &publication.Publication{
			ID:          pubID,
			WorkspaceID: wsID,
			ClipID:      clipID,
			VideoURL:    &videoURL,
			Title:       "Gaming Highlight",
			Status:      publication.StatusProcessing,
		}
		urlTarget := &publication.PublicationTarget{
			ID:              targetID,
			PublicationID:   pubID,
			SocialAccountID: accID,
			Platform:        account.PlatformYouTube,
			Status:          publication.TargetPending,
		}
		repo := &mockPubRepo{
			pub:     pubWithURL,
			targets: map[uuid.UUID]*publication.PublicationTarget{targetID: urlTarget},
		}
		accRepo := &mockAccountRepo{acc: mockAcc}
		storage := &mockStorage{
			objects: map[string][]byte{
				"clips/22222222-2222-2222-2222-222222222222/94349718-81a9-45ee-a468-cced38bec0ff/segment_0.mp4": []byte("mp4-bytes"),
			},
		}
		mockPubAdapter := &mockPublisher{
			platform: account.PlatformYouTube,
			publishRes: &domainpub.PublishVideoResult{
				PlatformPostID:  "yt12345",
				PlatformPostURL: "https://youtube.com/shorts/yt12345",
				PublishedAt:     time.Now(),
			},
		}
		factory := publisher.NewFactory(mockPubAdapter)

		h := worker.NewPublishTaskHandler(
			repo, accRepo, storage, factory, nil, nil, vault, "clips", nil,
		)

		payload, _ := json.Marshal(queue.PublishExecutePayload{
			PublicationID: pubID,
			TargetID:      targetID,
		})
		task := asynq.NewTask(queue.TypePublishExecute, payload)

		err := h.HandlePublishExecute(ctx, task)
		require.NoError(t, err)
		assert.Equal(t, "clips", storage.lastBucket)
		assert.Equal(t, "22222222-2222-2222-2222-222222222222/94349718-81a9-45ee-a468-cced38bec0ff/segment_0.mp4", storage.lastKey)
		assert.Equal(t, publication.TargetPublished, urlTarget.Status)
		assert.Equal(t, publication.StatusCompleted, repo.statusUpdate)
	})

	t.Run("publishing failure marks target failed and syncs status", func(t *testing.T) {
		failedTarget := &publication.PublicationTarget{
			ID:              targetID,
			PublicationID:   pubID,
			SocialAccountID: accID,
			Platform:        account.PlatformYouTube,
			Status:          publication.TargetPending,
			RetryCount:      2,
		}

		repo := &mockPubRepo{
			pub:     mockPub,
			targets: map[uuid.UUID]*publication.PublicationTarget{targetID: failedTarget},
		}
		accRepo := &mockAccountRepo{acc: mockAcc}
		storage := &mockStorage{content: []byte("video data")}
		mockPubAdapter := &mockPublisher{
			platform:   account.PlatformYouTube,
			publishErr: errors.New("youtube quota exceeded"),
		}
		factory := publisher.NewFactory(mockPubAdapter)

		h := worker.NewPublishTaskHandler(
			repo, accRepo, storage, factory, nil, nil, vault, "clips", nil,
		)

		payload, _ := json.Marshal(queue.PublishExecutePayload{
			PublicationID: pubID,
			TargetID:      targetID,
		})
		task := asynq.NewTask(queue.TypePublishExecute, payload)

		err := h.HandlePublishExecute(ctx, task)
		assert.Error(t, err)
		assert.Equal(t, publication.TargetFailed, failedTarget.Status)
		assert.Equal(t, 3, failedTarget.RetryCount)
		assert.Contains(t, *failedTarget.ErrorMessage, "youtube quota exceeded")
		assert.Equal(t, publication.StatusFailed, repo.statusUpdate)
	})
}
