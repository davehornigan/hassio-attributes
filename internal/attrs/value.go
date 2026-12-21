package attrs

import (
	"encoding/json"
	"fmt"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
)

const keyValue = "value"

// Value unwraps a stored value into what the API hands out: the value itself,
// shaped by the attribute's type. The database wraps everything in
// {"value": ...} for historical reasons; callers should not have to know that.
func Value(vt attribute.ValueType, stored map[string]interface{}) interface{} {
	switch vt {
	case attribute.ValueTypeJSON:
		// No single value to unwrap: the whole object is the value.
		return stored
	case attribute.ValueTypeTime:
		if v, ok := stored[keyValue]; ok {
			return v
		}
		// A row written before times were stored like every other type.
		return stored[legacyClockKey]
	default:
		return stored[keyValue]
	}
}

// Check reports whether a stored value matches the attribute's declared type.
// Writing the wrong one would move the entity to another domain in Home
// Assistant: a boolean is a switch, a number is a number, and the entity id
// carries the domain, so every dashboard pointing at the old id would empty.
func Check(vt attribute.ValueType, stored map[string]interface{}) error {
	switch vt {
	case attribute.ValueTypeBool:
		if _, ok := stored[keyValue].(bool); !ok {
			return fmt.Errorf("attribute is bool, got %s", describe(stored[keyValue]))
		}
	case attribute.ValueTypeNumber:
		switch stored[keyValue].(type) {
		case float64, int, int64:
		default:
			return fmt.Errorf("attribute is number, got %s", describe(stored[keyValue]))
		}
	case attribute.ValueTypeString:
		if _, ok := stored[keyValue].(string); !ok {
			return fmt.Errorf("attribute is string, got %s", describe(stored[keyValue]))
		}
	case attribute.ValueTypeDate:
		s, ok := stored[keyValue].(string)
		if !ok || s == "" {
			return fmt.Errorf("attribute is date, got %s", describe(stored[keyValue]))
		}
		if _, isDate := NormalizeDate(s); !isDate {
			return fmt.Errorf("attribute is date, got %q", s)
		}
	case attribute.ValueTypeDatetime:
		s, ok := stored[keyValue].(string)
		if !ok || s == "" {
			return fmt.Errorf("attribute is datetime, got %s", describe(stored[keyValue]))
		}
		if _, isMoment := NormalizeMoment(s); !isMoment {
			return fmt.Errorf("attribute is datetime, got %q", s)
		}
	case attribute.ValueTypeTime:
		s, ok := stored[keyValue].(string)
		if !ok || s == "" {
			if legacy, had := stored[legacyClockKey].(string); had && legacy != "" {
				return nil
			}
			return fmt.Errorf("attribute is time, got %s", describe(stored[keyValue]))
		}
	}
	return nil
}

// describe names a value the way the person writing the mutation thinks of
// it. The Go type is no help to them: "json.Number" says nothing about what
// they typed, and a reader who sees it goes looking for a bug in their own
// payload.
func describe(v interface{}) string {
	switch v.(type) {
	case nil:
		return "nothing"
	case bool:
		return "a bool"
	case json.Number, int, int64, float64:
		return "a number"
	case string:
		return "a string"
	case map[string]interface{}:
		return "an object"
	case []interface{}:
		return "a list"
	}
	return fmt.Sprintf("a %T", v)
}

// fromJSON turns what the GraphQL layer decodes into the plain Go values the
// rest of the code works with.
//
// gqlgen reads a request body with json.Decoder.UseNumber, so every number
// inside an Any argument arrives as a json.Number, which is a string
// underneath. It fails every numeric check and, left alone, would be written
// to the database as the value of a number attribute without ever being one.
// A number written inline in the query text is parsed by gqlparser instead and
// arrives as int64 or float64, which is why the same mutation worked spelled
// one way and failed spelled the other.
func fromJSON(v interface{}) interface{} {
	switch t := v.(type) {
	case json.Number:
		// Whole numbers stay whole: 30 should not come back out as 30.0.
		if i, err := t.Int64(); err == nil {
			return i
		}
		if f, err := t.Float64(); err == nil {
			return f
		}
		return t.String()
	case map[string]interface{}:
		// A json attribute keeps the whole object, numbers nested in it
		// included.
		out := make(map[string]interface{}, len(t))
		for k, item := range t {
			out[k] = fromJSON(item)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, item := range t {
			out[i] = fromJSON(item)
		}
		return out
	}
	return v
}

// Store is the other side of Value: it wraps what the API takes in into the
// shape the database keeps. Callers pass the value itself; that it is stored
// under a "value" key is nobody else's business.
func Store(vt attribute.ValueType, value interface{}) (map[string]interface{}, error) {
	value = fromJSON(value)
	if vt == attribute.ValueTypeJSON {
		object, ok := value.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("attribute is json, got %s", describe(value))
		}
		return object, nil
	}
	stored := map[string]interface{}{keyValue: value}
	// Normalising here as well as in the hook keeps the error at the edge,
	// where it can name the argument, rather than deep in a write.
	if normalized, changed := NormalizeByType(vt, stored); changed {
		stored = normalized
	}
	if err := Check(vt, stored); err != nil {
		return nil, err
	}
	return stored, nil
}

// Exposed and Writable read the two flags through both rows that may carry
// them: the person's own copy first, then the attribute, then the default of
// the day.
//
// Null is not false at either level. On a value it means "whatever the
// attribute says", which is what lets one person's sleep_time stay hidden
// without every other person's being touched. On an attribute it means
// "nobody said", so changing the default reaches every such row at once
// rather than only the ones created afterwards.
func Exposed(v *ent.AttributeValue, a *ent.Attribute) bool {
	if v != nil && v.Exposed != nil {
		// This person differs from the house rule on purpose.
		return *v.Exposed
	}
	if a != nil && a.Exposed != nil {
		return *a.Exposed
	}
	// Published unless asked otherwise: MQTT is the only road in now,
	// so an attribute nobody can see is the surprising case.
	return true
}

func Writable(v *ent.AttributeValue, a *ent.Attribute) bool {
	if v != nil && v.Writable != nil {
		return *v.Writable
	}
	if a != nil && a.Writable != nil {
		return *a.Writable
	}
	// A command topic is a second way to change a value, next to the
	// typed mutators. Opened on purpose, never by omission.
	return false
}
