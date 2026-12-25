package parser

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"cherkasyoblenergo-api/internal/models"
)

var errNoSchedule = errors.New("no schedule rows found")
var queueRowPattern = regexp.MustCompile(`(?i)^(?:черга\s*)?([0-9]{1,2})\s*[._]\s*([0-9]{1,2}|[іil]+)\.?:?\s*(.*)$`)
var intervalPattern = regexp.MustCompile(`^(\d{1,2}):(\d{2})\s*[-–—]\s*(\d{1,2}):(\d{2})$`)
var globalCancellationPattern = regexp.MustCompile(`^(?:гпв|графіки?(?: погодинних (?:відключень|вимкнень))?)(?: на [0-9]{1,2} [а-яіїєґ]+(?: [0-9]{4}(?: року)?)?)? скасовано[.!]?$`)

// Validation does not change the public text representation of valid intervals.
func validatedQueueValue(value string) (string, error) {
	lower := strings.ToLower(normalizeTimeRanges(value))
	switch lower {
	case "скасовано", "відключень немає", "без відключень", "не відключається", "не вимикається", "відсутні відключення":
		return "none", nil
	}
	type interval struct{ start, end int }
	var intervals []interval
	for _, part := range strings.Split(lower, ",") {
		match := intervalPattern.FindStringSubmatch(strings.TrimSpace(part))
		if match == nil {
			return "", errors.New("unrecognized outage interval")
		}
		values := [4]int{}
		for i := range values {
			values[i], _ = strconv.Atoi(match[i+1])
		}
		if values[0] > 23 || values[1] > 59 || values[2] > 24 || values[3] > 59 || (values[2] == 24 && values[3] != 0) {
			return "", errors.New("outage time is outside the day")
		}
		start, end := values[0]*60+values[1], values[2]*60+values[3]
		if end == 0 && start > 0 {
			end = 24 * 60
		}
		if end <= start {
			return "", errors.New("outage interval has no unambiguous end")
		}
		intervals = append(intervals, interval{start, end})
	}
	sort.Slice(intervals, func(i, j int) bool { return intervals[i].start < intervals[j].start })
	parts := make([]string, len(intervals))
	for i, item := range intervals {
		if i > 0 && item.start < intervals[i-1].end {
			return "", errors.New("overlapping outage intervals")
		}
		parts[i] = fmt.Sprintf("%d-%d", item.start, item.end)
	}
	return strings.Join(parts, ","), nil
}

func parseValidatedSchedule(htmlBody string) (models.Schedule, error) {
	var data models.Schedule
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlBody))
	if err != nil {
		return data, err
	}
	doc.Find("br").ReplaceWithHtml("\n")
	seen := make(map[string]string)
	var parseErr error
	accept := func(label, value string) {
		if parseErr != nil {
			return
		}
		match := queueRowPattern.FindStringSubmatch(normalizeSpaces(label + " " + value))
		if match == nil {
			return
		}
		main, _ := strconv.Atoi(match[1])
		subValue := strings.ToLower(match[2])
		sub, _ := strconv.Atoi(subValue)
		if subValue == "і" || subValue == "i" || subValue == "l" {
			sub = 1
		}
		if subValue == "іі" || subValue == "ii" || subValue == "ll" {
			sub = 2
		}
		if main < 1 || main > 6 || sub < 1 || sub > 2 {
			parseErr = errors.New("invalid queue label")
			return
		}
		raw := normalizeTimeRanges(match[3])
		canonical, err := validatedQueueValue(raw)
		if err != nil {
			parseErr = fmt.Errorf("queue %d.%d: %w", main, sub, err)
			return
		}
		key := fmt.Sprintf("%d_%d", main, sub)
		if previous, exists := seen[key]; exists && previous != canonical {
			parseErr = errors.New("conflicting duplicate queue")
			return
		}
		seen[key] = canonical
		setQueueValue(&data, main, sub, raw)
	}
	doc.Find("p, div").Each(func(_ int, s *goquery.Selection) {
		if s.Find("p, div, table").Length() > 0 || s.ParentsFiltered("table").Length() > 0 {
			return
		}
		for _, line := range strings.Split(s.Text(), "\n") {
			text := normalizeSpaces(line)
			if strings.HasPrefix(text, "0") {
				continue
			} // A numeric calendar date is not a queue.
			accept("", text)
		}
	})
	doc.Find("table tr").Each(func(_ int, tr *goquery.Selection) {
		if tr.Find("th").Length() > 0 {
			return
		}
		cells := tr.Find("td")
		if cells.Length() < 2 {
			return
		}
		label := normalizeSpaces(cells.First().Text())
		if queueRowPattern.MatchString(label) {
			accept(label, cells.Last().Text())
		}
	})
	if parseErr != nil {
		return models.Schedule{}, parseErr
	}
	if len(seen) > 0 {
		return data, nil
	}
	text := strings.ToLower(normalizeSpaces(doc.Text()))
	if globalCancellationPattern.MatchString(text) {
		for i := 1; i <= 6; i++ {
			for j := 1; j <= 2; j++ {
				setQueueValue(&data, i, j, "скасовано")
			}
		}
		return data, nil
	}
	return data, errNoSchedule
}

func queueValues(s models.Schedule) []string {
	return []string{s.Col1_1, s.Col1_2, s.Col2_1, s.Col2_2, s.Col3_1, s.Col3_2, s.Col4_1, s.Col4_2, s.Col5_1, s.Col5_2, s.Col6_1, s.Col6_2}
}

func preservesCoverage(previous, incoming models.Schedule) bool {
	oldValues, newValues := queueValues(previous), queueValues(incoming)
	for i, old := range oldValues {
		if strings.TrimSpace(old) != "" && strings.TrimSpace(newValues[i]) == "" {
			return false
		}
	}
	return true
}
