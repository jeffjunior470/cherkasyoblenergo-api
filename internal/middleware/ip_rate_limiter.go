package middleware

import (
	"errors"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"cherkasyoblenergo-api/internal/models"
)

type IPRateLimiter struct {
	db              *gorm.DB
	maxRequests     int
	windowDuration  time.Duration
	cleanupInterval time.Duration
	stopChan        chan struct{}
}

func NewIPRateLimiter(db *gorm.DB, maxRequests int) *IPRateLimiter {
	limiter := &IPRateLimiter{
		db:              db,
		maxRequests:     maxRequests,
		windowDuration:  time.Minute,
		cleanupInterval: 5 * time.Minute,
		stopChan:        make(chan struct{}),
	}

	go limiter.cleanupLoop()

	return limiter
}

func (rl *IPRateLimiter) cleanupLoop() {
	ticker := time.NewTicker(rl.cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			rl.cleanup()
		case <-rl.stopChan:
			return
		}
	}
}

func (rl *IPRateLimiter) cleanup() {
	cutoff := time.Now().Add(-rl.windowDuration * 2)
	result := rl.db.Where("window_start < ?", cutoff).Delete(&models.IPRateLimit{})
	if result.Error != nil {
		log.Printf("Error cleaning up rate limit entries: %v", result.Error)
	} else if result.RowsAffected > 0 {
		log.Printf("Cleaned up %d expired rate limit entries", result.RowsAffected)
	}
}

func (rl *IPRateLimiter) Stop() {
	close(rl.stopChan)
}

// countRequestSQL counts a request in one statement. A transaction that reads and
// then writes fails at once with "database is locked" when another write lands in
// between, and busy_timeout does not help. The driver ignores _txlock=immediate
// when _time_format is set, so the lock mode cannot be changed in the DSN.
const countRequestSQL = `INSERT INTO ip_rate_limits (ip, request_count, window_start) VALUES (?, 1, ?)
ON CONFLICT(ip) DO UPDATE SET
	request_count = CASE WHEN window_start = excluded.window_start THEN request_count + 1 ELSE 1 END,
	window_start = excluded.window_start
RETURNING request_count`

func (rl *IPRateLimiter) Middleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		ip := c.IP()
		if ip == "" {
			ip = "unknown"
		}

		now := time.Now()
		windowStart := now.Truncate(rl.windowDuration)

		var currentCount int

		maxRetries := 3
		var err error
		for attempt := 0; attempt < maxRetries; attempt++ {
			err = rl.db.Raw(countRequestSQL, ip, windowStart).Scan(&currentCount).Error

			if !isSQLiteBusy(err) {
				break
			}
			time.Sleep(time.Millisecond * 50 * time.Duration(attempt+1))
		}

		if err != nil {
			log.Printf("Error in rate limit transaction: %v", err)
			return c.Next()
		}

		if currentCount > rl.maxRequests {
			c.Set("X-RateLimit-Limit", intToString(rl.maxRequests))
			c.Set("X-RateLimit-Remaining", "0")
			c.Set("Retry-After", "60")

			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"error": "Rate limit exceeded. Please try again later.",
			})
		}

		remaining := rl.maxRequests - currentCount
		if remaining < 0 {
			remaining = 0
		}

		c.Set("X-RateLimit-Limit", intToString(rl.maxRequests))
		c.Set("X-RateLimit-Remaining", intToString(remaining))

		return c.Next()
	}
}

func isSQLiteBusy(err error) bool {
	// Extended result codes retain the primary SQLite code in the low byte.
	var sqliteErr interface{ Code() int }
	return errors.As(err, &sqliteErr) && (sqliteErr.Code()&0xff == 5 || sqliteErr.Code()&0xff == 6)
}

func intToString(n int) string {
	if n == 0 {
		return "0"
	}
	result := ""
	for n > 0 {
		result = string(rune('0'+n%10)) + result
		n /= 10
	}
	return result
}
