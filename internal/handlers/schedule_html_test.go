package handlers

import (
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"cherkasyoblenergo-api/internal/models"
)

var htmlTestNow = time.Date(2026, 12, 2, 22, 0, 0, 0, time.UTC)

func renderPage(t *testing.T, schedules []models.Schedule, queues []string, day string) string {
	t.Helper()
	page, err := buildScheduleHTML(schedules, queues, day, htmlTestNow)
	require.NoError(t, err)
	return page
}

func TestParseSlots(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  []timeSlot
		ok    bool
	}{
		{"empty", "", nil, true},
		{"several, unsorted", "21:00 - 24:00, 08:30 - 11:00", []timeSlot{{510, 660}, {1260, 1440}}, true},
		{"no spaces", "22:00-24:00", []timeSlot{{1320, 1440}}, true},
		{"extra zero typo", "17:00 - 21:000", []timeSlot{{1020, 1260}}, true},
		{"statistics text", "– 130,5 години", nil, false},
		{"queues glued together", "22:00-24:001.2 17:00 - 20:00", nil, false},
		{"end before start", "10:00 - 08:00", nil, false},
		{"past midnight", "23:00 - 25:00", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseSlots(tt.value)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBuildScheduleHTML_SameDayUpdate(t *testing.T) {
	older := models.Schedule{NewsID: 5034, Title: "Графік", Date: time.Date(2026, 12, 1, 20, 27, 0, 0, time.UTC),
		ScheduleDate: "2026-12-02", Col1_1: "20:00 - 22:00", Col2_1: "08:00 - 11:00, 21:00 - 24:00"}
	newer := models.Schedule{NewsID: 5035, Title: "Оновлено графік", Date: time.Date(2026, 12, 2, 21, 23, 0, 0, time.UTC),
		ScheduleDate: "2026-12-02", Col2_1: "21:00 - 24:00"}

	page := renderPage(t, []models.Schedule{older, newer}, nil, "2026-12-02")

	assert.Contains(t, page, "<h1>Графік відключень на середу, 2 грудня 2026</h1>")
	assert.Contains(t, page, "Опубліковано 02.12.2026 о 21:23, новина № 5035")
	assert.Contains(t, page, "До 21:00: години, яких немає в цьому оновленні")
	assert.Contains(t, page, `style="--s:21;--e:24"`)
	assert.Contains(t, page, `data-slots="[[1260,1440]]"`)
	assert.Contains(t, page, "Відключень не вказано")
	// Queue 2.1 only lost hours that had already passed, so it did not change.
	assert.Contains(t, page, "змінилася черга <strong>1.1</strong>")
	assert.Contains(t, page, "Попередні версії: 1")
	assert.Contains(t, page, `format=html&amp;option=by_schedule_date" aria-current="page">Сьогодні`)
	assert.NotContains(t, page, "ZgotmplZ")
}

func TestBuildScheduleHTML_IdenticalUpdate(t *testing.T) {
	first := models.Schedule{NewsID: 1, Date: htmlTestNow, ScheduleDate: "2026-12-03", Col1_1: "00:00 - 02:00"}
	second := first
	second.NewsID = 2
	assert.Contains(t, renderPage(t, []models.Schedule{first, second}, nil, "2026-12-03"), "нічого не змінилося")
}

func TestBuildScheduleHTML_HalfHours(t *testing.T) {
	page := renderPage(t, []models.Schedule{{Date: htmlTestNow, ScheduleDate: "2026-12-03", Col1_1: "17:30 - 20:00"}}, []string{"1_1"}, "2026-12-03")
	assert.Contains(t, page, `style="--s:17.5;--e:20"`)
	assert.Contains(t, page, `<b class="long">17:30–20:00</b>`)
	assert.Contains(t, page, "2,5 год")
}

func TestBuildScheduleHTML_QueueFilter(t *testing.T) {
	page := renderPage(t, []models.Schedule{{Date: htmlTestNow, ScheduleDate: "2026-12-03"}}, []string{"4_1", "3_2"}, "2026-12-03")
	assert.Contains(t, page, `<button type="button" data-q="4_1"`)
	assert.NotContains(t, page, `data-q="1_1"`)
	assert.Contains(t, page, `name="queue" value="4_1,3_2"`)
	assert.Contains(t, page, "queue=4_1%2C3_2")
}

func TestBuildScheduleHTML_RawTextIsEscaped(t *testing.T) {
	page := renderPage(t, []models.Schedule{{Title: "<script>x</script>", Date: htmlTestNow, Col1_1: "– 130,5 <b>години</b>"}}, []string{"1_1"}, "")
	assert.Contains(t, page, "– 130,5 &lt;b&gt;години&lt;/b&gt;")
	assert.NotContains(t, page, "<script>x")
	assert.NotContains(t, page, `class="axis"`)
}

func TestBuildScheduleHTML_Empty(t *testing.T) {
	assert.Contains(t, renderPage(t, nil, nil, "2026-08-01"), "На цю дату графіка немає")
	assert.Contains(t, renderPage(t, nil, nil, ""), "Графіків не знайдено")
}

func TestGetSchedule_HTMLFormat(t *testing.T) {
	app := fiber.New()
	app.Get("/schedule", GetSchedule(setupTestDB()))

	for _, query := range []string{"option=all", "option=latest_n&limit=2", "option=by_date&date=today", "option=by_schedule_date&date=today&queue=2_1"} {
		t.Run(query, func(t *testing.T) {
			resp, err := app.Test(httptest.NewRequest("GET", "/schedule?format=html&"+query, nil))
			require.NoError(t, err)
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.Equal(t, fiber.StatusOK, resp.StatusCode)
			assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")
			assert.Contains(t, string(body), "</html>")
		})
	}
}
