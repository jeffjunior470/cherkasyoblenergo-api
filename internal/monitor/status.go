package monitor

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"cherkasyoblenergo-api/internal/models"
)

type Status struct {
	models.SyncState
	Issues []models.SyncIssue `json:"issues"`
}

func Read(db *gorm.DB) (Status, error) {
	result := Status{SyncState: models.SyncState{ID: 1, Result: "never_checked"}, Issues: []models.SyncIssue{}}
	var state models.SyncState
	found := db.Where("id = ?", 1).Find(&state)
	if found.Error != nil {
		return result, found.Error
	}
	if found.RowsAffected > 0 {
		result.SyncState = state
	}

	if err := db.Where("active = ?", true).Order("schedule_date desc, news_id desc").Find(&result.Issues).Error; err != nil {
		return result, err
	}
	if len(result.Issues) > 0 && result.Result == "ok" {
		result.Result = "partial_error"
	}
	return result, nil
}

func Begin(db *gorm.DB, now time.Time) error {
	return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.Assignments(map[string]interface{}{"last_attempt": now, "result": "checking", "error_code": ""})}).Create(&models.SyncState{ID: 1, LastAttempt: &now, Result: "checking"}).Error
}

func Finish(db *gorm.DB, now time.Time, result, errorCode string) error {
	updates := map[string]interface{}{"result": result, "error_code": errorCode}
	if result == "ok" {
		updates["last_success"] = now
	}
	return db.Model(&models.SyncState{}).Where("id = ?", 1).Updates(updates).Error
}

func RecordIssue(db *gorm.DB, issue models.SyncIssue) error {
	issue.Active = true
	return db.Clauses(clause.OnConflict{UpdateAll: true}).Create(&issue).Error
}

// A successful older article must not clear a failed newer revision.
func Resolve(db *gorm.DB, newsID int, scheduleDate string, publishedAt time.Time) error {
	var issues []models.SyncIssue
	if err := db.Where("active = ? AND (news_id = ? OR schedule_date = ?)", true, newsID, scheduleDate).Find(&issues).Error; err != nil {
		return err
	}
	for _, issue := range issues {
		if issue.NewsID == newsID || issue.PublishedAt.Before(publishedAt) || (issue.PublishedAt.Equal(publishedAt) && issue.NewsID <= newsID) {
			if err := db.Model(&models.SyncIssue{}).Where("news_id = ?", issue.NewsID).Update("active", false).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// A persisted checking state from a prior process is an interrupted attempt,
// not evidence that a poll is still running in this process.
func MarkInterrupted(db *gorm.DB) error {
	return db.Model(&models.SyncState{}).Where("id = ? AND result = ?", 1, "checking").Updates(map[string]interface{}{"result": "error", "error_code": "sync_interrupted"}).Error
}

// RecordChange is called inside the same transaction as the accepted schedule.
func RecordChange(db *gorm.DB, now time.Time) error {
	return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.Assignments(map[string]interface{}{"last_change": now})}).Create(&models.SyncState{ID: 1, LastChange: &now, Result: "never_checked"}).Error
}
