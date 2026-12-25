package parser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"cherkasyoblenergo-api/internal/models"
	"cherkasyoblenergo-api/internal/monitor"
)

func TestValidatedScheduleMixedFormatsAndFailures(t *testing.T) {
	cases := []struct {
		name, body string
		wantError  bool
	}{
		{"mixed", `<p>6.1 10:00 - 12:00</p><table><tr><td>1.2</td><td>22:00 – 00:00</td></tr></table>`, false},
		{"roman table", `<table><tr><td>6.І</td><td>22:00 - 24:00</td></tr></table>`, false},
		{"duplicate same", `<p>6.1 10:00 - 12:00</p><p>6.1 10:00–12:00</p>`, false},
		{"duplicate conflict", `<p>6.1 10:00 - 12:00</p><p>6.1 13:00 - 14:00</p>`, true},
		{"invalid time", `<p>6.1 25:00 - 26:00</p>`, true},
		{"invalid queue", `<p>7.1 10:00 - 12:00</p>`, true},
		{"broken second row", `<p>1.1 10:00 - 12:00</p><p>6.1 ?</p>`, true},
		{"missing value", `<p>1.1 10:00 - 12:00</p><p>6.1</p>`, true},
		{"reversed", `<p>6.1 16:00 - 14:00</p>`, true},
		{"overlap", `<p>6.1 10:00 - 13:00, 12:00 - 14:00</p>`, true},
		{"not cancelled", `<p>Графік не скасовано</p>`, true},
		{"global cancelled", `<p>Графік погодинних відключень на 6 жовтня скасовано.</p>`, false},
		{"explicit none", `<p>6.1: відключень немає</p>`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseValidatedSchedule(tc.body)
			if tc.wantError {
				require.Error(t, err)
				require.False(t, hasScheduleData(parsed))
			} else {
				require.NoError(t, err)
				require.True(t, hasScheduleData(parsed))
			}
		})
	}
	mixed, err := parseValidatedSchedule(cases[0].body)
	require.NoError(t, err)
	require.Equal(t, "10:00 - 12:00", mixed.Col6_1)
	require.Equal(t, "22:00 – 00:00", mixed.Col1_2)
}

func TestSyncPreservesWholeVersionWhenCoverageIsLost(t *testing.T) {
	for _, sameID := range []bool{true, false} {
		t.Run(fmt.Sprint(sameID), func(t *testing.T) {
			db := setupParserTestDB(t)
			published := time.Date(2026, 10, 6, 12, 0, 0, 0, kievLocation)
			first := scheduleNews{ID: 1, Date: published, Title: "Графік на 6 жовтня", HtmlBody: `<p>1.1 10:00 - 12:00</p><p>6.1 12:00 - 14:00</p>`}
			result, err := syncScheduleRecord(db, first)
			require.NoError(t, err)
			require.Equal(t, syncResultCreated, result)
			next := first
			next.Date = published.Add(time.Hour)
			if !sameID {
				next.ID = 2
			}
			next.HtmlBody = `<p>6.1 16:00 - 18:00</p>`
			result, err = syncScheduleRecord(db, next)
			require.NoError(t, err)
			require.Equal(t, syncResultRejected, result)
			var records []models.Schedule
			require.NoError(t, db.Find(&records).Error)
			require.Len(t, records, 1)
			require.Equal(t, "12:00 - 14:00", records[0].Col6_1)
			require.Equal(t, "10:00 - 12:00", records[0].Col1_1)
			status, err := monitor.Read(db)
			require.NoError(t, err)
			require.Len(t, status.Issues, 1)
			require.Equal(t, "incomplete_schedule", status.Issues[0].Code)
			next.HtmlBody = `<p>1.1 10:00 - 12:00</p><p>6.1 відключень немає</p>`
			_, err = syncScheduleRecord(db, next)
			require.NoError(t, err)
			status, err = monitor.Read(db)
			require.NoError(t, err)
			require.Empty(t, status.Issues)
			var updated models.Schedule
			require.NoError(t, db.Where("news_id = ?", next.ID).First(&updated).Error)
			require.Equal(t, "відключень немає", updated.Col6_1)
		})
	}
}

