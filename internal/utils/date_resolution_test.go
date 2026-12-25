package utils

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestScheduleDateUsesPublication(t *testing.T) {
	cases := []struct{ published, title, want string }{
		{"2026-10-31T20:00:00+02:00", "Графік на 1 листопада", "2026-11-01"},
		{"2026-12-31T20:00:00+02:00", "Графік на 1 січня", "2027-01-01"},
		{"2027-01-01T10:00:00+02:00", "Оновлено графік на 31 грудня", "2026-12-31"},
		{"2026-12-31T23:30:00Z", "Графік на 1 січня", "2027-01-01"},
		{"2026-01-01T10:00:00Z", "Графік на 3 травня 2024 року", "2024-05-03"},
		{"2024-02-28T12:00:00Z", "Графік на 29 лютого", "2024-02-29"},
		{"2026-02-28T12:00:00Z", "Графік на 29 лютого 2026 року", ""},
		{"2026-02-28T12:00:00Z", "Графік на 31 лютого", ""},
		{"2026-10-20T12:00:00Z", "Графік на 21 жовтня та 22 жовтня", ""},
		{"2024-07-02T12:00:00Z", "Графік на 1 січня", ""}, // Equal distance to adjacent years.
	}
	for _, tc := range cases {
		t.Run(tc.published+tc.title, func(t *testing.T) {
			published, err := time.Parse(time.RFC3339, tc.published)
			require.NoError(t, err)
			require.Equal(t, tc.want, ExtractScheduleDateFromTitle(tc.title, published))
		})
	}
}

func TestResolveDateUsesKyivCalendar(t *testing.T) {
	now, err := time.Parse(time.RFC3339, "2026-03-28T22:30:00Z")
	require.NoError(t, err)
	require.Equal(t, "2026-03-29", ResolveDateValue("today", now))
	require.Equal(t, "2026-03-30", ResolveDateValue("tomorrow", now))
	require.Equal(t, "2026-03-29", ResolveDateValue("today", now.In(time.FixedZone("other", -9*3600))))
	now, err = time.Parse(time.RFC3339, "2026-10-24T21:30:00Z")
	require.NoError(t, err)
	require.Equal(t, "2026-10-25", ResolveDateValue("today", now))
	require.Equal(t, "2026-10-26", ResolveDateValue("tomorrow", now))
}
