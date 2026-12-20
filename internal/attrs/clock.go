// Package attrs normalises attribute values on their way into the database.
package attrs

import (
	"strings"
	"time"
)

// clockKey is the key every attribute stores its value under, times included:
// a time of day is stored like any other type.
const clockKey = "value"

// legacyClockKey is where times used to live, beside an only_fridays flag.
// Read for as long as rows written before the change are still around.
const legacyClockKey = "time"

// clockLayouts are accepted on input, offset-bearing first so "21:00:00+03:00"
// is not mistaken for a bare clock.
var clockLayouts = []string{
	time.RFC3339,
	"15:04:05Z07:00",
	"15:04Z07:00",
	"15:04:05",
	"15:04",
}

// NormalizeClock reduces a time of day to HH:MM:SS. It is wall-clock time:
// "21:00" means nine in the evening by the clock on the wall, wherever the
// house stands, so an offset is dropped rather than applied. Converting it
// would bake today's offset into the value and let a change of zone move
// bedtime. The second result is false when the input is not a time at all, in
// which case the caller leaves it alone.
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
		return t.Format("15:04:05"), true
	}
	return "", false
}

// NormalizeValue returns value with its clock reduced to HH:MM:SS. The map is
// copied only when something actually changes, so an attribute that holds no
// time, or one already in that shape, is passed through untouched.
func NormalizeValue(value map[string]interface{}) (map[string]interface{}, bool) {
	key := clockKey
	raw, ok := value[key].(string)
	if !ok {
		key = legacyClockKey
		raw, ok = value[key].(string)
	}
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
	next[key] = normalized
	return next, true
}
