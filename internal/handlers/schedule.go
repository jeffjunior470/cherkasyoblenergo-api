package handlers

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"cherkasyoblenergo-api/internal/config"
	"cherkasyoblenergo-api/internal/models"
	"cherkasyoblenergo-api/internal/utils"
)

func GetAPIInfo() fiber.Handler {
	return func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"name":    "cherkasyoblenergo-api",
			"version": strings.TrimPrefix(config.AppVersion, "v"),
			"endpoints": fiber.Map{
				"blackout-schedule": fiber.Map{
					"path":        "/cherkasyoblenergo/api/blackout-schedule",
					"method":      "GET",
					"description": "Get electricity blackout schedules",
					"parameters": []fiber.Map{
						{
							"name":        "option",
							"type":        "string",
							"required":    true,
							"description": "Filter option",
							"values":      []string{"all", "latest_n", "by_date", "by_schedule_date"},
						},
						{
							"name":        "date",
							"type":        "string",
							"required":    false,
							"description": "Date in YYYY-MM-DD format, or 'today', 'tomorrow'",
						},
						{
							"name":        "limit",
							"type":        "integer",
							"required":    false,
							"description": fmt.Sprintf("Number of records to return, up to %d (for latest_n and by_schedule_date options)", maxLimit),
						},
						{
							"name":        "formatted",
							"type":        "integer",
							"required":    false,
							"description": "Set to 1 for pretty-printed JSON with two-space indentation; otherwise JSON is compact",
							"values":      []int{0, 1},
						},
						{
							"name":        "queue",
							"type":        "string",
							"required":    false,
							"description": "Filter by specific queues (e.g. '1_1,2_1,3_2'). Format: X_Y where X is 1-6 and Y is 1-2",
						},
					},
					"examples": []fiber.Map{
						{
							"description": "Get all schedules",
							"url":         "/cherkasyoblenergo/api/blackout-schedule?option=all",
						},
						{
							"description": "Get latest 5 schedules",
							"url":         "/cherkasyoblenergo/api/blackout-schedule?option=latest_n&limit=5",
						},
						{
							"description": "Get schedule for today",
							"url":         "/cherkasyoblenergo/api/blackout-schedule?option=by_schedule_date&date=today",
						},
						{
							"description": "Get schedule for specific date with queue filter",
							"url":         "/cherkasyoblenergo/api/blackout-schedule?option=by_schedule_date&date=2025-12-25&queue=1_1,2_1",
						},
					},
				},
			},
			"source": "https://github.com/sigmanor/cherkasyoblenergo-api",
		})
	}
}

// maxLimit caps the limit parameter (roughly a year of schedules).
const maxLimit = 1000

type ScheduleFilter struct {
	Option    string `json:"option"`
	Date      string `json:"date"`
	Limit     int    `json:"limit"`
	Queue     string `json:"queue"`
	Formatted bool   `json:"formatted"`
	Format    string `json:"format"`
}

func parseAndValidateQueues(queueStr string) ([]string, error) {
	if strings.TrimSpace(queueStr) == "" {
		return []string{}, nil
	}

	tokens := strings.Split(queueStr, ",")

	queuePattern := regexp.MustCompile(`^[1-6]_[1-2]$`)

	seen := make(map[string]bool)
	result := []string{}

	for _, token := range tokens {
		queue := strings.TrimSpace(token)

		if !queuePattern.MatchString(queue) {
			return nil, fmt.Errorf("invalid queue value: '%s'. Each queue must match format X_Y where X is 1-6 and Y is 1-2", queue)
		}

		if !seen[queue] {
			seen[queue] = true
			result = append(result, queue)
		}
	}

	return result, nil
}

func getQueueValue(schedule *models.Schedule, queueName string) string {
	switch queueName {
	case "1_1":
		return schedule.Col1_1
	case "1_2":
		return schedule.Col1_2
	case "2_1":
		return schedule.Col2_1
	case "2_2":
		return schedule.Col2_2
	case "3_1":
		return schedule.Col3_1
	case "3_2":
		return schedule.Col3_2
	case "4_1":
		return schedule.Col4_1
	case "4_2":
		return schedule.Col4_2
	case "5_1":
		return schedule.Col5_1
	case "5_2":
		return schedule.Col5_2
	case "6_1":
		return schedule.Col6_1
	case "6_2":
		return schedule.Col6_2
	default:
		return ""
	}
}

func buildFilteredResponse(schedules []models.Schedule, queueNames []string) []map[string]interface{} {
	result := make([]map[string]interface{}, len(schedules))
	for i, schedule := range schedules {
		resultMap := map[string]interface{}{
			"id":            schedule.ID,
			"news_id":       schedule.NewsID,
			"title":         schedule.Title,
			"date":          schedule.Date,
			"schedule_date": schedule.ScheduleDate,
		}

		for _, queueName := range queueNames {
			resultMap[queueName] = getQueueValue(&schedule, queueName)
		}

		result[i] = resultMap
	}
	return result
}

