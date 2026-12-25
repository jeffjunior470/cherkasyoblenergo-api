package utils

import (
	"time"
	_ "time/tzdata"
)

// KyivLocation is shared by publication parsing and API calendar dates.
var KyivLocation = func() *time.Location {
	location, err := time.LoadLocation("Europe/Kyiv")
	if err != nil {
		panic(err)
	}
	return location
}()

func ResolveDateValue(value string, now time.Time) string {
	local := now.In(KyivLocation)
	switch value {
	case "today":
		return local.Format("2006-01-02")
	case "tomorrow":
		return local.AddDate(0, 0, 1).Format("2006-01-02")
	default:
		return value
	}
}
