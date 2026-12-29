package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIKeyAuth(t *testing.T) {
	app := fiber.New()
	app.Use(APIKeyAuth("test-key"))
	app.Use(func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	tests := []struct {
		name string
		path string
		key  string
		want int
	}{
		{"health is public", "/health", "", fiber.StatusOK},
		{"stylesheet is public", "/static/schedule.css", "", fiber.StatusOK},
		{"versioned script is public", "/static/schedule.js?v=1", "", fiber.StatusOK},
		{"API needs a key", "/cherkasyoblenergo/api/blackout-schedule", "", fiber.StatusUnauthorized},
		{"other static paths need a key", "/static/other.css", "", fiber.StatusUnauthorized},
		{"path out of static needs a key", "/static/../cherkasyoblenergo/api/", "", fiber.StatusUnauthorized},
		{"wrong key", "/cherkasyoblenergo/api/", "nope-key", fiber.StatusUnauthorized},
		{"valid key", "/cherkasyoblenergo/api/", "test-key", fiber.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tt.path, nil)
			if tt.key != "" {
				req.Header.Set("X-API-Key", tt.key)
			}
			resp, err := app.Test(req)
			require.NoError(t, err)
			assert.Equal(t, tt.want, resp.StatusCode)
		})
	}
}
