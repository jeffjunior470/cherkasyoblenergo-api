# AGENTS.md

This document provides guidelines for AI coding agents working on the cherkasyoblenergo-api project.

## Project Overview

A Go REST API that parses and serves electricity blackout schedules from Cherkasyoblenergo (Ukrainian energy provider). Built with Fiber v2 web framework, GORM ORM with SQLite, and scheduled news parsing via cron.

## Tech Stack

- **Language:** Go 1.27.5+
- **Web Framework:** Fiber v2
- **ORM:** GORM with the CGO-free `github.com/glebarez/sqlite` driver
- **Testing:** Standard `testing` package + `testify` (assert/require)
- **Configuration:** Viper + godotenv
- **HTML Parsing:** goquery
- **Scheduling:** robfig/cron/v3

## Build & Run Commands

Normal builds and tests must work with `CGO_ENABLED=0`. A C compiler and a
separate SQLite installation are not required. See the READMEs for Windows
cmd.exe and Ubuntu build commands. Keep database settings in the driver's
`_pragma` DSN parameters so they apply to every pooled connection; do not restore
the old mattn-specific `_journal_mode`, `_busy_timeout`, or `_loc` options.

```bash
# Install dependencies
go mod download

# Build the application
go build -o cherkasyoblenergo_api ./cmd/server/main.go

# Build with version tag
go build -ldflags="-X 'cherkasyoblenergo-api/internal/config.AppVersion=v1.0.0'" -o cherkasyoblenergo_api ./cmd/server/main.go

# Run the application
go run ./cmd/server/main.go
```

## Testing Commands

```bash
# Run all tests
go test ./...

# Run all tests with verbose output
go test -v ./...

# Run a single test function
go test -v -run TestGetSchedule_AllOption ./internal/handlers/

# Run tests for a specific package
go test -v ./internal/config/
go test -v ./internal/handlers/
go test -v ./internal/parser/
go test -v ./internal/utils/
go test -v ./internal/middleware/
go test -v ./internal/database/
go test -v ./cmd/server/

# Run tests with coverage
go test -cover ./...

# Run tests with race detection
go test -race ./...
```

Race detection is an optional separate check: Go's race detector requires CGO
and an appropriate C toolchain. It is not part of the CGO-free deployment path.

## Project Structure

```
cherkasyoblenergo-api/
├── cmd/server/main.go          # Application entrypoint
├── internal/
│   ├── config/                 # Configuration loading (Viper)
│   ├── database/               # Database connection setup
│   ├── handlers/               # HTTP request handlers
│   ├── logger/                 # Logging setup (slog)
│   ├── middleware/             # Fiber middleware (auth, rate limiting, logging)
│   ├── models/                 # GORM models
│   ├── parser/                 # HTML parsing and cron jobs
│   └── utils/                  # Utility functions (date extraction, Kyiv time)
├── static/                     # Stylesheet and script of the HTML page
├── Dockerfile                  # CGO-free image build with a health check
├── .env.example                # Environment variables template
└── docker-compose.app.yml      # Docker composition
```

## Code Style Guidelines

### Imports

Order imports in three groups separated by blank lines:
1. Standard library
2. External packages
3. Internal packages

```go
import (
    "context"
    "encoding/json"
    "time"

    "github.com/gofiber/fiber/v2"
    "gorm.io/gorm"

    "cherkasyoblenergo-api/internal/models"
    "cherkasyoblenergo-api/internal/utils"
)
```

### Naming Conventions

- **Packages:** lowercase, single word (e.g., `handlers`, `middleware`, `utils`)
- **Files:** snake_case (e.g., `date_extractor.go`)
- **Test files:** `*_test.go` in same package
- **Structs:** PascalCase (e.g., `IPRateLimiter`)
- **Interfaces:** PascalCase, typically ending with `-er` suffix
- **Functions/Methods:** PascalCase for exported, camelCase for unexported
- **Variables:** camelCase (e.g., `scheduleCache`, `newsURL`)
- **Constants:** PascalCase or camelCase depending on export status

### Error Handling

- Return errors as the last return value
- Check errors immediately after function calls
- Use `fmt.Errorf` with `%w` for error wrapping
- Log errors with context before returning

```go
if err != nil {
    log.Printf("Failed to fetch data: %v", err)
    return fmt.Errorf("failed to initialize database: %w", err)
}
```

### Struct Tags

Use multiple tags on GORM models for database and JSON mapping:

