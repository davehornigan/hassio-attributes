// Package attrs normalises attribute values on their way into the database.
package attrs

import (
	"strings"
	"time"
)

// clockKey is the key a time-of-day attribute stores its clock under.
const clockKey = "time"

// clockLayouts are accepted on input, offset-bearing first so "21:00:00+03:00"
// is not mistaken for a bare clock.
var clockLayouts = []string{
	time.RFC3339,
	"15:04:05Z07:00",
	"15:04Z07:00",
	"15:04:05",
	"15:04",
}

// NormalizeClock converts a time of day to UTC. A value that carries no zone
// is already UTC by definition, and is only reformatted; a value that carries
// one is converted. The second result is false when the input is not a time at
// all, in which case the caller leaves it alone.
func NormalizeClock(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	for _, layout := range clockLayouts {
		t, err := time.Parse(layout, s)
		if err != nil {
			continue
		}
		return t.UTC().Format("15:04:05"), true
	}
	return "", false
}

// NormalizeValue returns value with its clock in UTC. The map is copied only
// when something actually changes, so an attribute that holds no time, or one
// already in UTC, is passed through untouched.
func NormalizeValue(value map[string]interface{}) (map[string]interface{}, bool) {
	raw, ok := value[clockKey].(string)
	if !ok {
		return value, false
	}
	normalized, ok := NormalizeClock(raw)
	if !ok || normalized == raw {
		return value, false
	}
	next := make(map[string]interface{}, len(value))
	for k, v := range value {
		next[k] = v
	}
	next[clockKey] = normalized
	return next, true
}