func TestSyncRejectsUnknownDateAndPreservesDataOnDBFailure(t *testing.T) {
	db := setupParserTestDB(t)
	news := scheduleNews{ID: 1, Date: time.Date(2026, 10, 6, 12, 0, 0, 0, kievLocation), Title: "Невідома дата", HtmlBody: `<p>6.1 10:00 - 12:00</p>`}
	result, err := syncScheduleRecord(db, news)
	require.NoError(t, err)
	require.Equal(t, syncResultRejected, result)
	var count int64
	require.NoError(t, db.Model(&models.Schedule{}).Count(&count).Error)
	require.Zero(t, count)
	news.Title = "Графік на 6 жовтня"
	_, err = syncScheduleRecord(db, news)
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_update BEFORE UPDATE ON schedules BEGIN SELECT RAISE(ABORT, 'test update failure'); END`).Error)
	news.HtmlBody = `<p>6.1 14:00 - 16:00</p>`
	_, err = syncScheduleRecord(db, news)
	require.Error(t, err)
	var stored models.Schedule
	require.NoError(t, db.First(&stored).Error)
	require.Equal(t, "10:00 - 12:00", stored.Col6_1)
}

func TestSyncCycleReportsFailureAndRecoversWithoutAgeThreshold(t *testing.T) {
	db := setupParserTestDB(t)
	now := time.Date(2026, 10, 6, 12, 0, 0, 0, kievLocation)
	setTestNow(t, now)
	body := `<p>1.1 10:00 - 12:00</p><p>6.1 12:00 - 14:00</p>`
	sourceFailure, detailFailure := false, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if sourceFailure {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if request.URL.Path == "/api/v1/posts/category/news" {
			fmt.Fprint(w, `{"success":true,"data":{"content":[{"id":1,"title":"Графік погодинних відключень на 6 жовтня","slug":"schedule","publishedAt":"2026-10-06T12:00:00"}]}}`)
			return
		}
		if detailFailure {
			w.WriteHeader(503)
			return
		}
		require.NoError(t, json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "data": map[string]string{"content": body}}))
	}))
	t.Cleanup(server.Close)
	run := func() {
		require.NoError(t, runNewsSync(context.Background(), db, server.Client(), server.URL+"/api/v1/posts/category/news"))
	}
	run()
	initial, err := monitor.Read(db)
	require.NoError(t, err)
	require.Equal(t, "ok", initial.Result)
	require.NotNil(t, initial.LastSuccess)
	require.NotNil(t, initial.LastChange)
	body = `<p>6.1 16:00 - 18:00</p>`
	now = now.Add(time.Hour)
	nowFunc = func() time.Time { return now }
	run()
	partial, err := monitor.Read(db)
	require.NoError(t, err)
	require.Equal(t, "partial_error", partial.Result)
	require.Len(t, partial.Issues, 1)
	require.True(t, partial.LastSuccess.Equal(*initial.LastSuccess))
	body = `<p>1.1 10:00 - 12:00</p><p>6.1 16:00 - 18:00</p>`
	run()
	recovered, err := monitor.Read(db)
	require.NoError(t, err)
	require.Equal(t, "ok", recovered.Result)
	require.Empty(t, recovered.Issues)
	now = now.Add(48 * time.Hour)
	run()
	unchanged, err := monitor.Read(db)
	require.NoError(t, err)
	require.Equal(t, "ok", unchanged.Result)
	require.True(t, unchanged.LastChange.Equal(*recovered.LastChange))
	require.True(t, unchanged.LastSuccess.Equal(now))
	detailFailure = true
	run()
	broken, err := monitor.Read(db)
	require.NoError(t, err)
	require.Equal(t, "partial_error", broken.Result)
	require.Equal(t, "detail_fetch_failed", broken.Issues[0].Code)
	detailFailure = false
	run()
	restored, err := monitor.Read(db)
	require.NoError(t, err)
	require.Equal(t, "ok", restored.Result)
	require.Empty(t, restored.Issues)
	sourceFailure = true
	require.Error(t, runNewsSync(context.Background(), db, server.Client(), server.URL+"/api/v1/posts/category/news"))
	failed, err := monitor.Read(db)
	require.NoError(t, err)
	require.Equal(t, "error", failed.Result)
	require.Equal(t, "source_fetch_failed", failed.ErrorCode)
}
