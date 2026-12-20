package attrs

import (
	"reflect"
	"testing"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
)

// The API hands out the value itself. The database wraps it in {"value": ...};
// nobody outside should have to know that.
func TestValueUnwrapsByType(t *testing.T) {
	for name, tc := range map[string]struct {
		vt     attribute.ValueType
		stored map[string]interface{}
		want   interface{}
	}{
		"bool":   {attribute.ValueTypeBool, map[string]interface{}{"value": true}, true},
		"number": {attribute.ValueTypeNumber, map[string]interface{}{"value": int64(42)}, int64(42)},
		"string": {attribute.ValueTypeString, map[string]interface{}{"value": "hi"}, "hi"},
		// A time is stored like every other type: under "value", plain.
		"time": {attribute.ValueTypeTime, map[string]interface{}{"value": "21:00:00"}, "21:00:00"},
		// Rows written before that are still read.
		"time in the old shape": {
			attribute.ValueTypeTime,
			map[string]interface{}{"time": "08:00:00", "only_fridays": true},
			"08:00:00",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Value(tc.vt, tc.stored); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

// A value of the wrong type would move the entity to another domain in Home
// Assistant, taking its entity id with it.
func TestCheckRefusesTheWrongType(t *testing.T) {
	for name, tc := range map[string]struct {
		vt     attribute.ValueType
		stored map[string]interface{}
		ok     bool
	}{
		"bool gets a bool":      {attribute.ValueTypeBool, map[string]interface{}{"value": false}, true},
		"bool gets a number":    {attribute.ValueTypeBool, map[string]interface{}{"value": 1}, false},
		"bool gets nothing":     {attribute.ValueTypeBool, map[string]interface{}{}, false},
		"number gets a number":  {attribute.ValueTypeNumber, map[string]interface{}{"value": 42.5}, true},
		"number gets a string":  {attribute.ValueTypeNumber, map[string]interface{}{"value": "42"}, false},
		"time gets a clock":     {attribute.ValueTypeTime, map[string]interface{}{"value": "21:00:00"}, true},
		"time gets a number":    {attribute.ValueTypeTime, map[string]interface{}{"value": 1}, false},
		"time in the old shape": {attribute.ValueTypeTime, map[string]interface{}{"time": "21:00:00"}, true},
		"auto accepts all":      {attribute.ValueTypeAuto, map[string]interface{}{"value": "whatever"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			err := Check(tc.vt, tc.stored)
			if (err == nil) != tc.ok {
				t.Errorf("want ok=%v, got err=%v", tc.ok, err)
			}
		})
	}
}

// A date is wall-clock, like a time of day: a birthday is the same day
// wherever the house stands. A moment is not: the end of a holiday is tied to
// where the school is, so it is converted and kept in UTC.
func TestDatesStayPutAndMomentsConvert(t *testing.T) {
	t.Run("a moment is cut down to its date", func(t *testing.T) {
		// 23:30 in Vladivostok is still the 20th there. Converting first
		// would make it the 19th, moving a birthday by a day.
		got, ok := NormalizeDate("2026-12-20T23:30:00+10:00")
		if !ok || got != "2026-12-20" {
			t.Errorf("got %q (%v), want 2026-12-20", got, ok)
		}
	})

	t.Run("a bare date passes through", func(t *testing.T) {
		if got, ok := NormalizeDate("2026-12-20"); !ok || got != "2026-12-20" {
			t.Errorf("got %q (%v)", got, ok)
		}
	})

	t.Run("an offset moves a moment", func(t *testing.T) {
		got, ok := NormalizeMoment("2026-12-20T23:30:00+03:00")
		if !ok || got != "2026-12-20T20:30:00Z" {
			t.Errorf("got %q (%v), want 2026-12-20T20:30:00Z", got, ok)
		}
	})

	t.Run("no zone means UTC", func(t *testing.T) {
		got, ok := NormalizeMoment("2026-12-20T23:30:00")
		if !ok || got != "2026-12-20T23:30:00Z" {
			t.Errorf("got %q (%v), want 2026-12-20T23:30:00Z", got, ok)
		}
	})

	t.Run("neither accepts nonsense", func(t *testing.T) {
		if _, ok := NormalizeDate("завтра"); ok {
			t.Error("date accepted nonsense")
		}
		if _, ok := NormalizeMoment("21:00:00"); ok {
			t.Error("moment accepted a bare clock")
		}
	})
}

// Null is not false. A row that never mentioned a flag follows the default of
// the day, which is what lets a change of mind reach rows nobody has touched.
func TestUnsetFlagsFollowTheDefaults(t *testing.T) {
	yes, no := true, false

	for name, tc := range map[string]struct {
		a             *ent.Attribute
		exposed, writ bool
	}{
		"nobody said":   {&ent.Attribute{}, true, false},
		"said no":       {&ent.Attribute{Exposed: &no, Writable: &no}, false, false},
		"said yes":      {&ent.Attribute{Exposed: &yes, Writable: &yes}, true, true},
		"said one only": {&ent.Attribute{Writable: &yes}, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Exposed(tc.a); got != tc.exposed {
				t.Errorf("exposed: got %v, want %v", got, tc.exposed)
			}
			if got := Writable(tc.a); got != tc.writ {
				t.Errorf("writable: got %v, want %v", got, tc.writ)
			}
		})
	}
}
