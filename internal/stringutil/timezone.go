package stringutil

import (
	"strings"
	"time"
)

// IsValidTimezone reports whether tz is an IANA timezone name. "Local" is rejected because Go
// resolves it to the host zone but Postgres' AT TIME ZONE does not accept it.
func IsValidTimezone(tz string) bool {
	tz = strings.TrimSpace(tz)
	if tz == "" || tz == "Local" {
		return false
	}
	// IANA zone identifiers use a capitalized area/component spelling. Some
	// Go versions resolve lowercase aliases such as "asia/kolkata" anyway,
	// while PostgreSQL and the frontend contract treat the canonical spelling
	// as case-sensitive.
	for _, part := range strings.Split(tz, "/") {
		if part == "" || part[0] < 'A' || part[0] > 'Z' {
			return false
		}
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return false
	}
	// time.LoadLocation accepts case-insensitive aliases on some Go/runtime
	// versions. Keep validation aligned with the IANA spelling used by the
	// frontend picker and PostgreSQL so malformed input cannot be normalized
	// into a surprising zone.
	return loc.String() == tz
}

// NormalizeTimezone returns tz if valid, otherwise UTC.
func NormalizeTimezone(tz string) string {
	tz = strings.TrimSpace(tz)
	if IsValidTimezone(tz) {
		return tz
	}
	return "UTC"
}
