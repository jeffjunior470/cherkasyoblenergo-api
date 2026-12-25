package database

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"cherkasyoblenergo-api/internal/config"
	"cherkasyoblenergo-api/internal/models"
)

func TestDateRepairBackupAndIdempotence(t *testing.T) {
	directory := t.TempDir()
	db, err := ConnectDB(config.Config{DBName: filepath.Join(directory, "source.db"), LogLevel: "silent"})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	require.NoError(t, db.AutoMigrate(&models.Schedule{}))
	published := time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)
	records := []models.Schedule{
		{NewsID: 1, Title: "Графік на 1 січня", Date: published, ScheduleDate: "2026-01-01", Col6_1: "10:00 - 12:00"},
		{NewsID: 2, Title: "Без дати", Date: published, Col6_1: "12:00 - 14:00"},
	}
	require.NoError(t, db.Create(&records).Error)
	plan, err := PlanDateRepair(db)
	require.NoError(t, err)
	require.Len(t, plan.Changes, 1)
	require.Len(t, plan.Skipped, 1)
	require.Equal(t, "2027-01-01", plan.Changes[0].After)
	var before models.Schedule
	require.NoError(t, db.First(&before, records[0].ID).Error)
	require.Equal(t, "2026-01-01", before.ScheduleDate)
	backup := filepath.Join(directory, "backup.db")
	require.NoError(t, ApplyDateRepair(db, plan, backup))
	saved, err := gorm.Open(sqlite.Open(backup+"?mode=ro"), &gorm.Config{})
	require.NoError(t, err)
	backupDB, err := saved.DB()
	require.NoError(t, err)
	defer backupDB.Close()
	var original models.Schedule
	require.NoError(t, saved.First(&original, records[0].ID).Error)
	require.Equal(t, "2026-01-01", original.ScheduleDate)
	require.Equal(t, "10:00 - 12:00", original.Col6_1)
	var after models.Schedule
	require.NoError(t, db.First(&after, records[0].ID).Error)
	require.Equal(t, "2027-01-01", after.ScheduleDate)
	require.Equal(t, before.ID, after.ID)
	require.Equal(t, before.NewsID, after.NewsID)
	require.Equal(t, before.Col6_1, after.Col6_1)
	again, err := PlanDateRepair(db)
	require.NoError(t, err)
	require.Empty(t, again.Changes)
	require.Len(t, again.Skipped, 1)
	require.ErrorContains(t, ApplyDateRepair(db, plan, filepath.Join(directory, "other.db")), "no longer matches")
	_, err = os.Stat(filepath.Join(directory, "other.db"))
	require.True(t, os.IsNotExist(err))
	require.ErrorContains(t, ApplyDateRepair(db, again, backup), "already exists")
	var count int64
	require.NoError(t, db.Model(&models.Schedule{}).Count(&count).Error)
	require.EqualValues(t, 2, count)
}

func TestDateRepairRollsBackAllRowsOnFailure(t *testing.T) {
	directory := t.TempDir()
	db, err := ConnectDB(config.Config{DBName: filepath.Join(directory, "source.db"), LogLevel: "silent"})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	require.NoError(t, db.AutoMigrate(&models.Schedule{}))
	for id := 1; id <= 2; id++ {
		require.NoError(t, db.Create(&models.Schedule{NewsID: id, Title: "Графік на 1 січня", Date: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), ScheduleDate: "2026-01-01"}).Error)
	}
	plan, err := PlanDateRepair(db)
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_second_date BEFORE UPDATE ON schedules WHEN OLD.news_id = 2 BEGIN SELECT RAISE(ABORT, 'test repair failure'); END`).Error)
	require.Error(t, ApplyDateRepair(db, plan, filepath.Join(directory, "backup.db")))
	var records []models.Schedule
	require.NoError(t, db.Find(&records).Error)
	require.Len(t, records, 2)
	for _, record := range records {
		require.Equal(t, "2026-01-01", record.ScheduleDate)
	}
}

func TestExistingDatabaseIsBackedUpBeforeDiagnosticsMigration(t *testing.T) {
	directory := t.TempDir()
	db, err := ConnectDB(config.Config{DBName: filepath.Join(directory, "source.db"), LogLevel: "silent"})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	defer connection.Close()
	require.NoError(t, db.AutoMigrate(&models.Schedule{}))
	require.NoError(t, db.Create(&models.Schedule{NewsID: 1, Date: time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC), Col6_1: "10:00 - 12:00"}).Error)
	path, err := BackupBeforeSyncMigration(db)
	require.NoError(t, err)
	require.NotEmpty(t, path)
	saved, err := gorm.Open(sqlite.Open(path+"?mode=ro"), &gorm.Config{})
	require.NoError(t, err)
	backupDB, err := saved.DB()
	require.NoError(t, err)
	defer backupDB.Close()
	require.True(t, saved.Migrator().HasTable("schedules"))
	require.False(t, saved.Migrator().HasTable("sync_states"))
	var record models.Schedule
	require.NoError(t, saved.First(&record).Error)
	require.Equal(t, "10:00 - 12:00", record.Col6_1)
	require.NoError(t, db.AutoMigrate(&models.SyncState{}, &models.SyncIssue{}))
	second, err := BackupBeforeSyncMigration(db)
	require.NoError(t, err)
	require.Empty(t, second)
}
