package publication_test

import (
	"testing"

	"github.com/DidinSalahudin/service-distribution/internal/domain/publication"
	"github.com/stretchr/testify/assert"
)

func TestCalculateOverallStatus(t *testing.T) {
	t.Run("empty targets returns DRAFT", func(t *testing.T) {
		status := publication.CalculateOverallStatus([]publication.PublicationTarget{})
		assert.Equal(t, publication.StatusDraft, status)
	})

	t.Run("all published returns COMPLETED", func(t *testing.T) {
		targets := []publication.PublicationTarget{
			{Status: publication.TargetPublished},
			{Status: publication.TargetPublished},
		}
		status := publication.CalculateOverallStatus(targets)
		assert.Equal(t, publication.StatusCompleted, status)
	})

	t.Run("all failed returns FAILED", func(t *testing.T) {
		targets := []publication.PublicationTarget{
			{Status: publication.TargetFailed},
			{Status: publication.TargetFailed},
		}
		status := publication.CalculateOverallStatus(targets)
		assert.Equal(t, publication.StatusFailed, status)
	})

	t.Run("partially published and failed returns PARTIALLY_FAILED", func(t *testing.T) {
		targets := []publication.PublicationTarget{
			{Status: publication.TargetPublished},
			{Status: publication.TargetFailed},
		}
		status := publication.CalculateOverallStatus(targets)
		assert.Equal(t, publication.StatusPartiallyFailed, status)
	})

	t.Run("any pending or uploading returns PROCESSING", func(t *testing.T) {
		targets := []publication.PublicationTarget{
			{Status: publication.TargetPublished},
			{Status: publication.TargetUploading},
		}
		status := publication.CalculateOverallStatus(targets)
		assert.Equal(t, publication.StatusProcessing, status)
	})
}

func TestPublication_CanCancel(t *testing.T) {
	t.Run("DRAFT can cancel", func(t *testing.T) {
		p := publication.Publication{Status: publication.StatusDraft}
		assert.True(t, p.CanCancel())
	})

	t.Run("SCHEDULED can cancel", func(t *testing.T) {
		p := publication.Publication{Status: publication.StatusScheduled}
		assert.True(t, p.CanCancel())
	})

	t.Run("PROCESSING cannot cancel", func(t *testing.T) {
		p := publication.Publication{Status: publication.StatusProcessing}
		assert.False(t, p.CanCancel())
	})

	t.Run("COMPLETED cannot cancel", func(t *testing.T) {
		p := publication.Publication{Status: publication.StatusCompleted}
		assert.False(t, p.CanCancel())
	})
}
