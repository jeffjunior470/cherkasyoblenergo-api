package utils

import (
	"fmt"
	"time"
	_ "time/tzdata" // the zone must be available on hosts without a time zone database
)

// KyivLocation is the time zone of all schedule and publication dates. Use it instead
// of the host's local zone.
var KyivLocation = mustLoadLocation("Europe/Kiev")

func mustLoadLocation(name string) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("failed to load time zone %s: %v", name, err))
	}
	return location
}

// NowKyiv returns the current time in Kyiv.
func NowKyiv() time.Time {
	return time.Now().In(KyivLocation)
}