func resolveDateValue(dateStr string) string {
	now := utils.NowKyiv()
	switch strings.ToLower(dateStr) {
	case "today":
		return now.Format("2006-01-02")
	case "tomorrow":
		return now.AddDate(0, 0, 1).Format("2006-01-02")
	default:
		return dateStr
	}
}

// sqliteUTC formats t the way SQLite's datetime() returns it.
func sqliteUTC(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05")
}

// newestFirst compares instants, not the stored text, whose offsets may differ.
const newestFirst = "datetime(date) desc, news_id desc"

func handleScheduleRequest(c *fiber.Ctx, db *gorm.DB, filter ScheduleFilter) error {
	if filter.Format == "" {
		filter.Format = "json"
	}
	if filter.Format != "json" && filter.Format != "html" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid format parameter, expected 'json' or 'html'"})
	}

	filter.Date = resolveDateValue(filter.Date)

	var schedules []models.Schedule
	query := db.Table("schedules")
	switch filter.Option {
	case "all":
		if err := query.Find(&schedules).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve records"})
		}
	case "latest_n":
		if filter.Limit <= 0 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid limit value, it must be greater than zero"})
		}
		if err := query.Order(newestFirst).Limit(filter.Limit).Find(&schedules).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve latest records"})
		}
	case "by_date":
		if filter.Date == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Date must be specified in YYYY-MM-DD format"})
		}
		day, err := time.ParseInLocation("2006-01-02", filter.Date, utils.KyivLocation)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid date format, expected YYYY-MM-DD"})
		}
		// Stored dates carry their own offsets; datetime() converts them to UTC.
		if err := query.Where("datetime(date) >= ? AND datetime(date) < ?", sqliteUTC(day), sqliteUTC(day.AddDate(0, 0, 1))).Find(&schedules).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve records by date"})
		}
	case "by_schedule_date":
		if filter.Date == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Date must be specified in YYYY-MM-DD format"})
		}
		if _, err := time.Parse("2006-01-02", filter.Date); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid date format, expected YYYY-MM-DD"})
		}
		if filter.Limit < 0 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid limit value, it must be greater than or equal to zero"})
		}

		scheduleQuery := db.Table("schedules").Where("schedule_date = ?", filter.Date).Order(newestFirst)
		if filter.Limit > 0 {
			scheduleQuery = scheduleQuery.Limit(filter.Limit)
		}
		if err := scheduleQuery.Find(&schedules).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to retrieve records"})
		}

		neededMore := filter.Limit == 0 || len(schedules) < filter.Limit
		if neededMore {
			var legacySchedules []models.Schedule
			legacyQuery := db.Table("schedules").Where("schedule_date = '' OR schedule_date IS NULL").Order(newestFirst)
			if err := legacyQuery.Find(&legacySchedules).Error; err == nil {
				for i := range legacySchedules {
					legacySchedules[i].ScheduleDate = utils.ExtractScheduleDateFromTitle(legacySchedules[i].Title, legacySchedules[i].Date)
					if legacySchedules[i].ScheduleDate == filter.Date {
						schedules = append(schedules, legacySchedules[i])
						if filter.Limit > 0 && len(schedules) >= filter.Limit {
							break
						}
					}
				}
			}
		}
	default:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid option parameter value"})
	}

	for i := range schedules {
		// Records saved by older versions hold UTC dates.
		schedules[i].Date = schedules[i].Date.In(utils.KyivLocation)
		if schedules[i].ScheduleDate == "" {
			schedules[i].ScheduleDate = utils.ExtractScheduleDateFromTitle(schedules[i].Title, schedules[i].Date)
		}
	}

	validatedQueues, err := parseAndValidateQueues(filter.Queue)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if filter.Format == "html" {
		day := ""
		if filter.Option == "by_schedule_date" {
			day = filter.Date
		}
		page, err := buildScheduleHTML(schedules, validatedQueues, day, utils.NowKyiv())
		if err != nil {
			return err
		}
		c.Type("html")
		return c.SendString(page)
	}

	var response interface{}
	if len(validatedQueues) == 0 {
		response = schedules
	} else {
		response = buildFilteredResponse(schedules, validatedQueues)
	}

	if filter.Formatted {
		body, err := json.MarshalIndent(response, "", "  ")
		if err != nil {
			return err
		}
		c.Type("json")
		return c.Send(body)
	}
	return c.JSON(response)
}

func GetSchedule(db *gorm.DB) fiber.Handler {
	return func(c *fiber.Ctx) error {
		filter := ScheduleFilter{
			Option:    c.Query("option"),
			Date:      c.Query("date"),
			Queue:     c.Query("queue"),
			Formatted: c.Query("formatted") == "1",
			Format:    c.Query("format", "json"),
		}

		if limitStr := c.Query("limit"); limitStr != "" {
			limit, err := strconv.Atoi(limitStr)
			if err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid limit parameter, expected integer value"})
			}
			if limit > maxLimit {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf("Invalid limit value, it must not exceed %d", maxLimit)})
			}
			filter.Limit = limit
		}

		return handleScheduleRequest(c, db, filter)
	}
}
