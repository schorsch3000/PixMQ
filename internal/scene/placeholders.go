package scene

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Placeholders in canvas text:
//
//	{{time:15:04}}                          the current time in a Go layout
//	{{countdown:2026-12-24T18:00:00+01:00}} time left: "04:05:06", "3d 04h" with
//	                                        a day or more, "00:00:00" after
//	{{countdown:2026-12-24T18:00:00+01:00|%H:%m}}  with a format: %d days, %h
//	                                        hours of the day, %H hours in total,
//	                                        %m / %M minutes, %s / %S seconds
//	                                        (of the hour or minute / in total),
//	                                        %% a percent sign
//
// The defaults fit 32 pixels in the small font.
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
			at, format, _ := strings.Cut(parts[2], "|")
			target, err := time.Parse(time.RFC3339, at)
			if err != nil {
				return "?"
			}
			return countdown(target.Sub(now), format)
		}
		return m
	})
}

func countdown(left time.Duration, format string) string {
	if left < 0 {
		left = 0
	}
	s := int(left.Seconds())
	if format == "" {
		format = "%h:%m:%s"
		if s >= 86400 {
			format = "%dd %hh"
		}
	}
	var out strings.Builder
	for i := 0; i < len(format); i++ {
		if format[i] != '%' || i+1 == len(format) {
			out.WriteByte(format[i])
			continue
		}
		i++
		switch format[i] {
		case 'd':
			fmt.Fprint(&out, s/86400)
		case 'h':
			fmt.Fprintf(&out, "%02d", s/3600%24)
		case 'H':
			fmt.Fprintf(&out, "%02d", s/3600)
		case 'm':
			fmt.Fprintf(&out, "%02d", s/60%60)
		case 'M':
			fmt.Fprintf(&out, "%02d", s/60)
		case 's':
			fmt.Fprintf(&out, "%02d", s%60)
		case 'S':
			fmt.Fprint(&out, s)
		default: // %% and unknown: the character itself
			out.WriteByte(format[i])
		}
	}
	return out.String()
}
