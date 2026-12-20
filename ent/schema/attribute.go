package schema

import (
	"entgo.io/contrib/entgql"
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/davehornigan/hassio-attributes/ent/mixin"
)

type Attribute struct {
	ent.Schema
}

func (Attribute) Fields() []ent.Field {
	return []ent.Field{
		field.String("user_id").NotEmpty().Annotations(entgql.OrderField("USER_ID")),
		field.String("attribute_name").NotEmpty().Annotations(entgql.OrderField("ATTRIBUTE_NAME")),
		// Kept out of both mutation inputs: a value is written through the
		// typed mutators (setBoolAttribute and friends), which know what the
		// attribute is and refuse the wrong type. updateAttribute changes
		// everything about an attribute except what it holds.
		field.JSON("json_value", map[string]interface{}{}).
			Annotations(entgql.Skip(entgql.SkipMutationCreateInput | entgql.SkipMutationUpdateInput)),

		// How the value is published to Home Assistant.
		//
		// "auto" keeps the behaviour of every row written before this field
		// existed: the type is derived from json_value at publish time, which
		// covers the two shapes in use ({"value": ...} and the time pair).
		// Setting it explicitly overrides that.
		// Immutable: the type decides which Home Assistant component the
		// attribute is published as, and the component is part of the entity
		// id. Changing bool to number would move switch.dave_sick_leave to
		// number.dave_sick_leave, emptying every dashboard and automation
		// pointing at the old one. A type is chosen when the attribute is
		// created and lives as long as it does.
		field.Enum("value_type").
			Values("auto", "string", "number", "bool", "time", "date", "datetime", "json").
			Default("auto").
			Immutable().
			Annotations(entgql.OrderField("VALUE_TYPE")),

		// On by default. It was off while the REST poll in packages/people
		// was still the source of truth, because publishing discovery for an
		// attribute that already had a template entity would collide over its
		// entity_id. The poll is gone and MQTT is the only road in, so an
		// attribute nobody can see is the surprising case, not the safe one.
		// Nullable, and null is not false: it means nobody said. A row that
		// never mentioned exposure follows whatever the default is today,
		// so changing the default reaches every such row at once instead of
		// only the ones created afterwards. attrs.Exposed reads it.
		field.Bool("exposed").
			Optional().
			Nillable().
			Annotations(entgql.OrderField("EXPOSED")),

		// Read-only unless asked for: a writable attribute gets a command
		// topic, and anything that can be written from Home Assistant is a
		// second way to change a value, next to the typed mutators. Default
		// false so that road is opened on purpose rather than by omission.
		field.Bool("writable").
			Optional().
			Nillable().
			Annotations(entgql.OrderField("WRITABLE")),

		// Entity metadata, all optional, passed straight into the discovery
		// payload when present.
		field.String("unit").Optional(),
		field.String("device_class").Optional(),
		field.String("state_class").Optional(),
		field.String("icon").Optional(),
		// DisplayName overrides the name shown in Home Assistant. Without it
		// the name is derived from attribute_name ("sick_leave" -> "Sick
		// leave"), which is fine for new entities and wrong for the ones
		// that have always been called something else.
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
		//edge.To("user", User.Type).Unique().Required().Field("user_id"),
	}
}

func (Attribute) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id", "attribute_name").Unique(),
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
