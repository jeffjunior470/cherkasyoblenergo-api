package parser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"

	"cherkasyoblenergo-api/internal/models"
	"cherkasyoblenergo-api/internal/monitor"
	"cherkasyoblenergo-api/internal/utils"
)

var kievLocation = utils.KyivLocation

var allowedDomains = []string{
	"cherkasyoblenergo.com",
	"gita.cherkasyoblenergo.com",
}

var privateIPBlocks = []string{
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"::1/128",
	"fc00::/7",
	"fe80::/10",
}

func isPrivateIP(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}

	for _, cidr := range privateIPBlocks {
		_, block, err := net.ParseCIDR(cidr)
		if err != nil {
			continue
		}
		if block.Contains(ip) {
			return true
		}
	}
	return false
}

func ValidateNewsURL(rawURL string) error {
	if rawURL == "" {
		return errors.New("URL cannot be empty")
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL format: %w", err)
	}

	if parsedURL.Scheme != "https" {
		return errors.New("only HTTPS URLs are allowed")
	}

	host := parsedURL.Hostname()
	if host == "" {
		return errors.New("URL must have a hostname")
	}

	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("failed to resolve hostname: %w", err)
	}

	for _, ip := range ips {
		if isPrivateIP(ip) {
			return errors.New("private IP addresses are not allowed")
		}
	}

	allowed := false
	for _, domain := range allowedDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			allowed = true
			break
		}
	}
	if !allowed {
		return errors.New("domain is not in the allowlist")
	}

	return nil
}

func createSecureHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid address: %w", err)
			}

			ips, err := net.LookupIP(host)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve hostname during dial: %w", err)
			}

			for _, ip := range ips {
				if isPrivateIP(ip) {
					return nil, fmt.Errorf("private IP addresses are not allowed during connection")
				}
			}

			return dialer.DialContext(ctx, network, addr)
		},
		MaxIdleConns:          10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: transport,
	}
}

var scheduleKeywords = []string{
	"погодин",
	"відключ",
	"вимкн",
	"оновл",
}

const postPublishedAtLayout = "2006-01-02T15:04:05"

// bodyCheckWindow limits how far back posts without schedule keywords in the title
// get their body fetched and checked for schedule patterns.
const bodyCheckWindow = 48 * time.Hour

var schedulePatternRe = regexp.MustCompile(`\b[1-6]\.[1-2]\.?:?\s*\d{1,2}:\d{2}`)

var nowFunc = time.Now

type postSummary struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Slug        string `json:"slug"`
	PublishedAt string `json:"publishedAt"`
}

type postsListResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Content []postSummary `json:"content"`
	} `json:"data"`
}

type postDetailResponse struct {
	Success bool `json:"success"`
	Data    struct {
		Content string `json:"content"`
	} `json:"data"`
}

type scheduleNews struct {
	ID       int
	Date     time.Time
	Title    string
	HtmlBody string
}

type syncResult string

const (
	syncResultCreated       syncResult = "created"
	syncResultUpdated       syncResult = "updated"
	syncResultUnchanged     syncResult = "unchanged"
	syncResultSkippedNoData syncResult = "skipped_no_schedule"
	syncResultDatabaseError syncResult = "database_error"
	syncResultRejected      syncResult = "rejected"
)

func StartCron(db *gorm.DB, newsURL string) *cron.Cron {
	if newsURL == "" {
		log.Fatal("NEWS_URL environment variable is required")
	}

	intervalStr := os.Getenv("PARSING_INTERVAL_MINUTES")
	interval := 5
	if intervalStr != "" {
		if parsed, err := strconv.Atoi(intervalStr); err == nil && parsed > 0 {
			interval = parsed
		}
	}
	cronSchedule := "@every " + strconv.Itoa(interval) + "m"

	c := cron.New()
	c.AddFunc(cronSchedule, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		FetchAndStoreNews(ctx, db, newsURL)
	})

	c.Start()
	return c
}

var isParsing int32

func FetchAndStoreNews(ctx context.Context, db *gorm.DB, newsURL string) {
	if !atomic.CompareAndSwapInt32(&isParsing, 0, 1) {
		log.Println("Parsing job already running, skipping")
		return
	}
	defer atomic.StoreInt32(&isParsing, 0)
	if err := ValidateNewsURL(newsURL); err != nil {
		if beginErr := monitor.Begin(db, nowFunc()); beginErr != nil {
			log.Printf("Cannot record sync attempt: %v", beginErr)
			return
		}
		if statusErr := monitor.Finish(db, nowFunc(), "error", "invalid_source_url"); statusErr != nil {
			log.Printf("Cannot record sync failure: %v", statusErr)
		}
		log.Printf("URL validation failed: %v", err)
		return
	}
	if err := runNewsSync(ctx, db, createSecureHTTPClient(), newsURL); err != nil {
		log.Printf("News sync failed: %v", err)
	}
}

