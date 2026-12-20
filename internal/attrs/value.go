package attrs

import (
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

func describe(v interface{}) string {
	if v == nil {
		return "nothing"
	}
	return fmt.Sprintf("%T", v)
}

// Store is the other side of Value: it wraps what the API takes in into the
// shape the database keeps. Callers pass the value itself; that it is stored
// under a "value" key is nobody else's business.
func Store(vt attribute.ValueType, value interface{}) (map[string]interface{}, error) {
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

// Exposed and Writable read the two flags that may be unset. Null is not
// false: it means the attribute never mentioned the flag, and such a row
// follows the default of the day. Keeping the defaults here, rather than in
// the column, is what lets a change of mind reach the rows that never said.
func Exposed(a *ent.Attribute) bool {
	if a.Exposed == nil {
		// Published unless asked otherwise: MQTT is the only road in now,
		// so an attribute nobody can see is the surprising case.
		return true
	}
	return *a.Exposed
}

func Writable(a *ent.Attribute) bool {
	if a.Writable == nil {
		// A command topic is a second way to change a value, next to the
		// typed mutators. Opened on purpose, never by omission.
		return false
	}
	return *a.Writable
}
