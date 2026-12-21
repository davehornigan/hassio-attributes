package schema

import (
	"fmt"
	"regexp"

	"entgo.io/contrib/entgql"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/davehornigan/hassio-attributes/ent/mixin"
)

// Attribute is what an attribute *is*: its name, its type and how Home
// Assistant should show it. It belongs to nobody.
//
// What a person's copy of it holds lives in AttributeValue. Before the split
// every person carried their own full copy of the description, so "sick_leave"
// existed four times over with four icons that happened to agree — and the one
// time they did not agree, nothing said which was right.
type Attribute struct {
	ent.Schema
}

// nameShape is what an attribute may be called. Deliberately narrow: this is
// easier to widen later than to take back from names already in use.
var nameShape = regexp.MustCompile(`^[a-z0-9_]+$`)

// nameLimit is the longest an attribute may be called.
const nameLimit = 200

// validName says what is wrong rather than that something is, because the
// message reaches a person typing into a form.
func validName(name string) error {
	if !nameShape.MatchString(name) {
		return fmt.Errorf(
			"attribute name %q: lowercase letters, digits and underscores only, like \"sleep_time\"", name)
	}
	return nil
}

func (Attribute) Fields() []ent.Field {
	return []ent.Field{
		// The name every topic, entity id and typed mutator addresses this
		// attribute by. Unique across the table now, not per person.
		//
		// Lowercase letters, digits and underscores, because the name is not
		// only a label: it is a segment of an MQTT topic, part of an entity
		// id, and the word a person types in an automation. A capital or a
		// space survives the database and then reads differently in each of
		// those places.
		// 200 is far past any name anybody will type, and short enough that
		// the column cannot be used to store something that is not a name.
		field.String("name").NotEmpty().MaxLen(nameLimit).Unique().
			Validate(validName).
			Annotations(entgql.OrderField("NAME")),

		// How the value is published to Home Assistant.
		//
		// "auto" keeps the behaviour of every row written before this field
		// existed: the type is derived from the stored value at publish time.
		// Immutable: the type decides which Home Assistant component the
		// attribute is published as, and the component is part of the entity
		// id. Changing bool to number would move switch.dave_sick_leave to
		// number.dave_sick_leave, emptying every dashboard and automation
		// pointing at the old one. The type is chosen once and lives as long
		// as the attribute does — and now one change would move every
		// person's entity at once, not just one.
		// auto is not offered: it exists for rows written before the type was
		// spelled out, where the shape of the stored JSON is the only clue.
		// Everything created now says what it is, and says string unless
		// told otherwise — the type that refuses the least.
		field.Enum("value_type").
			Values("auto", "string", "number", "bool", "time", "date", "datetime").
			Default("string").
			Immutable().
			Annotations(entgql.OrderField("VALUE_TYPE")),

		// The house rule for exposure and writing. Null is not false: it
		// means nobody said, and such an attribute follows whatever the
		// default is today. A person's own row may still override either,
		// which is how one person's sleep_time stays hidden while everybody
		// else's is published. attrs.Exposed and attrs.Writable read both.
		field.Bool("exposed").
			Optional().
			Nillable().
			Annotations(entgql.OrderField("EXPOSED")),
		field.Bool("writable").
			Optional().
			Nillable().
			Annotations(entgql.OrderField("WRITABLE")),

		// Entity metadata, all optional, passed straight into the discovery
		// payload when present.
		// What a person holds when they have no value of their own.
		//
		// An attribute with a default is published to everybody: there is
		// something to show, so waiting for each person to be given their own
		// row would only mean an entity missing from one dashboard. An
		// attribute without one is published only to the people who have a
		// value, because there would be nothing to put in the state.
		//
		// Kept out of both mutation inputs for the same reason json_value is:
		// it has to match the attribute's type, and the mutations check that
		// before it reaches the column.
		// Hidden from the generated type as well as the inputs: the column
		// keeps {"value": ...}, and the API should hand back the value
		// itself. graph/extends.graphql declares defaultValue: Any over it.
		field.JSON("default_value", map[string]interface{}{}).
			Optional().
			Annotations(entgql.Skip(
				entgql.SkipType |
					entgql.SkipMutationCreateInput |
					entgql.SkipMutationUpdateInput,
			)),

		field.String("unit").Optional(),

		// Home Assistant's own vocabularies, spelled out rather than left as
		// free text. A device class it does not know is not ignored — the
		// entity is rejected outright — and the only sign of a typo used to
		// be an entity that never appeared.
		//
		// The list is the union of what sensor, binary_sensor, switch and
		// the writable platforms accept: which ones are valid depends on the
		// component, and the component follows from the value type, so the
		// page offers only the ones that fit. Nillable, because "no device
		// class" is a real answer and the empty string is not one of these.
		field.Enum("device_class").
			Values(deviceClasses...).
			Optional().
			Nillable().
			Annotations(entgql.OrderField("DEVICE_CLASS")),
		// Only measurement, total and total_increasing exist, and only on a
		// sensor: this is what puts a number into long-term statistics.
		field.Enum("state_class").
			Values("measurement", "total", "total_increasing").
			Optional().
			Nillable().
			Annotations(entgql.OrderField("STATE_CLASS")),
		field.String("icon").Optional(),
		// DisplayName overrides the name shown in Home Assistant. Without it
		// the name is derived from the attribute name ("sick_leave" -> "Sick
		// Leave"), which is fine for new entities and wrong for the ones that
		// have always been called something else.
		field.String("display_name").Optional(),
		// EntitySlug overrides the entity id suffix when the name in Home
		// Assistant never matched the attribute name: automation_disabled
		// has always been switch.<person>_automations_disabled.
		field.String("entity_slug").Optional(),
		// Nillable, like the flags above and for the same reason: an unset
		// bound is not a bound of zero. Without it a number attribute reads
		// back min 0 and max 0, which would pin a balance to zero in any
		// editor that believed it, and benefit_money is allowed to go
		// negative on purpose.
		field.Float("value_min").Optional().Nillable(),
		field.Float("value_max").Optional().Nillable(),
		field.Float("value_step").Optional().Nillable(),
	}
}

