package middleware

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"

	"cherkasyoblenergo-api/internal/config"
	"cherkasyoblenergo-api/internal/database"
	"cherkasyoblenergo-api/internal/models"
)

func TestIsSQLiteBusy_ActualDriverError(t *testing.T) {
	db, err := database.ConnectDB(config.Config{DBName: filepath.Join(t.TempDir(), "locked.db"), LogLevel: "silent"})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	require.NoError(t, db.Exec("CREATE TABLE lock_test (id INTEGER PRIMARY KEY)").Error)

	ctx := context.Background()
	first, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	defer first.Close()
	second, err := sqlDB.Conn(ctx)
	require.NoError(t, err)
	defer second.Close()
	_, err = second.ExecContext(ctx, "PRAGMA busy_timeout=0")
	require.NoError(t, err)
	tx, err := first.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "INSERT INTO lock_test VALUES (1)")
	require.NoError(t, err)
	_, err = second.ExecContext(ctx, "INSERT INTO lock_test VALUES (2)")
	require.Error(t, err)
	require.True(t, isSQLiteBusy(err))
	require.True(t, isSQLiteBusy(fmt.Errorf("transaction: %w", err)))
	require.False(t, isSQLiteBusy(nil))
	require.False(t, isSQLiteBusy(fmt.Errorf("unrelated error")))
}

func TestIPRateLimiter_CountsEveryConcurrentRequest(t *testing.T) {
	db, err := database.ConnectDB(config.Config{DBName: filepath.Join(t.TempDir(), "limits.db"), LogLevel: "silent"})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	require.NoError(t, db.AutoMigrate(&models.IPRateLimit{}))

	limiter := NewIPRateLimiter(db, 1000)
	defer limiter.Stop()
	app := fiber.New()
	app.Use(limiter.Middleware())
	app.Get("/", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	// All requests must fall into one window, so do not start at the end of a minute.
	if left := time.Until(time.Now().Truncate(time.Minute).Add(time.Minute)); left < 5*time.Second {
		time.Sleep(left)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 100)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := app.Test(httptest.NewRequest("GET", "/", nil), 10000); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	var entry models.IPRateLimit
	require.NoError(t, db.First(&entry).Error)
	require.Equal(t, 100, entry.RequestCount)

	// An expired window starts counting from one again.
	require.NoError(t, db.Model(&entry).Update("window_start", time.Now().Add(-5*time.Minute)).Error)
	_, err = app.Test(httptest.NewRequest("GET", "/", nil), 10000)
	require.NoError(t, err)
	var reset models.IPRateLimit
	require.NoError(t, db.First(&reset).Error)
	require.Equal(t, 1, reset.RequestCount)
}
