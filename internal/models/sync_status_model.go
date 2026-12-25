package models

import "time"

// SyncState stores facts about polling, not age-based freshness estimates.
type SyncState struct {
	ID          uint       `gorm:"primaryKey" json:"-"`
	LastAttempt *time.Time `json:"last_attempt"`
	LastSuccess *time.Time `json:"last_success"`
	LastChange  *time.Time `json:"last_change"`
	Result      string     `json:"result"`
	ErrorCode   string     `json:"error_code,omitempty"`
}

type SyncIssue struct {
	NewsID       int       `gorm:"primaryKey;autoIncrement:false" json:"news_id"`
	ScheduleDate string    `gorm:"index" json:"schedule_date"`
	PublishedAt  time.Time `json:"published_at"`
	AttemptedAt  time.Time `json:"attempted_at"`
	Code         string    `json:"code"`
	Active       bool      `gorm:"index" json:"-"`
}
