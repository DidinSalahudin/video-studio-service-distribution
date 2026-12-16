package publication

import (
	"errors"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/domain/account"
	"github.com/google/uuid"
)

var (
	ErrPublicationNotFound = errors.New("publication not found")
	ErrTargetNotFound      = errors.New("publication target not found")
	ErrCannotCancel        = errors.New("cannot cancel a publication that is already processing or completed")
	ErrEmptyTargets        = errors.New("publication must have at least one target account")
	ErrInvalidSchedule     = errors.New("scheduled_at must be in the future")
)

type PublicationStatus string

const (
	StatusDraft           PublicationStatus = "DRAFT"
	StatusScheduled       PublicationStatus = "SCHEDULED"
	StatusProcessing      PublicationStatus = "PROCESSING"
	StatusCompleted       PublicationStatus = "COMPLETED"
	StatusFailed          PublicationStatus = "FAILED"
	StatusPartiallyFailed PublicationStatus = "PARTIALLY_FAILED"
	StatusCancelled       PublicationStatus = "CANCELLED"
)

type TargetStatus string

const (
	TargetPending    TargetStatus = "PENDING"
	TargetUploading  TargetStatus = "UPLOADING"
	TargetProcessing TargetStatus = "PROCESSING"
	TargetPublished  TargetStatus = "PUBLISHED"
	TargetFailed     TargetStatus = "FAILED"
)

type LogLevel string

const (
	LogInfo  LogLevel = "INFO"
	LogWarn  LogLevel = "WARN"
	LogError LogLevel = "ERROR"
)

const (
	PublishStateUnpublished   = "UNPUBLISHED"
	PublishStateScheduled     = "SCHEDULED"
	PublishStateProcessing    = "PROCESSING"
	PublishStatePublished     = "PUBLISHED"
	PublishStatePartialFailed = "PARTIAL_FAILED"
	PublishStateFailed        = "FAILED"
)

type Publication struct {
	ID          uuid.UUID         `json:"id"`
	WorkspaceID uuid.UUID         `json:"workspace_id"`
	ClipID      uuid.UUID         `json:"clip_id"`
	VideoURL    *string           `json:"video_url,omitempty"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Hashtags    []string          `json:"hashtags"`
	ScheduledAt *time.Time        `json:"scheduled_at"`
	Status      PublicationStatus `json:"status"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

func (p *Publication) CanCancel() bool {
	return p.Status == StatusDraft || p.Status == StatusScheduled
}

type PublicationTarget struct {
	ID                     uuid.UUID              `json:"id"`
	PublicationID          uuid.UUID              `json:"publication_id"`
	SocialAccountID        uuid.UUID              `json:"social_account_id"`
	Platform               account.Platform       `json:"platform"`
	PlatformSpecificConfig map[string]interface{} `json:"platform_specific_config"`
	Status                 TargetStatus           `json:"status"`
	PlatformPostID         *string                `json:"platform_post_id"`
	PlatformPostURL        *string                `json:"platform_post_url"`
	ErrorMessage           *string                `json:"error_message"`
	RetryCount             int                    `json:"retry_count"`
	PublishedAt            *time.Time             `json:"published_at"`
	CreatedAt              time.Time              `json:"created_at"`
	UpdatedAt              time.Time              `json:"updated_at"`
}

type PublicationLog struct {
	ID                  uuid.UUID              `json:"id"`
	PublicationTargetID uuid.UUID              `json:"publication_target_id"`
	Level               LogLevel               `json:"level"`
	Message             string                 `json:"message"`
	Metadata            map[string]interface{} `json:"metadata"`
	CreatedAt           time.Time              `json:"created_at"`
}

type ClipPublicationTargetSummary struct {
	PublicationID   uuid.UUID         `json:"publication_id"`
	TargetID        uuid.UUID         `json:"target_id"`
	Platform        account.Platform  `json:"platform"`
	Status          TargetStatus      `json:"status"`
	PubStatus       PublicationStatus `json:"-"`
	PlatformPostID  *string           `json:"platform_post_id,omitempty"`
	PlatformPostURL *string           `json:"platform_post_url,omitempty"`
	PublishedAt     *time.Time        `json:"published_at,omitempty"`
	ScheduledAt     *time.Time        `json:"scheduled_at,omitempty"`
	Views           int64             `json:"views"`
	Likes           int64             `json:"likes"`
	Comments        int64             `json:"comments"`
	Shares          int64             `json:"shares"`
	EngagementRate  float64           `json:"engagement_rate"`
	ErrorMessage    *string           `json:"error_message,omitempty"`
}

type ClipPublicationSummary struct {
	ClipID         uuid.UUID                      `json:"clip_id"`
	PublishState   string                         `json:"publish_state"`
	PublishedCount int                            `json:"published_count"`
	ScheduledCount int                            `json:"scheduled_count"`
	FailedCount    int                            `json:"failed_count"`
	TotalViews     int64                          `json:"total_views"`
	Targets        []ClipPublicationTargetSummary `json:"targets"`
}

// FinalizeClipSummary aggregates counts, views, and publish_state for a clip's targets.
func FinalizeClipSummary(s *ClipPublicationSummary) {
	if s.Targets == nil {
		s.Targets = []ClipPublicationTargetSummary{}
	}
	if len(s.Targets) == 0 {
		s.PublishState = PublishStateUnpublished
		s.PublishedCount = 0
		s.ScheduledCount = 0
		s.FailedCount = 0
		s.TotalViews = 0
		return
	}

	var published, scheduled, processing, failed int
	var totalViews int64
	for _, t := range s.Targets {
		totalViews += t.Views
		switch t.Status {
		case TargetPublished:
			published++
		case TargetUploading, TargetProcessing:
			processing++
		case TargetFailed:
			failed++
		case TargetPending:
			if t.PubStatus == StatusScheduled || t.ScheduledAt != nil {
				scheduled++
			} else {
				processing++
			}
		}
	}

	s.PublishedCount = published
	s.ScheduledCount = scheduled
	s.FailedCount = failed
	s.TotalViews = totalViews

	switch {
	case published > 0 && failed > 0:
		s.PublishState = PublishStatePartialFailed
	case published > 0:
		s.PublishState = PublishStatePublished
	case processing > 0:
		s.PublishState = PublishStateProcessing
	case scheduled > 0 && failed > 0:
		s.PublishState = PublishStatePartialFailed
	case scheduled > 0:
		s.PublishState = PublishStateScheduled
	case failed > 0:
		s.PublishState = PublishStateFailed
	default:
		s.PublishState = PublishStateUnpublished
	}
}

// CalculateOverallStatus returns the rolled-up publication status based on target statuses.
func CalculateOverallStatus(targets []PublicationTarget) PublicationStatus {
	if len(targets) == 0 {
		return StatusDraft
	}

	allPublished := true
	allFailed := true
	hasPendingOrUploading := false

	for _, t := range targets {
		if t.Status == TargetPending || t.Status == TargetUploading || t.Status == TargetProcessing {
			hasPendingOrUploading = true
		}
		if t.Status != TargetPublished {
			allPublished = false
		}
		if t.Status != TargetFailed {
			allFailed = false
		}
	}

	if hasPendingOrUploading {
		return StatusProcessing
	}
	if allPublished {
		return StatusCompleted
	}
	if allFailed {
		return StatusFailed
	}
	return StatusPartiallyFailed
}
