package scene

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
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
//	{{var:name}}                            the value of a variable
//	{{var:name|%.1f °C}}                    with a format: a number with a
//	                                        printf verb (%d, %f, %.1f, ...),
//	                                        any value with %s
//
// A variable without a value shows as "?".
//
// The defaults fit 32 pixels in the small font.
//
// The time zone is the Juggler's (TZ environment variable).
var placeholder = regexp.MustCompile(`\{\{(time|countdown|var):([^}]*)\}\}`)

// Variables looks up the value of a variable.
type Variables func(name string) (value string, ok bool)

type variablesKey struct{}

// WithVariables makes the variables available to the rendering under ctx.
func WithVariables(ctx context.Context, v Variables) context.Context {
	return context.WithValue(ctx, variablesKey{}, v)
}

func variablesFrom(ctx context.Context) Variables {
	if v, ok := ctx.Value(variablesKey{}).(Variables); ok {
		return v
	}
	return func(string) (string, bool) { return "", false }
}

// UsesVariable tells whether text shows the variable name.
func UsesVariable(text, name string) bool {
	for _, m := range placeholder.FindAllStringSubmatch(text, -1) {
		if n, _, _ := strings.Cut(m[2], "|"); m[1] == "var" && strings.TrimSpace(n) == name {
			return true
		}
	}
	return false
}

// HasPlaceholders tells whether text changes over time.
func HasPlaceholders(text string) bool {
	return placeholder.MatchString(text)
}

// Expand fills in the placeholders for the given time and variables.
// Invalid ones are replaced by "?".
func Expand(text string, now time.Time, vars Variables) string {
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
		case "var":
			name, format, _ := strings.Cut(parts[2], "|")
			value, ok := vars(strings.TrimSpace(name))
			if !ok {
				return "?"
			}
			return formatValue(value, format)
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

// formatValue applies a printf format to a variable's value: a number for
// numeric verbs, the text for %s; otherwise the value as it is.
func formatValue(value, format string) string {
	if format == "" {
		return value
	}
	i := strings.IndexByte(format, '%')
	for i >= 0 && i+1 < len(format) && format[i+1] == '%' { // skip %%
		j := strings.IndexByte(format[i+2:], '%')
		if j < 0 {
			i = -1
			break
		}
		i += 2 + j
	}
	if i < 0 {
		return value
	}
	verb := format[i+1:]
	k := strings.IndexAny(verb, "dfegsvxX")
	if k < 0 {
		return value
	}
	switch verb[k] {
	case 's', 'v':
		return fmt.Sprintf(format, value)
	case 'd', 'x', 'X':
		f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return value
		}
		return fmt.Sprintf(format, int64(f+0.5*sign(f)))
	default:
		f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return value
		}
		return fmt.Sprintf(format, f)
	}
}

func sign(f float64) float64 {
	if f < 0 {
		return -1
	}
	return 1
}
