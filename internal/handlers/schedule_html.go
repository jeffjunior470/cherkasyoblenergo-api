package handlers

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cherkasyoblenergo-api/internal/models"
)

const minutesPerDay = 24 * 60

var (
	allQueues = []string{"1_1", "1_2", "2_1", "2_2", "3_1", "3_2", "4_1", "4_2", "5_1", "5_2", "6_1", "6_2"}

	// The optional trailing zero tolerates a typo seen in published schedules ("21:000").
	slotPattern = regexp.MustCompile(`^(\d{2}):(\d{2})\s*[-–]\s*(\d{2}):(\d{2})0?$`)

	// Accusative case, as in "на середу".
	weekdays = [...]string{"неділю", "понеділок", "вівторок", "середу", "четвер", "п’ятницю", "суботу"}
	months   = [...]string{"січня", "лютого", "березня", "квітня", "травня", "червня", "липня", "серпня", "вересня", "жовтня", "листопада", "грудня"}

	//go:embed schedule.gohtml
	scheduleTemplateSource string

	scheduleTemplate = template.Must(template.New("schedule").Funcs(template.FuncMap{
		"clock":     clock,
		"hours":     func(minutes int) float64 { return float64(minutes) / 60 },
		"join":      func(items []string) string { return strings.Join(items, ", ") },
		"axisHours": func() []int { return []int{0, 3, 6, 9, 12, 15, 18, 21, 24} },
		"notMajor":  func(hour int) bool { return hour%6 != 0 },
	}).Parse(scheduleTemplateSource))
)

// timeSlot is an outage interval in minutes from midnight.
type timeSlot struct {
	Start, End int
}

func (s timeSlot) WholeHours() bool { return s.Start%60 == 0 && s.End%60 == 0 }

func (s timeSlot) ShortLabel() string {
	if s.WholeHours() {
		return fmt.Sprintf("%02d–%02d", s.Start/60, s.End/60)
	}
	return clock(s.Start) + "–" + clock(s.End)
}

type queueView struct {
	Key, Label string
}

type rowView struct {
	queueView
	First     bool
	Raw       string // original text when it is not a list of intervals
	Slots     []timeSlot
	SlotsJSON string
	Total     string
}

type changesView struct {
	None, All bool
	Queues    []string
}

type versionView struct {
	Title        string
	NewsID       int
	Published    string
	Meta         string
	ScheduleDate string
	From         int // first minute the publication covers
	HasTimeline  bool
	Rows         []rowView
	Changes      *changesView
}

type groupView struct {
	Heading  string
	Latest   versionView
	Previous []versionView
}

type pageView struct {
	Heading, Subtitle     string
	StylesheetURL         string
	ScriptURL             string
	Day                   string
	IsToday, IsTomorrow   bool
	TodayURL, TomorrowURL string
	QueueParam            string
	Queues                []queueView
	ChipCols, ChipRows    int
	Groups                []groupView
}

// buildScheduleHTML renders the schedule page. day is the requested schedule date (YYYY-MM-DD),
// or empty when the result may span several dates. queueFilter is empty when all queues are shown.
func buildScheduleHTML(schedules []models.Schedule, queueFilter []string, day string, now time.Time) (string, error) {
	queues := queueFilter
	if len(queues) == 0 {
		queues = allQueues
	}

	page := pageView{
		Heading:       "Графіки відключень електроенергії",
		StylesheetURL: assetURL("schedule.css"),
		ScriptURL:     assetURL("schedule.js"),
		Day:           day,
		IsToday:       day == now.Format("2006-01-02"),
		IsTomorrow:    day == now.AddDate(0, 0, 1).Format("2006-01-02"),
		QueueParam:    strings.Join(queueFilter, ","),
		ChipRows:      min(2, len(queues)),
		Groups:        buildGroups(schedules, queues),
	}
	page.ChipCols = (len(queues) + page.ChipRows - 1) / page.ChipRows
	page.TodayURL = dayURL("today", page.QueueParam)
	page.TomorrowURL = dayURL("tomorrow", page.QueueParam)
	for _, q := range queues {
		page.Queues = append(page.Queues, newQueueView(q))
	}

	if day != "" {
		page.Heading = "Графік відключень на " + longDate(day)
		if len(page.Groups) > 0 {
			page.Subtitle = page.Groups[0].Latest.Meta
		}
	} else if len(schedules) > 0 {
		page.Subtitle = fmt.Sprintf("Публікацій: %d", len(schedules))
	}

	var b bytes.Buffer
	if err := scheduleTemplate.Execute(&b, page); err != nil {
		return "", fmt.Errorf("failed to render schedule page: %w", err)
	}
	return b.String(), nil
}

// buildGroups puts publications for the same date together, newest first.
func buildGroups(schedules []models.Schedule, queues []string) []groupView {
	sorted := slices.Clone(schedules)
	sort.SliceStable(sorted, func(i, j int) bool {
		if !sorted[i].Date.Equal(sorted[j].Date) {
			return sorted[i].Date.After(sorted[j].Date)
		}
		return sorted[i].NewsID > sorted[j].NewsID
	})

	var keys []string
	versions := map[string][]*models.Schedule{}
	for i := range sorted {
		sch := &sorted[i]
		key := sch.ScheduleDate
		if key == "" {
			// Publications without a schedule date are unrelated: keep each one separate.
			key = fmt.Sprintf("%s#%d", sch.Date.Format("2006-01-02"), sch.NewsID)
		}
		if _, ok := versions[key]; !ok {
			keys = append(keys, key)
		}
		versions[key] = append(versions[key], sch)
	}
	sort.SliceStable(keys, func(i, j int) bool { return keys[i] > keys[j] })

	groups := make([]groupView, 0, len(keys))
	for _, key := range keys {
		var group groupView
		for i, sch := range versions[key] {
			version := buildVersion(sch, queues)
			if i+1 < len(versions[key]) {
				version.Changes = compareVersions(sch, versions[key][i+1], queues)
			}
			if i == 0 {
				group.Latest = version
			} else {
				group.Previous = append(group.Previous, version)
			}
		}
		group.Heading = group.Latest.Title
		if group.Latest.ScheduleDate != "" {
			group.Heading = "На " + longDate(group.Latest.ScheduleDate)
		}
		groups = append(groups, group)
	}
	return groups
}