func (Attribute) Edges() []ent.Edge {
	return []ent.Edge{
		// Deleting an attribute takes the people's copies of it with it:
		// a value whose description is gone cannot be published, named or
		// typed, so leaving one behind would only hide a row nothing reads.
		edge.To("values", AttributeValue.Type).
			Annotations(
				entsql.Annotation{OnDelete: entsql.Cascade},
				// Not something to attach by id while creating or editing an
				// attribute: a value exists for a person and holds something,
				// and assignAttribute is where both are given at once.
				entgql.Skip(entgql.SkipMutationCreateInput|entgql.SkipMutationUpdateInput),
			),
	}
}

func (Attribute) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("name").Unique(),
	}
}

func (Attribute) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.AutoSchemaMixin{
			Single: "attribute",
			Plural: "attributes",
		},
	}
}

// deviceClasses is every device class Home Assistant accepts on the platforms
// an attribute can be published as. Kept in one list rather than per
// component: the column holds one value and the component is decided later,
// from the value type and whether the attribute is writable.
var deviceClasses = []string{
	// Shared by sensor and binary_sensor, or specific to binary_sensor.
	"battery", "battery_charging", "carbon_monoxide", "cold", "connectivity",
	"door", "garage_door", "gas", "heat", "light", "lock", "moisture",
	"motion", "moving", "occupancy", "opening", "plug", "presence", "problem",
	"running", "safety", "smoke", "sound", "tamper", "update", "vibration",
	"window",
	// Sensor, and the writable platforms that share its vocabulary.
	"apparent_power", "aqi", "area", "atmospheric_pressure",
	"blood_glucose_concentration", "carbon_dioxide", "conductivity", "current",
	"data_rate", "data_size", "date", "distance", "duration", "energy",
	"energy_distance", "energy_storage", "enum", "frequency", "humidity",
	"illuminance", "irradiance", "monetary", "nitrogen_dioxide",
	"nitrogen_monoxide", "nitrous_oxide", "ozone", "ph", "pm1", "pm10", "pm25",
	"power", "power_factor", "precipitation", "precipitation_intensity",
	"pressure", "reactive_energy", "reactive_power", "signal_strength",
	"sound_pressure", "speed", "sulphur_dioxide", "temperature", "timestamp",
	"volatile_organic_compounds", "volatile_organic_compounds_parts",
	"voltage", "volume", "volume_flow_rate", "volume_storage", "water",
	"weight", "wind_direction", "wind_speed",
	// Switch.
	"outlet", "switch",
}
