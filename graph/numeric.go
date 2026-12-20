package graph

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Lives outside mutations.resolvers.go on purpose: gqlgen rewrites that file
// on every generate and comments out anything it did not put there.

// numericValue reads the counter out of a stored value. A missing key counts
// as zero: that is how the Home Assistant scripts have always treated it.
func numericValue(stored map[string]interface{}) (float64, error) {
	raw, ok := stored["value"]
	if !ok || raw == nil {
		return 0, nil
	}
	switch v := raw.(type) {
	case float64:
		return v, nil
	case int64:
		return float64(v), nil
	case int:
		return float64(v), nil
	case json.Number:
		return v.Float64()
	case string:
		// Values written by the old rest_command arrive as strings.
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, fmt.Errorf("not a number: %q", v)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("not a number: %T", raw)
	}
}

// storeNumber keeps whole numbers whole: a balance of 50 must not become 50.0.
func storeNumber(value float64) interface{} {
	if value == math.Trunc(value) && !math.IsInf(value, 0) {
		return int64(value)
	}
	return value
}
