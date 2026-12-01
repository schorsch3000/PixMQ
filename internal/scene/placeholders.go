package scene

import (
	"fmt"
	"regexp"
	"time"
)

// Placeholders in canvas text:
//
//	{{time:15:04}}                          the current time in a Go layout
//	{{countdown:2026-12-24T18:00:00+01:00}} time left: "04:05:06", "3d 04:05"
//	                                        with a day or more, "00:00:00" after
//
// The time zone is the Juggler's (TZ environment variable).
var placeholder = regexp.MustCompile(`\{\{(time|countdown):([^}]*)\}\}`)

// HasPlaceholders tells whether text changes over time.
func HasPlaceholders(text string) bool {
	return placeholder.MatchString(text)
}

// Expand fills in the placeholders for the given time. Invalid ones are
// replaced by "?".
func Expand(text string, now time.Time) string {
	return placeholder.ReplaceAllStringFunc(text, func(m string) string {
		parts := placeholder.FindStringSubmatch(m)
		switch parts[1] {
		case "time":
			return now.Format(parts[2])
		case "countdown":
			target, err := time.Parse(time.RFC3339, parts[2])
			if err != nil {
				return "?"
			}
			return countdown(target.Sub(now))
		}
		return m
	})
}

func countdown(left time.Duration) string {
	if left < 0 {
		left = 0
	}
	s := int(left.Seconds())
	days, h, m := s/86400, s/3600%24, s/60%60
	if days > 0 {
		return fmt.Sprintf("%dd %02d:%02d", days, h, m)
	}
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s%60)
}
