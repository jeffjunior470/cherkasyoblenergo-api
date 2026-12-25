package database

import (
	"errors"
	"fmt"
	"os"
	"time"

	"gorm.io/gorm"
)

func checkNewBackupPath(path string) error {
	if path == "" {
		return errors.New("a new backup path is required")
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("backup path already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func BackupSQLite(db *gorm.DB, path string) error {
	if err := checkNewBackupPath(path); err != nil {
		return err
	}
	return db.Exec("VACUUM INTO ?", path).Error
}

// Back up an existing database before the additive diagnostics schema migration.
func BackupBeforeSyncMigration(db *gorm.DB) (string, error) {
	if !db.Migrator().HasTable("schedules") || (db.Migrator().HasTable("sync_states") && db.Migrator().HasTable("sync_issues")) {
		return "", nil
	}
	var databases []struct {
		Name string
		File string
	}
	if err := db.Raw("PRAGMA database_list").Scan(&databases).Error; err != nil {
		return "", err
	}
	for _, item := range databases {
		if item.Name == "main" && item.File != "" {
			path := item.File + ".before-sync-" + time.Now().UTC().Format("20060102T150405.000000000Z") + ".db"
			if err := BackupSQLite(db, path); err != nil {
				return "", fmt.Errorf("backup before diagnostics migration: %w", err)
			}
			return path, nil
		}
	}
	return "", nil // In-memory databases have no persistent data to back up.
}