func buildVersion(sch *models.Schedule, queues []string) versionView {
	version := versionView{
		Title:        sch.Title,
		NewsID:       sch.NewsID,
		Published:    publishedAt(sch.Date),
		ScheduleDate: sch.ScheduleDate,
	}
	version.Meta = fmt.Sprintf("Опубліковано %s, новина № %d", version.Published, sch.NewsID)

	previousMain := ""
	for _, q := range queues {
		row := rowView{queueView: newQueueView(q), First: q[:1] != previousMain}
		previousMain = q[:1]

		value := getQueueValue(sch, q)
		slots, ok := parseSlots(value)
		if ok {
			version.HasTimeline = true
			row.Slots = slots
			row.SlotsJSON = slotsJSON(slots)
			row.Total = totalDuration(slots)
		} else {
			row.Raw = value
		}
		version.Rows = append(version.Rows, row)
	}
	if version.HasTimeline {
		version.From = coveredFrom(sch)
	}
	return version
}

// coveredFrom estimates the minute a publication starts to describe. Updates published on the day
// they apply to usually omit the hours that have already passed, so those hours are unknown
// rather than outage-free.
func coveredFrom(sch *models.Schedule) int {
	if sch.Date.Format("2006-01-02") != sch.ScheduleDate {
		return 0
	}
	from := sch.Date.Hour() * 60
	for _, q := range allQueues {
		if slots, ok := parseSlots(getQueueValue(sch, q)); ok && len(slots) > 0 {
			from = min(from, slots[0].Start)
		}
	}
	return from
}

// compareVersions lists the queues that differ within the hours the newer version covers.
// It returns nil when the versions cannot be compared.
func compareVersions(newer, older *models.Schedule, queues []string) *changesView {
	from := coveredFrom(newer)
	if coveredFrom(older) > from {
		return nil
	}

	var changed []string
	for _, q := range queues {
		newSlots, newOK := parseSlots(getQueueValue(newer, q))
		oldSlots, oldOK := parseSlots(getQueueValue(older, q))
		if !newOK || !oldOK {
			return nil
		}
		var remaining []timeSlot
		for _, s := range oldSlots {
			if s.End > from {
				remaining = append(remaining, timeSlot{max(s.Start, from), s.End})
			}
		}
		if !slices.Equal(newSlots, remaining) {
			changed = append(changed, queueLabel(q))
		}
	}
	return &changesView{
		None:   len(changed) == 0,
		All:    len(changed) > 1 && len(changed) == len(queues),
		Queues: changed,
	}
}

// parseSlots reads "HH:MM - HH:MM" intervals separated by commas.
// ok is false when any part of the value is something else.
func parseSlots(value string) (slots []timeSlot, ok bool) {
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		m := slotPattern.FindStringSubmatch(part)
		if m == nil {
			return nil, false
		}
		var n [4]int
		for i := range n {
			n[i], _ = strconv.Atoi(m[i+1])
		}
		slot := timeSlot{n[0]*60 + n[1], n[2]*60 + n[3]}
		if n[1] > 59 || n[3] > 59 || slot.Start >= slot.End || slot.End > minutesPerDay {
			return nil, false
		}
		slots = append(slots, slot)
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Start < slots[j].Start })
	return slots, true
}

func slotsJSON(slots []timeSlot) string {
	pairs := make([][2]int, len(slots))
	for i, s := range slots {
		pairs[i] = [2]int{s.Start, s.End}
	}
	body, _ := json.Marshal(pairs) // integers always marshal
	return string(body)
}

func totalDuration(slots []timeSlot) string {
	total := 0
	for _, s := range slots {
		total += s.End - s.Start
	}
	switch {
	case total == 0:
		return "–"
	case total%60 == 0:
		return fmt.Sprintf("%d год", total/60)
	case total%60 == 30:
		return fmt.Sprintf("%d,5 год", total/60)
	default:
		return fmt.Sprintf("%d год %d хв", total/60, total%60)
	}
}

func newQueueView(q string) queueView { return queueView{Key: q, Label: queueLabel(q)} }

func queueLabel(q string) string { return strings.ReplaceAll(q, "_", ".") }

func clock(minutes int) string { return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60) }

func publishedAt(t time.Time) string {
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
		return t.Format("02.01.2006")
	}
	return t.Format("02.01.2006 о 15:04")
}

func longDate(value string) string {
	date, err := time.Parse("2006-01-02", value)
	if err != nil {
		return value
	}
	return fmt.Sprintf("%s, %d %s %d", weekdays[date.Weekday()], date.Day(), months[date.Month()-1], date.Year())
}

func dayURL(date, queueParam string) string {
	query := url.Values{"option": {"by_schedule_date"}, "date": {date}, "format": {"html"}}
	if queueParam != "" {
		query.Set("queue", queueParam)
	}
	return "?" + query.Encode()
}

// assetURL adds the file's modification time so browsers do not keep an outdated copy after a deploy.
func assetURL(name string) string {
	path := "/static/" + name
	info, err := os.Stat(filepath.Join("static", name))
	if err != nil {
		return path
	}
	return fmt.Sprintf("%s?v=%d", path, info.ModTime().Unix())
}
