package handlers

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"cherkasyoblenergo-api/internal/models"
	"cherkasyoblenergo-api/internal/monitor"
)

func newReliabilityDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(1)
	t.Cleanup(func() { connection.Close() })
	require.NoError(t, db.AutoMigrate(&models.Schedule{}, &models.SyncState{}, &models.SyncIssue{}))
	return db
}

func TestScheduleLegacyLimitUsesFinalOrder(t *testing.T) {
	db := newReliabilityDB(t)
	older := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.Schedule{NewsID: 1, Title: "Графік на 1 січня", Date: older, ScheduleDate: "2027-01-01", Col6_1: "10:00 - 12:00"}).Error)
	require.NoError(t, db.Create(&models.Schedule{NewsID: 2, Title: "Оновлено графік на 1 січня", Date: older.Add(time.Hour), Col6_1: "12:00 - 14:00"}).Error)
	app := fiber.New()
	app.Get("/schedule", GetSchedule(db))
	response, err := app.Test(httptest.NewRequest("GET", "/schedule?option=by_schedule_date&date=2027-01-01&queue=6_1&limit=1", nil))
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, 200, response.StatusCode)
	var data []map[string]interface{}
	require.NoError(t, json.NewDecoder(response.Body).Decode(&data))
	require.Len(t, data, 1)
	require.EqualValues(t, 2, data[0]["news_id"])
	require.Equal(t, "12:00 - 14:00", data[0]["6_1"])
}

func TestByDateUsesKyivDayAcrossDST(t *testing.T) {
	db := newReliabilityDB(t)
	timestamps := []string{"2026-03-28T21:59:00Z", "2026-03-28T22:00:00Z", "2026-03-29T20:59:00Z", "2026-03-29T21:00:00Z"}
	for i, value := range timestamps {
		published, err := time.Parse(time.RFC3339, value)
		require.NoError(t, err)
		require.NoError(t, db.Create(&models.Schedule{NewsID: i + 1, Date: published}).Error)
	}
	app := fiber.New()
	app.Get("/schedule", GetSchedule(db))
	response, err := app.Test(httptest.NewRequest("GET", "/schedule?option=by_date&date=2026-03-29", nil))
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, 200, response.StatusCode)
	var data []models.Schedule
	require.NoError(t, json.NewDecoder(response.Body).Decode(&data))
	require.Len(t, data, 2)
	require.Equal(t, 2, data[0].NewsID)
	require.Equal(t, 3, data[1].NewsID)
}

func TestStatusAndHTMLExposeProblemsWithoutChangingScheduleJSON(t *testing.T) {
	db := newReliabilityDB(t)
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.Schedule{NewsID: 10, Title: "Графік на 28 жовтня", Date: now, ScheduleDate: "2026-10-28", Col6_1: "10:00 - 12:00"}).Error)
	require.NoError(t, monitor.Begin(db, now))
	require.NoError(t, monitor.RecordIssue(db, models.SyncIssue{NewsID: 11, ScheduleDate: "2026-10-28", PublishedAt: now, AttemptedAt: now, Code: "incomplete_schedule"}))
	require.NoError(t, monitor.Finish(db, now, "partial_error", ""))
	app := fiber.New()
	app.Get("/status", GetStatus(db))
	app.Get("/schedule", GetSchedule(db))
	response, err := app.Test(httptest.NewRequest("GET", "/status", nil))
	require.NoError(t, err)
	var status map[string]interface{}
	require.NoError(t, json.NewDecoder(response.Body).Decode(&status))
	response.Body.Close()
	require.Equal(t, "partial_error", status["result"])
	require.NotContains(t, status, "stale")
	require.Len(t, status["issues"], 1)
	for _, format := range []string{"json", "html"} {
		response, err = app.Test(httptest.NewRequest("GET", "/schedule?option=by_schedule_date&date=2026-10-28&queue=6_1&format="+format, nil))
		require.NoError(t, err)
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		require.NoError(t, err)
		require.Equal(t, 200, response.StatusCode)
		if format == "html" {
			require.Contains(t, string(body), "Нова версія графіка розпізнана не повністю")
			require.Contains(t, string(body), "останній перевірений")
		} else {
			var data []map[string]interface{}
			require.NoError(t, json.Unmarshal(body, &data))
			require.Len(t, data, 1)
			require.Len(t, data[0], 6)
			require.Equal(t, "10:00 - 12:00", data[0]["6_1"])
		}
	}
	response, err = app.Test(httptest.NewRequest("GET", "/schedule?option=by_schedule_date&date=2026-10-29&queue=6_1&format=html", nil))
	require.NoError(t, err)
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	require.NoError(t, err)
	require.NotContains(t, string(body), "incomplete_schedule")
	require.NotContains(t, string(body), "10:00 - 12:00")
}
