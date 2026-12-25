package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"cherkasyoblenergo-api/internal/database"
	"cherkasyoblenergo-api/internal/models"
)

func TestRepairCommandPreviewAndReviewedApply(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "source.db")
	report := filepath.Join(directory, "report.json")
	backup := filepath.Join(directory, "backup.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Schedule{}))
	require.NoError(t, db.Create(&models.Schedule{NewsID: 1, Title: "Графік на 1 листопада", Date: time.Date(2026, 10, 31, 12, 0, 0, 0, time.FixedZone("offset", 3*3600)), ScheduleDate: "2025-11-01", Col6_1: "10:00 - 12:00"}).Error)
	connection, err := db.DB()
	require.NoError(t, err)
	defer connection.Close()
	require.NoError(t, run([]string{"-db", path, "-report", report}))
	contents, err := os.ReadFile(report)
	require.NoError(t, err)
	var plan database.DateRepairPlan
	require.NoError(t, json.Unmarshal(contents, &plan))
	require.Len(t, plan.Changes, 1)
	require.Equal(t, "2026-11-01", plan.Changes[0].After)
	var before models.Schedule
	require.NoError(t, db.First(&before).Error)
	require.Equal(t, "2025-11-01", before.ScheduleDate)
	require.Error(t, run([]string{"-db", path, "-report", report})) // Never overwrite a report.
	require.NoError(t, run([]string{"-db", path, "-report", report, "-apply", "-backup", backup}))
	var after models.Schedule
	require.NoError(t, db.First(&after).Error)
	require.Equal(t, "2026-11-01", after.ScheduleDate)
	require.Error(t, run([]string{"-db", path, "-report", report, "-apply", "-backup", backup}))
}
