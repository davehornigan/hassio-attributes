// Package attrs normalises attribute values on their way into the database.
package attrs

import (
	"strings"
	"time"

	"github.com/davehornigan/hassio-attributes/ent/attribute"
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

// NormalizeByType cleans a value the way its type requires: a clock to
// HH:MM:SS, a date to YYYY-MM-DD. Without a declared type it falls back to
// NormalizeValue, which guesses a clock, as every write did before types
// were spelled out.
func NormalizeByType(vt attribute.ValueType, value map[string]interface{}) (map[string]interface{}, bool) {
	var reduce func(string) (string, bool)
	switch vt {
	case attribute.ValueTypeTime:
		reduce = NormalizeClock
	case attribute.ValueTypeDate:
		reduce = NormalizeDate
	case attribute.ValueTypeDatetime:
		reduce = NormalizeMoment
	default:
		return value, false
	}

	raw, ok := value[clockKey].(string)
	key := clockKey
	if !ok {
		key = legacyClockKey
		raw, ok = value[key].(string)
	}
	if !ok {
		return value, false
	}
	normalized, ok := reduce(raw)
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

// dateLayouts are accepted on input, the fuller ones first so a moment is not
// mistaken for a bare date.
var dateLayouts = []string{
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02",
}

// NormalizeDate reduces a date to YYYY-MM-DD. Like a time of day it is wall
// -clock: a birthday is the same day whatever zone the house is in, so a
// moment is cut down to its date rather than converted, which at the edges of
// the day would move it by one. The second result is false when the input is
// not a date at all.
func NormalizeDate(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	for _, layout := range dateLayouts {
		t, err := time.Parse(layout, s)
		if err != nil {
			continue
		}
		return t.Format("2006-01-02"), true
	}
	return "", false
}

// momentLayouts are accepted on input. A moment without a zone is read as UTC,
// which is what every client that omits one means by it.
var momentLayouts = []string{
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
}

// NormalizeMoment reduces an instant to RFC3339 in UTC. Unlike a time of day
// or a date, a moment is a point on the world's timeline: the end of a holiday
// is tied to where the school or the office is, so an offset is applied rather
// than dropped, and the value keeps its meaning if the house moves.
func NormalizeMoment(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	for _, layout := range momentLayouts {
		t, err := time.Parse(layout, s)
		if err != nil {
			continue
		}
		return t.UTC().Format(time.RFC3339), true
	}
	return "", false
}
