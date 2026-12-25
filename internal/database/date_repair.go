package database

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"cherkasyoblenergo-api/internal/models"
	"cherkasyoblenergo-api/internal/utils"
)

type DateRepair struct {
	ID          uint      `json:"id"`
	NewsID      int       `json:"news_id"`
	Title       string    `json:"title"`
	PublishedAt time.Time `json:"published_at"`
	Before      string    `json:"before"`
	After       string    `json:"after"`
}

type DateRepairSkip struct {
	ID     uint   `json:"id"`
	NewsID int    `json:"news_id"`
	Reason string `json:"reason"`
}

type DateRepairPlan struct {
	Changes []DateRepair     `json:"changes"`
	Skipped []DateRepairSkip `json:"skipped"`
}

func PlanDateRepair(db *gorm.DB) (DateRepairPlan, error) {
	plan := DateRepairPlan{Changes: []DateRepair{}, Skipped: []DateRepairSkip{}}
	var schedules []models.Schedule
	if err := db.Order("id").Find(&schedules).Error; err != nil {
		return plan, err
	}
	for _, record := range schedules {
		date := utils.ExtractScheduleDateFromTitle(record.Title, record.Date)
		if date == "" {
			plan.Skipped = append(plan.Skipped, DateRepairSkip{record.ID, record.NewsID, "no unambiguous date in title"})
			continue
		}
		if date != record.ScheduleDate {
			plan.Changes = append(plan.Changes, DateRepair{record.ID, record.NewsID, record.Title, record.Date, record.ScheduleDate, date})
		}
	}
	return plan, nil
}

// ApplyDateRepair requires the reviewed plan to still match the database.
// VACUUM INTO creates a consistent SQLite backup, including committed WAL data.
func ApplyDateRepair(db *gorm.DB, expected DateRepairPlan, backupPath string) error {
	if err := checkNewBackupPath(backupPath); err != nil {
		return err
	}
	current, err := PlanDateRepair(db)
	if err != nil {
		return err
	}
	if !sameDateRepairPlan(current, expected) {
		return errors.New("database no longer matches the reviewed repair plan")
	}
	if len(expected.Changes) == 0 {
		return nil
	}
	if err := BackupSQLite(db, backupPath); err != nil {
		return fmt.Errorf("create SQLite backup: %w", err)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		current, err := PlanDateRepair(tx)
		if err != nil {
			return err
		}
		if !sameDateRepairPlan(current, expected) {
			return errors.New("database changed after backup; no repairs applied")
		}
		for _, change := range expected.Changes {
			result := tx.Model(&models.Schedule{}).Where("id = ?", change.ID).Update("schedule_date", change.After)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("schedule %d changed during repair", change.ID)
			}
		}
		return nil
	})
}

func sameDateRepairPlan(a, b DateRepairPlan) bool {
	if len(a.Changes) != len(b.Changes) || len(a.Skipped) != len(b.Skipped) {
		return false
	}
	for i, left := range a.Changes {
		right := b.Changes[i]
		if left.ID != right.ID || left.NewsID != right.NewsID || left.Title != right.Title || left.Before != right.Before || left.After != right.After || !left.PublishedAt.Equal(right.PublishedAt) {
			return false
		}
	}
	for i, left := range a.Skipped {
		if left != b.Skipped[i] {
			return false
		}
	}
	return true
}
