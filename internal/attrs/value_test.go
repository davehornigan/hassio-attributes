package attrs

import (
	"encoding/json"
	"reflect"
	"strings"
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
		"string refuses an object": {attribute.ValueTypeString,
			map[string]interface{}{"value": map[string]interface{}{"minutes": 30}}, false},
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

// Null is not false, at either level. A person who never said anything
// follows the attribute; an attribute that never said anything follows the
// default of the day, which is what lets a change of mind reach rows nobody
// has touched.
func TestUnsetFlagsFollowTheDefaults(t *testing.T) {
	yes, no := true, false

	for name, tc := range map[string]struct {
		v             *ent.AttributeValue
		a             *ent.Attribute
		exposed, writ bool
	}{
		"nobody said anywhere": {
			&ent.AttributeValue{}, &ent.Attribute{}, true, false,
		},
		"the attribute said no": {
			&ent.AttributeValue{}, &ent.Attribute{Exposed: &no, Writable: &no}, false, false,
		},
		"the attribute said yes": {
			&ent.AttributeValue{}, &ent.Attribute{Exposed: &yes, Writable: &yes}, true, true,
		},
		"the attribute said one only": {
			&ent.AttributeValue{}, &ent.Attribute{Writable: &yes}, true, true,
		},
		// The case the split had to keep: one person hidden among several
		// published, without touching anybody else.
		"this person differs": {
			&ent.AttributeValue{Exposed: &no}, &ent.Attribute{Exposed: &yes}, false, false,
		},
		"this person opts in where the attribute did not": {
			&ent.AttributeValue{Writable: &yes}, &ent.Attribute{}, true, true,
		},
		"a person saying no beats an attribute saying yes": {
			&ent.AttributeValue{Writable: &no}, &ent.Attribute{Writable: &yes}, true, false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Exposed(tc.v, tc.a); got != tc.exposed {
				t.Errorf("exposed: got %v, want %v", got, tc.exposed)
			}
			if got := Writable(tc.v, tc.a); got != tc.writ {
				t.Errorf("writable: got %v, want %v", got, tc.writ)
			}
		})
	}
}

