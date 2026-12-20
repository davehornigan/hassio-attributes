package attrs

import (
	"reflect"
	"testing"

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
