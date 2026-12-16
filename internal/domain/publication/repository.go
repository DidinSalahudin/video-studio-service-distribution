package publication

import (
	"context"

	"github.com/google/uuid"
)

type PublicationFilter struct {
	WorkspaceID uuid.UUID
	ClipID      *uuid.UUID
	Status      *PublicationStatus
	Limit       int
	Offset      int
}

type PublicationRepository interface {
	CreatePublication(ctx context.Context, pub *Publication, targets []PublicationTarget) error
	GetPublicationByID(ctx context.Context, workspaceID, id uuid.UUID) (*Publication, error)
	GetPublicationDetail(ctx context.Context, workspaceID, id uuid.UUID) (*Publication, []PublicationTarget, []PublicationLog, error)
	ListPublications(ctx context.Context, filter PublicationFilter) ([]Publication, int, error)
	ListSummariesByClipIDs(ctx context.Context, workspaceID uuid.UUID, clipIDs []uuid.UUID) (map[uuid.UUID]ClipPublicationSummary, error)
	UpdatePublicationStatus(ctx context.Context, id uuid.UUID, status PublicationStatus) error
	UpdatePublicationVideoURL(ctx context.Context, id uuid.UUID, videoURL string) error
	DeletePublication(ctx context.Context, workspaceID, id uuid.UUID) error

	// Targets
	GetTargetByID(ctx context.Context, id uuid.UUID) (*PublicationTarget, error)
	ListTargetsByPublication(ctx context.Context, publicationID uuid.UUID) ([]PublicationTarget, error)
	UpdateTargetStatus(ctx context.Context, id uuid.UUID, status TargetStatus, postID, postURL, errMessage *string) error
	IncrementTargetRetry(ctx context.Context, id uuid.UUID) error

	// Audit Logs
	AppendLog(ctx context.Context, log *PublicationLog) error
	ListLogsByTarget(ctx context.Context, targetID uuid.UUID) ([]PublicationLog, error)
}