func runNewsSync(ctx context.Context, db *gorm.DB, client *http.Client, newsURL string) (runErr error) {
	if err := monitor.Begin(db, nowFunc()); err != nil {
		return err
	}
	finished := false
	changed := false
	defer func() {
		if !finished && runErr != nil {
			runErr = errors.Join(runErr, monitor.Finish(db, nowFunc(), "error", "sync_failed"))
		}
	}()
	var issues []models.SyncIssue
	var loaded []int
	report := func(post postSummary, code string) {
		if code == "detail_loaded" {
			loaded = append(loaded, post.ID)
			return
		}
		published, _ := parsePublishedAt(post.PublishedAt)
		issues = append(issues, models.SyncIssue{NewsID: post.ID, ScheduleDate: utils.ExtractScheduleDateFromTitle(post.Title, published), PublishedAt: published, AttemptedAt: nowFunc(), Code: code})
	}
	news, fetchErr := fetchScheduleNews(ctx, client, newsURL, report)
	if fetchErr != nil {
		if err := monitor.Finish(db, nowFunc(), "error", "source_fetch_failed"); err != nil {
			return errors.Join(fetchErr, err)
		}
		finished = true
		return fetchErr
	}
	for _, id := range loaded {
		if err := db.Model(&models.SyncIssue{}).Where("news_id = ? AND code IN ?", id, []string{"detail_fetch_failed", "invalid_publication_date", "missing_post_slug"}).Update("active", false).Error; err != nil {
			return err
		}
	}
	for _, issue := range issues {
		if err := monitor.RecordIssue(db, issue); err != nil {
			return err
		}
	}
	sort.Slice(news, func(i, j int) bool {
		if news[i].Date.Equal(news[j].Date) {
			return news[i].ID < news[j].ID
		}
		return news[i].Date.Before(news[j].Date)
	})
	var syncErr error
	for _, item := range news {
		if ctx.Err() != nil {
			syncErr = ctx.Err()
			break
		}
		result, err := syncScheduleRecord(db.WithContext(ctx), item)
		if err != nil {
			syncErr = errors.Join(syncErr, err)
			continue
		}
		changed = changed || result == syncResultCreated || result == syncResultUpdated
	}
	status, err := monitor.Read(db)
	if err != nil {
		return err
	}
	result, code := "ok", ""
	if len(status.Issues) > 0 {
		result = "partial_error"
	}
	if syncErr != nil {
		result, code = "error", "sync_failed"
	}
	if err := monitor.Finish(db, nowFunc(), result, code); err != nil {
		return errors.Join(syncErr, err)
	}
	log.Printf("Sync completed: result=%s issues=%d changed=%t", result, len(status.Issues), changed)
	finished = true
	return syncErr
}

func buildScheduleFromNews(news scheduleNews) (models.Schedule, bool) {
	sch := parseScheduleData(news.HtmlBody)
	if !hasScheduleData(sch) {
		return models.Schedule{}, false
	}

	sch.NewsID = news.ID
	sch.Title = news.Title
	sch.Date = news.Date
	sch.ScheduleDate = utils.ExtractScheduleDateFromTitle(news.Title, news.Date)
	return sch, true
}

func scheduleChanged(existing, incoming models.Schedule) bool {
	return existing.NewsID != incoming.NewsID ||
		existing.Title != incoming.Title ||
		!existing.Date.Equal(incoming.Date) ||
		existing.ScheduleDate != incoming.ScheduleDate ||
		existing.Col1_1 != incoming.Col1_1 ||
		existing.Col1_2 != incoming.Col1_2 ||
		existing.Col2_1 != incoming.Col2_1 ||
		existing.Col2_2 != incoming.Col2_2 ||
		existing.Col3_1 != incoming.Col3_1 ||
		existing.Col3_2 != incoming.Col3_2 ||
		existing.Col4_1 != incoming.Col4_1 ||
		existing.Col4_2 != incoming.Col4_2 ||
		existing.Col5_1 != incoming.Col5_1 ||
		existing.Col5_2 != incoming.Col5_2 ||
		existing.Col6_1 != incoming.Col6_1 ||
		existing.Col6_2 != incoming.Col6_2
}

