package mqtt

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
)

// held is one person's copy of an attribute: the row carrying the value, and
// the attribute saying what that value is. Publishing needs both — the topics
// come from the person and the name, the rendering from the type — and they
// now live in two tables, so they travel together.
type held struct {
	v *ent.AttributeValue
	a *ent.Attribute
}

// hold pairs a value with the attribute loaded alongside it. It is an error
// rather than a nil check because a value without its attribute cannot be
// published at all, and a silent skip would look like a missing entity.
func hold(v *ent.AttributeValue) (held, error) {
	a, err := v.Edges.AttributeOrErr()
	if err != nil {
		return held{}, fmt.Errorf("value %s has no attribute loaded: %w", v.ID, err)
	}
	return held{v: v, a: a}, nil
}

func (h held) userID() string                 { return h.v.UserID }
func (h held) name() string                   { return h.a.Name }
func (h held) stored() map[string]interface{} { return h.v.JSONValue }

// kind is the resolved type of an attribute's value, after "auto" has been
// worked out from the stored JSON.
type kind string

const (
	kindString kind = "string"
	kindNumber kind = "number"
	kindBool   kind = "bool"
	kindTime   kind = "time"
	kindDate   kind = "date"
	kindMoment kind = "datetime"
	kindJSON   kind = "json"
)

// Keys used by the two shapes that exist in the database:
//
//	{"value": false} / {"value": 0}
//	{"value": "22:00:00"}
const (
	keyValue = "value"
	keyTime  = "time"
	// keyOnlyFridays is a leftover of the shape times used to be stored in.
	keyOnlyFridays = "only_fridays"
)

// resolveKind honours an explicit value_type and falls back to inspecting the
// stored JSON when it is "auto", which is what every row written before the
// field existed carries.
func resolveKind(h held) kind {
	switch h.a.ValueType {
	case attribute.ValueTypeString:
		return kindString
	case attribute.ValueTypeNumber:
		return kindNumber
	case attribute.ValueTypeBool:
		return kindBool
	case attribute.ValueTypeTime:
		return kindTime
	case attribute.ValueTypeDate:
		return kindDate
	case attribute.ValueTypeDatetime:
		return kindMoment
	case attribute.ValueTypeJSON:
		return kindJSON
	}
	return detectKind(h.v.JSONValue)
}

func detectKind(v map[string]interface{}) kind {
	// A legacy row that still keeps its clock under "time".
	if s, ok := v[keyTime].(string); ok && s != "" {
		return kindTime
	}
	raw, ok := v[keyValue]
	if !ok {
		return kindJSON
	}
	switch raw.(type) {
	case bool:
		return kindBool
	case float64, int, int64:
		return kindNumber
	case string:
		return kindString
	}
	return kindJSON
}

// component maps a kind onto the Home Assistant platform that carries it.
//
// A writable JSON attribute has no mutable counterpart — there is no MQTT
// platform for an arbitrary object, and squeezing one through `text` would
// silently truncate at the 255 character state limit. Such an attribute is
// published read-only; see Publisher.publish, which reports it.
func component(k kind, writable bool) Component {
	if !writable {
		switch k {
		case kindBool:
			return ComponentBinarySensor
		default:
			return ComponentSensor
		}
	}
	switch k {
	case kindBool:
		return ComponentSwitch
	case kindNumber:
		return ComponentNumber
	case kindString:
		return ComponentText
	case kindTime:
		return ComponentTime
	case kindDate:
		return ComponentDate
	case kindMoment:
		return ComponentDateTime
	default:
		return ComponentSensor
	}
}

// writableSupported reports whether a mutable entity can carry this kind.
func writableSupported(k kind) bool { return k != kindJSON }

