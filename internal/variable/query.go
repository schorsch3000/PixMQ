// Package variable reads values for PixMQ variables out of MQTT messages:
// JSON, YAML or plain text, and a path into them.
package variable

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Formats of a payload: auto tries JSON, then YAML, then takes the text.
const (
	Auto = "auto"
	JSON = "json"
	YAML = "yaml"
	Text = "text"
)

// maxValue limits the length of a value.
const maxValue = 1000

// Extract parses payload in format and returns what query points to, as
// text: strings as they are, numbers and booleans in their usual form,
// objects and lists as JSON. An empty query takes the whole document.
//
// Queries are paths like ".sensor.temperature", "list[0].value",
// "$.a['key with spaces']" or ".list.0" (jq and JSONPath style).
func Extract(payload []byte, format, query string) (string, error) {
	doc, err := parse(payload, format)
	if err != nil {
		return "", err
	}
	path, err := parsePath(query)
	if err != nil {
		return "", err
	}
	for _, step := range path {
		if doc, err = step.apply(doc); err != nil {
			return "", err
		}
	}
	return text(doc)
}

func parse(payload []byte, format string) (any, error) {
	switch format {
	case "", Auto:
		var doc any
		if json.Unmarshal(payload, &doc) == nil {
			return doc, nil
		}
		if yaml.Unmarshal(payload, &doc) == nil {
			switch doc.(type) {
			case map[string]any, []any:
				return doc, nil // a plain line of text is valid YAML too
			}
		}
		return strings.TrimSpace(string(payload)), nil
	case JSON:
		var doc any
		if err := json.Unmarshal(payload, &doc); err != nil {
			return nil, fmt.Errorf("not JSON: %w", err)
		}
		return doc, nil
	case YAML:
		var doc any
		if err := yaml.Unmarshal(payload, &doc); err != nil {
			return nil, fmt.Errorf("not YAML: %w", err)
		}
		return doc, nil
	case Text:
		return strings.TrimSpace(string(payload)), nil
	}
	return nil, fmt.Errorf("unknown format %q, want auto, json, yaml or text", format)
}

type step struct {
	key   string
	index int // for [n]; -1 for keys
}

func (s step) apply(doc any) (any, error) {
	switch d := doc.(type) {
	case map[string]any:
		if s.index >= 0 && s.key == "" {
			s.key = strconv.Itoa(s.index)
		}
		v, ok := d[s.key]
		if !ok {
			return nil, fmt.Errorf("no key %q", s.key)
		}
		return v, nil
	case []any:
		i := s.index
		if i < 0 {
			n, err := strconv.Atoi(s.key)
			if err != nil {
				return nil, fmt.Errorf("%q: a list needs an index", s.key)
			}
			i = n
		}
		if i < 0 || i >= len(d) {
			return nil, fmt.Errorf("index %d out of range (%d entries)", i, len(d))
		}
		return d[i], nil
	case nil:
		return nil, errors.New("null has no " + s.String())
	}
	return nil, fmt.Errorf("%s: not an object or list", s)
}

func (s step) String() string {
	if s.index >= 0 {
		return fmt.Sprintf("[%d]", s.index)
	}
	return "." + s.key
}

// parsePath reads ".a.b[0]['c d']", optionally starting with "$".
func parsePath(q string) ([]step, error) {
	q = strings.TrimSpace(q)
	q = strings.TrimPrefix(q, "$")
	var path []step
	for i := 0; i < len(q); {
		switch q[i] {
		case '.':
			i++
			if i < len(q) && q[i] == '[' {
				continue // ".[0]" as in jq
			}
			fallthrough
		default:
			start := i
			for i < len(q) && q[i] != '.' && q[i] != '[' {
				i++
			}
			if i == start {
				if i == len(q) && len(path) == 0 {
					return nil, nil // "." alone: the whole document
				}
				return nil, fmt.Errorf("query %q: empty name at %d", q, start)
			}
			path = append(path, step{key: q[start:i], index: -1})
		case '[':
			end := strings.IndexByte(q[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("query %q: missing ]", q)
			}
			inner := strings.TrimSpace(q[i+1 : i+end])
			i += end + 1
			if len(inner) >= 2 && (inner[0] == '"' || inner[0] == '\'') && inner[len(inner)-1] == inner[0] {
				path = append(path, step{key: inner[1 : len(inner)-1], index: -1})
				continue
			}
			n, err := strconv.Atoi(inner)
			if err != nil {
				return nil, fmt.Errorf("query %q: [%s] is no index; use [\"name\"] for keys", q, inner)
			}
			path = append(path, step{index: n})
		}
	}
	return path, nil
}

func text(v any) (string, error) {
	var s string
	switch x := v.(type) {
	case nil:
		s = ""
	case string:
		s = x
	case bool:
		s = strconv.FormatBool(x)
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		s = strconv.Itoa(x)
	case int64:
		s = strconv.FormatInt(x, 10)
	case uint64:
		s = strconv.FormatUint(x, 10)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return "", err
		}
		s = string(b)
	}
	if len(s) > maxValue {
		s = s[:maxValue]
	}
	return s, nil
}