```go
type Schedule struct {
    ID     uint   `gorm:"primaryKey;autoIncrement" json:"id"`
    NewsID int    `gorm:"uniqueIndex" json:"news_id"`
    Title  string `gorm:"type:text" json:"title"`
}
```

### HTTP Handlers

Return `fiber.Handler` functions using closures for dependency injection:

```go
func GetSchedule(db *gorm.DB) fiber.Handler {
    return func(c *fiber.Ctx) error {
        // handler logic
        return c.JSON(response)
    }
}
```

### Testing Patterns

- Use table-driven tests with descriptive names
- Use `testify/assert` and `testify/require` for assertions
- Create helper functions like `setupTestDB()` for test setup
- Use in-memory SQLite (`:memory:`) for database tests
- Test both success and error cases

```go
func TestFunction_ScenarioName(t *testing.T) {
    // Arrange
    db := setupTestDB()
    
    // Act
    result, err := SomeFunction(input)
    
    // Assert
    assert.NoError(t, err)
    assert.Equal(t, expected, result)
}
```

### Middleware Pattern

Middleware functions return `fiber.Handler`:

```go
func SomeMiddleware(config Config) fiber.Handler {
    return func(c *fiber.Ctx) error {
        // pre-processing
        err := c.Next()
        // post-processing
        return err
    }
}
```

## Configuration

Environment variables (see `.env.example`):
- `DB_NAME` - SQLite database filename
- `SERVER_PORT` - HTTP server port (default: 8080)
- `NEWS_URL` - Source URL for schedule data
- `PARSING_INTERVAL_MINUTES` - How often to check for new schedules (default: 5)
- `RATE_LIMIT_PER_MINUTE` - Rate limit (default: 60)
- `LOG_LEVEL` - Logging level: debug, info, warn, error
- `FORCE_HTTPS` - Redirect HTTP to HTTPS (default: false)
- `API_KEY` - Optional API key for authentication
- `PROXY_MODE` - none, standard, or cloudflare

## Docker

```bash
# Build and run with Docker Compose
docker-compose -f docker-compose.app.yml up --build
```

## Important Notes

1. **Ukrainian text handling:** The codebase processes Ukrainian month names with fuzzy matching (Levenshtein distance) to handle typos
2. **Schedule queues:** Queues are numbered 1-6 with subqueues 1-2 (format: `X_Y`)
3. **Date formats:** API accepts `YYYY-MM-DD`, `today`, or `tomorrow`, all in Kyiv time
4. **Rate limiting:** IP-based rate limiting stored in SQLite

## Before Every Commit

Before running `git commit`, update `README.md`, `README_UA.md`, `CHANGELOG.md`, and `AGENTS.md` to match the changes being committed, and include them in the same commit. Keep both README files in sync.

## Recent Changes

- Health endpoint: `GET /health` returns JSON with service and database status. It bypasses `APIKeyAuth` so Docker healthchecks work even when `API_KEY` is set.
- Docker: the healthcheck is built into the image (`HEALTHCHECK` in `Dockerfile`) and calls `/health` on `127.0.0.1`, because the app listens on IPv4 only. Docker Compose only sets `restart: unless-stopped`.
- HTML output: `blackout-schedule` supports `format=html`. The page template is `internal/handlers/schedule.gohtml`, embedded into the binary. The page also uses `static/schedule.css` and `static/schedule.js`, which are copied into the Docker image, should be edited before build when needed, and are served without an API key.
- HTML schedule dates are written out in Ukrainian (weekday, day, month, year). Publication dates are shown as `DD.MM.YYYY` or `DD.MM.YYYY о HH:MM` when a time is available.
- Removed the upstream public instance section from README files.
- Middleware order (`registerMiddleware` in `cmd/server/main.go`): logger, recover, HTTPS, API key, rate limiter. Rejected requests are logged; the API key itself never is.
- The rate limiter counts requests with one UPSERT. Do not go back to a read-then-write transaction: it fails with "database is locked", and the driver ignores `_txlock` when `_time_format` is set.
- The parser accepts only time ranges or `скасовано` as queue values. Cancellation needs a schedule title and a body sentence that announces it.
- All dates use Kyiv time: call `utils.NowKyiv()` / `utils.KyivLocation`, never `time.Now()` or the host's zone, for calendar dates. Stored dates carry offsets, so compare them in SQL with `datetime(date)`, not as text.
- The parser skips the table for the Uman networks (it reuses queue numbers X.2).
- Go 1.27.5 is the minimum version. When raising it, change `go.mod`, the builder image in `Dockerfile`, both READMEs, and this file; GitHub Actions reads the version from `go.mod`.
