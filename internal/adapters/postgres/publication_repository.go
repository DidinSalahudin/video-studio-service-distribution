package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PublicationRepository struct {
	pool *pgxpool.Pool
}

func NewPublicationRepository(pool *pgxpool.Pool) *PublicationRepository {
	return &PublicationRepository{pool: pool}
}

func (r *PublicationRepository) CreatePublication(ctx context.Context, pub *publication.Publication, targets []publication.PublicationTarget) error {
	if len(targets) == 0 {
		return publication.ErrEmptyTargets
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if pub.ID == uuid.Nil {
		pub.ID = uuid.New()
	}
	now := time.Now()
	if pub.CreatedAt.IsZero() {
		pub.CreatedAt = now
	}
	pub.UpdatedAt = now
	if pub.Hashtags == nil {
		pub.Hashtags = []string{}
	}

	insertPub := `
		INSERT INTO publications (
			id, workspace_id, clip_id, video_url, title, description,
			hashtags, scheduled_at, status, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, created_at, updated_at
	`
	err = tx.QueryRow(ctx, insertPub,
		pub.ID, pub.WorkspaceID, pub.ClipID, pub.VideoURL, pub.Title, pub.Description,
		pub.Hashtags, pub.ScheduledAt, string(pub.Status), pub.CreatedAt, pub.UpdatedAt,
	).Scan(&pub.ID, &pub.CreatedAt, &pub.UpdatedAt)
	if err != nil {
		return fmt.Errorf("insert publication: %w", err)
	}

	insertTarget := `
		INSERT INTO publication_targets (
			id, publication_id, social_account_id, platform,
			platform_specific_config, status, retry_count, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	for i := range targets {
		t := &targets[i]
		if t.ID == uuid.Nil {
			t.ID = uuid.New()
		}
		t.PublicationID = pub.ID
		t.CreatedAt = now
		t.UpdatedAt = now
		if t.Status == "" {
			t.Status = publication.TargetPending
		}

		configJSON, err := json.Marshal(t.PlatformSpecificConfig)
		if err != nil {
			configJSON = []byte("{}")
		}

		_, err = tx.Exec(ctx, insertTarget,
			t.ID, t.PublicationID, t.SocialAccountID, string(t.Platform),
			configJSON, string(t.Status), t.RetryCount, t.CreatedAt, t.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert publication target: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit publication tx: %w", err)
	}

	return nil
}

func (r *PublicationRepository) GetPublicationByID(ctx context.Context, workspaceID, id uuid.UUID) (*publication.Publication, error) {
	query := `
		SELECT
			id, workspace_id, clip_id, video_url, title, description,
			hashtags, scheduled_at, status, created_at, updated_at
		FROM publications
		WHERE ($1 = '00000000-0000-0000-0000-000000000000'::uuid OR workspace_id = $1) AND id = $2
	`
	var pub publication.Publication
	var statusStr string

	err := r.pool.QueryRow(ctx, query, workspaceID, id).Scan(
		&pub.ID, &pub.WorkspaceID, &pub.ClipID, &pub.VideoURL, &pub.Title, &pub.Description,
		&pub.Hashtags, &pub.ScheduledAt, &statusStr, &pub.CreatedAt, &pub.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, publication.ErrPublicationNotFound
		}
		return nil, fmt.Errorf("get publication by id: %w", err)
	}

	if pub.Hashtags == nil {
		pub.Hashtags = []string{}
	}
	pub.Status = publication.PublicationStatus(statusStr)
	return &pub, nil
}

func (r *PublicationRepository) GetPublicationDetail(ctx context.Context, workspaceID, id uuid.UUID) (*publication.Publication, []publication.PublicationTarget, []publication.PublicationLog, error) {
	pub, err := r.GetPublicationByID(ctx, workspaceID, id)
	if err != nil {
		return nil, nil, nil, err
	}

	targets, err := r.ListTargetsByPublication(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}

	allLogs := make([]publication.PublicationLog, 0)
	for _, t := range targets {
		logs, err := r.ListLogsByTarget(ctx, t.ID)
		if err == nil && len(logs) > 0 {
			allLogs = append(allLogs, logs...)
		}
	}

	return pub, targets, allLogs, nil
}

func (r *PublicationRepository) ListPublications(ctx context.Context, filter publication.PublicationFilter) ([]publication.Publication, int, error) {
	query := `
		SELECT
			id, workspace_id, clip_id, video_url, title, description,
			hashtags, scheduled_at, status, created_at, updated_at,
			COUNT(*) OVER() AS total_count
		FROM publications
		WHERE workspace_id = $1
	`
	args := []interface{}{filter.WorkspaceID}
	argIdx := 2

	if filter.ClipID != nil {
		query += fmt.Sprintf(" AND clip_id = $%d", argIdx)
		args = append(args, *filter.ClipID)
		argIdx++
	}

	if filter.Status != nil {
		query += fmt.Sprintf(" AND status = $%d", argIdx)
		args = append(args, string(*filter.Status))
		argIdx++
	}

	query += fmt.Sprintf(" ORDER BY created_at DESC LIMIT $%d OFFSET $%d", argIdx, argIdx+1)
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	args = append(args, limit, filter.Offset)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list publications: %w", err)
	}
	defer rows.Close()

	pubs := make([]publication.Publication, 0)
	total := 0

	for rows.Next() {
		var pub publication.Publication
		var statusStr string
		var count int

		if err := rows.Scan(
			&pub.ID, &pub.WorkspaceID, &pub.ClipID, &pub.VideoURL, &pub.Title, &pub.Description,
			&pub.Hashtags, &pub.ScheduledAt, &statusStr, &pub.CreatedAt, &pub.UpdatedAt,
			&count,
		); err != nil {
			return nil, 0, fmt.Errorf("scan publication: %w", err)
		}

		if pub.Hashtags == nil {
			pub.Hashtags = []string{}
		}
		pub.Status = publication.PublicationStatus(statusStr)
		pubs = append(pubs, pub)
		total = count
	}

	return pubs, total, nil
}

// ListSummariesByClipIDs fetches publication targets and latest metrics for a batch of clip IDs in a single SQL query.
func (r *PublicationRepository) ListSummariesByClipIDs(
	ctx context.Context,
	workspaceID uuid.UUID,
	clipIDs []uuid.UUID,
) (map[uuid.UUID]publication.ClipPublicationSummary, error) {
	result := make(map[uuid.UUID]publication.ClipPublicationSummary, len(clipIDs))
	if len(clipIDs) == 0 {
		return result, nil
	}

	for _, cid := range clipIDs {
		result[cid] = publication.ClipPublicationSummary{
			ClipID:       cid,
			PublishState: publication.PublishStateUnpublished,
			Targets:      []publication.ClipPublicationTargetSummary{},
		}
	}

	query := `
		SELECT
			p.clip_id,
			p.id,
			p.status,
			p.scheduled_at,
			pt.id,
			pt.platform,
			pt.status,
			pt.platform_post_id,
			pt.platform_post_url,
			pt.published_at,
			pt.error_message,
			COALESCE(pm.views, 0),
			COALESCE(pm.likes, 0),
			COALESCE(pm.comments, 0),
			COALESCE(pm.shares, 0),
			COALESCE(pm.engagement_rate, 0)
		FROM publications p
		JOIN publication_targets pt ON pt.publication_id = p.id
		LEFT JOIN publication_metrics pm ON pm.publication_target_id = pt.id
		WHERE p.workspace_id = $1
		  AND p.clip_id = ANY($2)
		  AND p.status <> 'CANCELLED'
		ORDER BY p.created_at DESC, pt.created_at ASC
	`

	rows, err := r.pool.Query(ctx, query, workspaceID, clipIDs)
	if err != nil {
		return nil, fmt.Errorf("list publication summaries by clip ids: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var clipID, pubID, targetID uuid.UUID
		var pubStatusStr, platformStr, targetStatusStr string
		var scheduledAt, publishedAt *time.Time
		var postID, postURL, errMsg *string
		var views, likes, comments, shares int64
		var engagementRate float64

		if err := rows.Scan(
			&clipID,
			&pubID,
			&pubStatusStr,
			&scheduledAt,
			&targetID,
			&platformStr,
			&targetStatusStr,
			&postID,
			&postURL,
			&publishedAt,
			&errMsg,
			&views,
			&likes,
			&comments,
			&shares,
			&engagementRate,
		); err != nil {
			return nil, fmt.Errorf("scan clip publication summary: %w", err)
		}

		entry := result[clipID]
		entry.ClipID = clipID
		entry.Targets = append(entry.Targets, publication.ClipPublicationTargetSummary{
			PublicationID:   pubID,
			TargetID:        targetID,
			Platform:        account.Platform(platformStr),
			Status:          publication.TargetStatus(targetStatusStr),
			PubStatus:       publication.PublicationStatus(pubStatusStr),
			PlatformPostID:  postID,
			PlatformPostURL: postURL,
			PublishedAt:     publishedAt,
			ScheduledAt:     scheduledAt,
			Views:           views,
			Likes:           likes,
			Comments:        comments,
			Shares:          shares,
			EngagementRate:  engagementRate,
			ErrorMessage:    errMsg,
		})
		result[clipID] = entry
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate clip publication summaries: %w", err)
	}

	for cid, entry := range result {
		publication.FinalizeClipSummary(&entry)
		result[cid] = entry
	}

	return result, nil
}

func (r *PublicationRepository) UpdatePublicationStatus(ctx context.Context, id uuid.UUID, status publication.PublicationStatus) error {
	query := `UPDATE publications SET status = $2, updated_at = NOW() WHERE id = $1`
	tag, err := r.pool.Exec(ctx, query, id, string(status))
	if err != nil {
		return fmt.Errorf("update publication status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return publication.ErrPublicationNotFound
	}
	return nil
}

func (r *PublicationRepository) UpdatePublicationVideoURL(ctx context.Context, id uuid.UUID, videoURL string) error {
	query := `UPDATE publications SET video_url = $2, updated_at = NOW() WHERE id = $1`
	tag, err := r.pool.Exec(ctx, query, id, videoURL)
	if err != nil {
		return fmt.Errorf("update publication video url: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return publication.ErrPublicationNotFound
	}
	return nil
}

func (r *PublicationRepository) DeletePublication(ctx context.Context, workspaceID, id uuid.UUID) error {
	query := `DELETE FROM publications WHERE workspace_id = $1 AND id = $2`
	tag, err := r.pool.Exec(ctx, query, workspaceID, id)
	if err != nil {
		return fmt.Errorf("delete publication: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return publication.ErrPublicationNotFound
	}
	return nil
}

func (r *PublicationRepository) GetTargetByID(ctx context.Context, id uuid.UUID) (*publication.PublicationTarget, error) {
	query := `
		SELECT
			id, publication_id, social_account_id, platform,
			platform_specific_config, status, platform_post_id, platform_post_url,
			error_message, retry_count, published_at, created_at, updated_at
		FROM publication_targets
		WHERE id = $1
	`
	var t publication.PublicationTarget
	var platformStr, statusStr string
	var configJSON []byte

	err := r.pool.QueryRow(ctx, query, id).Scan(
		&t.ID, &t.PublicationID, &t.SocialAccountID, &platformStr,
		&configJSON, &statusStr, &t.PlatformPostID, &t.PlatformPostURL,
		&t.ErrorMessage, &t.RetryCount, &t.PublishedAt, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, publication.ErrTargetNotFound
		}
		return nil, fmt.Errorf("get target by id: %w", err)
	}

	t.Platform = account.Platform(platformStr)
	t.Status = publication.TargetStatus(statusStr)
	if len(configJSON) > 0 {
		_ = json.Unmarshal(configJSON, &t.PlatformSpecificConfig)
	}
	return &t, nil
}

func (r *PublicationRepository) ListTargetsByPublication(ctx context.Context, publicationID uuid.UUID) ([]publication.PublicationTarget, error) {
	query := `
		SELECT
			id, publication_id, social_account_id, platform,
			platform_specific_config, status, platform_post_id, platform_post_url,
			error_message, retry_count, published_at, created_at, updated_at
		FROM publication_targets
		WHERE publication_id = $1
		ORDER BY created_at ASC
	`
	rows, err := r.pool.Query(ctx, query, publicationID)
	if err != nil {
		return nil, fmt.Errorf("list targets: %w", err)
	}
	defer rows.Close()

	targets := make([]publication.PublicationTarget, 0)
	for rows.Next() {
		var t publication.PublicationTarget
		var platformStr, statusStr string
		var configJSON []byte

		if err := rows.Scan(
			&t.ID, &t.PublicationID, &t.SocialAccountID, &platformStr,
			&configJSON, &statusStr, &t.PlatformPostID, &t.PlatformPostURL,
			&t.ErrorMessage, &t.RetryCount, &t.PublishedAt, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan target: %w", err)
		}

		t.Platform = account.Platform(platformStr)
		t.Status = publication.TargetStatus(statusStr)
		if len(configJSON) > 0 {
			_ = json.Unmarshal(configJSON, &t.PlatformSpecificConfig)
		}
		targets = append(targets, t)
	}
	return targets, nil
}

func (r *PublicationRepository) UpdateTargetStatus(ctx context.Context, id uuid.UUID, status publication.TargetStatus, postID, postURL, errMessage *string) error {
	var publishedAt *time.Time
	if status == publication.TargetPublished {
		now := time.Now()
		publishedAt = &now
	}

	query := `
		UPDATE publication_targets
		SET status = $2,
		    platform_post_id = COALESCE($3, platform_post_id),
		    platform_post_url = COALESCE($4, platform_post_url),
		    error_message = $5,
		    published_at = COALESCE($6, published_at),
		    updated_at = NOW()
		WHERE id = $1
	`
	tag, err := r.pool.Exec(ctx, query, id, string(status), postID, postURL, errMessage, publishedAt)
	if err != nil {
		return fmt.Errorf("update target status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return publication.ErrTargetNotFound
	}
	return nil
}

func (r *PublicationRepository) IncrementTargetRetry(ctx context.Context, id uuid.UUID) error {
	query := `UPDATE publication_targets SET retry_count = retry_count + 1, updated_at = NOW() WHERE id = $1`
	_, err := r.pool.Exec(ctx, query, id)
	if err != nil {
		return fmt.Errorf("increment target retry: %w", err)
	}
	return nil
}

func (r *PublicationRepository) AppendLog(ctx context.Context, log *publication.PublicationLog) error {
	query := `
		INSERT INTO publication_logs (
			id, publication_target_id, level, message, metadata, created_at
		) VALUES ($1, $2, $3, $4, $5, $6)
	`
	if log.ID == uuid.Nil {
		log.ID = uuid.New()
	}
	if log.CreatedAt.IsZero() {
		log.CreatedAt = time.Now()
	}

	metaJSON, err := json.Marshal(log.Metadata)
	if err != nil {
		metaJSON = []byte("{}")
	}

	_, err = r.pool.Exec(ctx, query,
		log.ID, log.PublicationTargetID, string(log.Level), log.Message, metaJSON, log.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("append publication log: %w", err)
	}
	return nil
}

func (r *PublicationRepository) ListLogsByTarget(ctx context.Context, targetID uuid.UUID) ([]publication.PublicationLog, error) {
	query := `
		SELECT id, publication_target_id, level, message, metadata, created_at
		FROM publication_logs
		WHERE publication_target_id = $1
		ORDER BY created_at ASC
	`
	rows, err := r.pool.Query(ctx, query, targetID)
	if err != nil {
		return nil, fmt.Errorf("list logs: %w", err)
	}
	defer rows.Close()

	logs := make([]publication.PublicationLog, 0)
	for rows.Next() {
		var l publication.PublicationLog
		var levelStr string
		var metaJSON []byte

		if err := rows.Scan(
			&l.ID, &l.PublicationTargetID, &levelStr, &l.Message, &metaJSON, &l.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan log: %w", err)
		}

		l.Level = publication.LogLevel(levelStr)
		if len(metaJSON) > 0 {
			_ = json.Unmarshal(metaJSON, &l.Metadata)
		}
		logs = append(logs, l)
	}
	return logs, nil
}