// envelope is what goes on the state topic. It carries the value under a
// stable key plus everything else the attribute holds, so extra fields such as
// only_fridays arrive as entity attributes without needing their own entity.
//
// Home Assistant caps a state at 255 characters, which is why a JSON attribute
// publishes a short placeholder and leaves the payload to the attributes.
func envelope(h held) ([]byte, error) {
	stored := h.stored()
	out := make(map[string]interface{}, len(stored)+2)
	for k, v := range stored {
		out[k] = v
	}
	switch resolveKind(h) {
	case kindDate, kindMoment:
		out[keyValue] = stored[keyValue]
	case kindTime:
		// Stored like every other type; the legacy key is read for rows
		// written before that was true.
		if _, ok := stored[keyValue]; !ok {
			out[keyValue] = stored[keyTime]
		}
	case kindJSON:
		out[keyValue] = "object"
	default:
		out[keyValue] = stored[keyValue]
	}
	// The row's own id travels with the state. Home Assistant exposes the
	// envelope as the entity's attributes, so a script can mutate the
	// attribute straight away instead of decoding a global id out of the
	// REST sensor. Written after the value keys: an attribute that happens
	// to carry "id" of its own loses it here, not in the database.
	// Still the id of the row that holds the value, which is what a script
	// changing it needs; the attribute's own id travels beside it now that
	// the description lives in its own row.
	out["id"] = h.v.ID.String()
	out["attribute_id"] = h.a.ID.String()
	out["attribute_name"] = h.a.Name
	out["user_id"] = h.v.UserID
	out["updated_at"] = h.v.UpdatedAt.UTC().Format(time.RFC3339)
	return json.Marshal(out)
}

// applyCommand folds an incoming payload from Home Assistant back into the
// stored JSON. Other keys are preserved: a time entity must not drop
// only_fridays just because the time was changed.
func applyCommand(h held, payload []byte) (map[string]interface{}, error) {
	next := make(map[string]interface{}, len(h.stored())+1)
	for k, v := range h.stored() {
		next[k] = v
	}
	raw := strings.TrimSpace(string(payload))

	switch resolveKind(h) {
	case kindBool:
		switch strings.ToUpper(raw) {
		case "ON", "TRUE", "1":
			next[keyValue] = true
		case "OFF", "FALSE", "0":
			next[keyValue] = false
		default:
			return nil, fmt.Errorf("not a boolean payload: %q", raw)
		}
	case kindNumber:
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("not a number payload: %q", raw)
		}
		// Keep whole numbers out of scientific notation and off the decimal
		// point: benefit_money is counted, not measured.
		if n == float64(int64(n)) {
			next[keyValue] = int64(n)
		} else {
			next[keyValue] = n
		}
	case kindTime:
		if _, err := time.Parse("15:04:05", raw); err != nil {
			return nil, fmt.Errorf("not a HH:MM:SS payload: %q", raw)
		}
		next[keyValue] = raw
		// A row still in the old shape leaves it here, rather than keeping
		// two clocks that can drift apart, and drops the flag that used to
		// travel beside it.
		delete(next, keyTime)
		delete(next, keyOnlyFridays)
	case kindDate:
		if _, err := time.Parse("2006-01-02", raw); err != nil {
			return nil, fmt.Errorf("not a YYYY-MM-DD payload: %q", raw)
		}
		next[keyValue] = raw
	case kindMoment:
		// Home Assistant sends a datetime without a zone, in the house's own
		// time. Read it as UTC only when it carries no offset is wrong here:
		// attrs.NormalizeMoment does that, and the hook applies it, so the
		// payload is checked for shape and stored as it came.
		if _, err := time.Parse(time.RFC3339, raw); err != nil {
			if _, err := time.Parse("2006-01-02 15:04:05", raw); err != nil {
				return nil, fmt.Errorf("not a datetime payload: %q", raw)
			}
		}
		next[keyValue] = raw
	case kindString:
		next[keyValue] = raw
	default:
		return nil, fmt.Errorf("attribute is not writable over MQTT")
	}
	return next, nil
}