func syncScheduleRecord(db *gorm.DB, news scheduleNews) (syncResult, error) {
	result := syncResultUnchanged
	err := db.Transaction(func(tx *gorm.DB) error {
		date := utils.ExtractScheduleDateFromTitle(news.Title, news.Date)
		if date == "" {
			date = utils.ExtractScheduleDateFromTitle(htmlText(news.HtmlBody), news.Date)
		}
		incoming, parseErr := parseValidatedSchedule(news.HtmlBody)
		reject := func(code string) error {
			result = syncResultRejected
			if errors.Is(parseErr, errNoSchedule) {
				result = syncResultSkippedNoData
			}
			return monitor.RecordIssue(tx, models.SyncIssue{NewsID: news.ID, ScheduleDate: date, PublishedAt: news.Date, AttemptedAt: nowFunc(), Code: code})
		}
		if parseErr != nil {
			return reject("invalid_schedule")
		}
		if date == "" {
			return reject("invalid_schedule_date")
		}
		incoming.NewsID, incoming.Title, incoming.Date, incoming.ScheduleDate = news.ID, news.Title, news.Date, date
		var previous []models.Schedule
		if err := tx.Where("news_id = ? OR schedule_date = ? OR schedule_date = '' OR schedule_date IS NULL", news.ID, date).Find(&previous).Error; err != nil {
			return err
		}
		var baseline *models.Schedule
		var existing *models.Schedule
		for i := range previous {
			record := &previous[i]
			if record.NewsID == news.ID {
				existing = record
			}
			recordDate := record.ScheduleDate
			if recordDate == "" {
				recordDate = utils.ExtractScheduleDateFromTitle(record.Title, record.Date)
			}
			eligible := record.NewsID == news.ID || record.Date.Before(news.Date) || (record.Date.Equal(news.Date) && record.NewsID < news.ID)
			if recordDate == date && eligible && (baseline == nil || record.Date.After(baseline.Date) || (record.Date.Equal(baseline.Date) && record.NewsID > baseline.NewsID)) {
				baseline = record
			}
		}
		if existing != nil && !preservesCoverage(*existing, incoming) {
			return reject("incomplete_schedule")
		}
		if baseline != nil && !preservesCoverage(*baseline, incoming) {
			return reject("incomplete_schedule")
		}
		if existing == nil {
			if err := tx.Create(&incoming).Error; err != nil {
				return err
			}
			result = syncResultCreated
		} else if scheduleChanged(*existing, incoming) {
			incoming.ID = existing.ID
			if err := tx.Save(&incoming).Error; err != nil {
				return err
			}
			result = syncResultUpdated
		}
		if result == syncResultCreated || result == syncResultUpdated {
			if err := monitor.RecordChange(tx, nowFunc()); err != nil {
				return err
			}
		}
		return monitor.Resolve(tx, news.ID, date, news.Date)
	})
	if err != nil {
		return syncResultDatabaseError, err
	}
	return result, nil
}

func htmlText(body string) string {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(body))
	if err != nil {
		return ""
	}
	return doc.Text()
}

func fetchJSON(ctx context.Context, client *http.Client, rawURL string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to fetch data: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("failed to unmarshal JSON: %w", err)
	}
	return nil
}

// buildPostDetailURL turns a posts list URL like
// https://host/api/v1/posts/category/news?lang=uk into https://host/api/v1/posts/{slug}?lang=uk.
func buildPostDetailURL(listURL, slug string) (string, error) {
	parsedURL, err := url.Parse(listURL)
	if err != nil {
		return "", fmt.Errorf("invalid list URL: %w", err)
	}

	idx := strings.Index(parsedURL.Path, "/posts/")
	if idx == -1 {
		return "", errors.New("list URL path must contain /posts/")
	}

	lang := parsedURL.Query().Get("lang")
	if lang == "" {
		lang = "uk"
	}

	detailURL := url.URL{
		Scheme:   parsedURL.Scheme,
		Host:     parsedURL.Host,
		Path:     parsedURL.Path[:idx+len("/posts/")] + slug,
		RawQuery: url.Values{"lang": {lang}}.Encode(),
	}
	return detailURL.String(), nil
}