// decoded mimics the only path an Any argument ever takes into Store: gqlgen
// reads the request body with json.Decoder.UseNumber, so the values here are
// exactly what a resolver is handed, json.Number and all.
func decoded(t *testing.T, raw string) interface{} {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

// Every type, taken the way the API really takes it. A number used to be
// refused here as "not a number" — it arrived as a json.Number, which is a
// string underneath — while the same mutation written with the number inline
// in the query text went through, because that one is parsed by gqlparser and
// never meets the json decoder.
func TestStoreTakesWhatTheRequestDecoderProduces(t *testing.T) {
	for name, tc := range map[string]struct {
		vt   attribute.ValueType
		raw  string
		want interface{}
		ok   bool
	}{
		"number gets a whole number":   {attribute.ValueTypeNumber, `30`, int64(30), true},
		"number gets a fraction":       {attribute.ValueTypeNumber, `30.5`, 30.5, true},
		"number gets a negative":       {attribute.ValueTypeNumber, `-120`, int64(-120), true},
		"number gets zero":             {attribute.ValueTypeNumber, `0`, int64(0), true},
		"number refuses a string":      {attribute.ValueTypeNumber, `"30"`, nil, false},
		"number refuses a bool":        {attribute.ValueTypeNumber, `true`, nil, false},
		"number refuses nothing":       {attribute.ValueTypeNumber, `null`, nil, false},
		"bool gets a bool":             {attribute.ValueTypeBool, `false`, false, true},
		"bool refuses a number":        {attribute.ValueTypeBool, `1`, nil, false},
		"bool refuses the word":        {attribute.ValueTypeBool, `"true"`, nil, false},
		"string gets a string":         {attribute.ValueTypeString, `"hi"`, "hi", true},
		"string gets an empty string":  {attribute.ValueTypeString, `""`, "", true},
		"string refuses a number":      {attribute.ValueTypeString, `30`, nil, false},
		"time gets a clock":            {attribute.ValueTypeTime, `"21:00:00"`, "21:00:00", true},
		"time fills in the seconds":    {attribute.ValueTypeTime, `"21:00"`, "21:00:00", true},
		"time drops the offset":        {attribute.ValueTypeTime, `"22:30:00+03:00"`, "22:30:00", true},
		"time refuses a number":        {attribute.ValueTypeTime, `2100`, nil, false},
		"date gets a date":             {attribute.ValueTypeDate, `"2026-12-20"`, "2026-12-20", true},
		"date cuts a moment down":      {attribute.ValueTypeDate, `"2026-12-20T23:30:00+10:00"`, "2026-12-20", true},
		"date refuses a clock":         {attribute.ValueTypeDate, `"21:00:00"`, nil, false},
		"datetime converts to UTC":     {attribute.ValueTypeDatetime, `"2026-12-28T18:00:00+03:00"`, "2026-12-28T15:00:00Z", true},
		"datetime refuses a bare time": {attribute.ValueTypeDatetime, `"21:00:00"`, nil, false},
		"datetime refuses a number":    {attribute.ValueTypeDatetime, `1766937600`, nil, false},
		"auto takes a number":          {attribute.ValueTypeAuto, `30`, int64(30), true},
		"auto takes a string":          {attribute.ValueTypeAuto, `"whatever"`, "whatever", true},
	} {
		t.Run(name, func(t *testing.T) {
			stored, err := Store(tc.vt, decoded(t, tc.raw))
			if (err == nil) != tc.ok {
				t.Fatalf("want ok=%v, got err=%v", tc.ok, err)
			}
			if !tc.ok {
				return
			}
			if got := Value(tc.vt, stored); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

// The person reading the error wrote a mutation, not Go. "json.Number" sends
// them looking for a bug in their own payload.
func TestErrorsNameTypesTheWayPeopleWriteThem(t *testing.T) {
	_, err := Store(attribute.ValueTypeNumber, decoded(t, `"30"`))
	if err == nil {
		t.Fatal("a string was accepted as a number")
	}
	if got := err.Error(); !strings.Contains(got, "a string") || strings.Contains(got, "json.") {
		t.Errorf("got %q, want it to say it got a string", got)
	}
}

// Being given an attribute and having a value of it are two different
// things. The row is what gives it to somebody; the default is what their
// entity shows until a value is written into that row, and it keeps showing
// whatever the default becomes.
func TestTheDefaultStandsInUntilSomebodyWritesAValue(t *testing.T) {
	a := &ent.Attribute{DefaultValue: map[string]interface{}{"value": "21:00:00"}}
	following := &ent.AttributeValue{}
	deciding := &ent.AttributeValue{JSONValue: map[string]interface{}{"value": "22:30:00"}}

	if got := Stored(following, a)["value"]; got != "21:00:00" {
		t.Errorf("a row with no value of its own publishes the default, got %v", got)
	}
	if OwnValue(following) {
		t.Error("following the default is not having a value")
	}
	if got := Stored(deciding, a)["value"]; got != "22:30:00" {
		t.Errorf("a value of their own wins over the default, got %v", got)
	}
	if !OwnValue(deciding) {
		t.Error("a written value is theirs")
	}
}

// A row with nothing in it and an attribute with no default describe an
// entity with nothing to show. Saying so here is what keeps it out of Home
// Assistant rather than publishing an empty state.
func TestNothingWrittenAndNothingToFallBackOnIsNothing(t *testing.T) {
	bare := &ent.AttributeValue{}

	if got := Stored(bare, &ent.Attribute{}); len(got) != 0 {
		t.Errorf("got %v, want nothing to publish", got)
	}
	// And an attribute that is not there at all is not a default either.
	if got := Stored(bare, nil); len(got) != 0 {
		t.Errorf("got %v, want nothing to publish", got)
	}
}
