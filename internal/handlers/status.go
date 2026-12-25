package handlers

import (
	"fmt"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"html"
	"strings"
	"time"

	"cherkasyoblenergo-api/internal/monitor"
	"cherkasyoblenergo-api/internal/utils"
)

func GetStatus(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		status, err := monitor.Read(db)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read update status"})
		}
		return c.JSON(status)
	}
}

func buildSyncStatusHTML(status monitor.Status) string {
	var b strings.Builder
	b.WriteString(`<section class="sync-status"><h2>Стан оновлення</h2>`)
	display := func(label string, value *time.Time) {
		text := "ще не було"
		if value != nil {
			text = value.In(utils.KyivLocation).Format("02.01.2006 15:04:05")
		}
		b.WriteString("<p>" + label + ": " + html.EscapeString(text) + "</p>")
	}
	display("Остання спроба", status.LastAttempt)
	display("Успішна перевірка", status.LastSuccess)
	display("Зміна графіка", status.LastChange)
	if status.Result == "checking" {
		b.WriteString("<p>Виконується перевірка джерела.</p>")
	}
	if status.ErrorCode != "" {
		b.WriteString(`<p class="sync-warning" role="alert">Помилка оновлення джерела. Показано останні збережені графіки.</p>`)
	}
	for _, issue := range status.Issues {
		message := fmt.Sprintf("Проблема оновлення новини %d", issue.NewsID)
		if issue.ScheduleDate != "" {
			message += " на " + formatScheduleDate(issue.ScheduleDate)
		}
		b.WriteString(`<p class="sync-warning" role="alert">` + html.EscapeString(message) + `: ` + html.EscapeString(syncIssueDescription(issue.Code)) + `. Показано останній перевірений графік, якщо він є.</p>`)
	}
	b.WriteString("</section>")
	return b.String()
}

func syncIssueDescription(code string) string {
	switch code {
	case "incomplete_schedule":
		return "Нова версія графіка розпізнана не повністю"
	case "invalid_schedule":
		return "Не вдалося однозначно розпізнати графік"
	case "invalid_schedule_date":
		return "Не вдалося визначити дату графіка"
	case "detail_fetch_failed":
		return "Не вдалося завантажити новину"
	case "invalid_publication_date":
		return "Не вдалося визначити дату публікації"
	case "missing_post_slug":
		return "Джерело не надало посилання на новину"
	default:
		return "Не вдалося оновити графік"
	}
}