func fetchScheduleNews(ctx context.Context, client *http.Client, listURL string, reports ...func(postSummary, string)) ([]scheduleNews, error) {
	report := func(post postSummary, code string) {
		for _, fn := range reports {
			fn(post, code)
		}
	}
	var listResp postsListResponse
	if err := fetchJSON(ctx, client, listURL, &listResp); err != nil {
		return nil, fmt.Errorf("failed to fetch news list: %w", err)
	}
	if !listResp.Success {
		return nil, errors.New("news list response is not successful")
	}
	log.Printf("Fetched %d news items", len(listResp.Data.Content))

	var filteredNews []scheduleNews
	for _, post := range listResp.Data.Content {
		if post.Slug == "" {
			if containsScheduleKeywords(post.Title) {
				report(post, "missing_post_slug")
			}
			continue
		}

		parsedDate, err := parsePublishedAt(post.PublishedAt)
		if err != nil {
			report(post, "invalid_publication_date")
			log.Printf("Invalid publication date for news ID %d", post.ID)
			continue
		}

		hasScheduleKeywords := containsScheduleKeywords(post.Title)
		if !hasScheduleKeywords && nowFunc().Sub(parsedDate) > bodyCheckWindow {
			continue
		}

		detailURL, err := buildPostDetailURL(listURL, post.Slug)
		if err != nil {
			return nil, err
		}

		var detailResp postDetailResponse
		if err := fetchJSON(ctx, client, detailURL, &detailResp); err != nil {
			report(post, "detail_fetch_failed")
			log.Printf("Failed to fetch news ID %d details: %v", post.ID, err)
			continue
		}
		if !detailResp.Success {
			report(post, "detail_fetch_failed")
			log.Printf("News ID %d details response is not successful", post.ID)
			continue
		}

		report(post, "detail_loaded")
		if !hasScheduleKeywords && !containsSchedulePatterns(detailResp.Data.Content) {
			continue
		}

		filteredNews = append(filteredNews, scheduleNews{
			ID:       post.ID,
			Date:     parsedDate,
			Title:    post.Title,
			HtmlBody: detailResp.Data.Content,
		})
	}

	return filteredNews, nil
}

// parsePublishedAt accepts the zoneless local time the API returns today
// (optionally with fractional seconds) and RFC 3339 timestamps with an offset.
func parsePublishedAt(value string) (time.Time, error) {
	if t, err := time.ParseInLocation(postPublishedAtLayout, value, kievLocation); err == nil {
		return t, nil
	}
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("unsupported publishedAt format: %w", err)
	}
	return t.In(kievLocation), nil
}

func containsSchedulePatterns(htmlBody string) bool {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlBody))
	if err != nil {
		return schedulePatternRe.MatchString(htmlBody)
	}
	return schedulePatternRe.MatchString(normalizeSpaces(doc.Text()))
}

func containsScheduleKeywords(title string) bool {
	titleLower := strings.ToLower(title)
	if strings.Contains(titleLower, "гпв") {
		return true
	}
	if !strings.Contains(titleLower, "графік") {
		return false
	}
	for _, kw := range scheduleKeywords {
		if strings.Contains(titleLower, kw) {
			return true
		}
	}
	return false
}

func normalizeSpaces(text string) string {
	text = strings.ReplaceAll(text, "\u00a0", " ")
	text = strings.ReplaceAll(text, "\u202f", " ")
	text = strings.TrimSpace(text)
	for strings.Contains(text, "  ") {
		text = strings.ReplaceAll(text, "  ", " ")
	}
	return text
}

func normalizeTimeRanges(value string) string {
	value = normalizeSpaces(value)
	value = strings.TrimRight(value, ",.;")
	return strings.TrimSpace(value)
}

func parseScheduleFromParagraphs(htmlBody string) (models.Schedule, bool) {
	data, err := parseValidatedSchedule(htmlBody)
	return data, err == nil
}

func hasScheduleData(s models.Schedule) bool {
	cols := []string{
		s.Col1_1, s.Col1_2, s.Col2_1, s.Col2_2, s.Col3_1, s.Col3_2,
		s.Col4_1, s.Col4_2, s.Col5_1, s.Col5_2, s.Col6_1, s.Col6_2,
	}
	for _, c := range cols {
		if strings.TrimSpace(c) != "" {
			return true
		}
	}
	return false
}

func parseScheduleData(htmlBody string) models.Schedule {
	data, err := parseValidatedSchedule(htmlBody)
	if err != nil {
		return models.Schedule{}
	}
	return data
}

func setQueueValue(data *models.Schedule, queue, subQueue int, value string) {
	switch queue {
	case 1:
		if subQueue == 1 {
			data.Col1_1 = value
		} else {
			data.Col1_2 = value
		}
	case 2:
		if subQueue == 1 {
			data.Col2_1 = value
		} else {
			data.Col2_2 = value
		}
	case 3:
		if subQueue == 1 {
			data.Col3_1 = value
		} else {
			data.Col3_2 = value
		}
	case 4:
		if subQueue == 1 {
			data.Col4_1 = value
		} else {
			data.Col4_2 = value
		}
	case 5:
		if subQueue == 1 {
			data.Col5_1 = value
		} else {
			data.Col5_2 = value
		}
	case 6:
		if subQueue == 1 {
			data.Col6_1 = value
		} else {
			data.Col6_2 = value
		}
	}
}
