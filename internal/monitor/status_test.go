package monitor

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"cherkasyoblenergo-api/internal/models"
)

func TestStatusPersistsAndOldSuccessDoesNotResolveNewFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.db")
	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
		require.NoError(t, err)
		require.NoError(t, db.AutoMigrate(&models.SyncState{}, &models.SyncIssue{}))
		return db
	}
	db := open()
	status, err := Read(db)
	require.NoError(t, err)
	require.Equal(t, "never_checked", status.Result)
	require.Nil(t, status.LastAttempt)
	require.Empty(t, status.Issues)
	now := time.Date(2026, 10, 28, 10, 0, 0, 0, time.UTC)
	require.NoError(t, Begin(db, now))
	require.NoError(t, RecordChange(db, now))
	require.NoError(t, Finish(db, now, "ok", ""))
	require.NoError(t, RecordIssue(db, models.SyncIssue{NewsID: 2, ScheduleDate: "2026-10-28", PublishedAt: now.Add(time.Hour), AttemptedAt: now, Code: "incomplete_schedule"}))
	require.NoError(t, Resolve(db, 1, "2026-10-28", now))
	connection, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, connection.Close())
	db = open()
	connection, err = db.DB()
	require.NoError(t, err)
	defer connection.Close()
	status, err = Read(db)
	require.NoError(t, err)
	require.Equal(t, "partial_error", status.Result)
	require.Len(t, status.Issues, 1)
	require.True(t, status.LastChange.Equal(now))
	require.True(t, status.LastSuccess.Equal(now))
	require.NoError(t, Resolve(db, 3, "2026-10-28", now.Add(2*time.Hour)))
	status, err = Read(db)
	require.NoError(t, err)
	require.Empty(t, status.Issues)
}

func TestRestartMarksInterruptedAttempt(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	defer connection.Close()
	require.NoError(t, db.AutoMigrate(&models.SyncState{}, &models.SyncIssue{}))
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	require.NoError(t, Begin(db, now))
	require.NoError(t, MarkInterrupted(db))
	status, err := Read(db)
	require.NoError(t, err)
	require.Equal(t, "error", status.Result)
	require.Equal(t, "sync_interrupted", status.ErrorCode)
	require.True(t, status.LastAttempt.Equal(now))
	require.Nil(t, status.LastSuccess)
}
