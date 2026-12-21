package schema

import (
	"entgo.io/contrib/entgql"
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/davehornigan/hassio-attributes/ent/mixin"
	"github.com/google/uuid"
)

// AttributeValue is one person's copy of an attribute: what they hold, and
// the two settings they are allowed to differ on.
//
// A person without a row here simply does not have the attribute: nothing is
// published for them, and Home Assistant never learns the entity exists. A
// row with no value of its own is still having the attribute — the
// attribute's default is what gets published, until they write their own.
type AttributeValue struct {
	ent.Schema
}

func (AttributeValue) Fields() []ent.Field {
	return []ent.Field{
		// The Home Assistant user id, as the typed mutators address it and as
		// every topic is built from. A plain string rather than a foreign key
		// into users: a value can be written for somebody the person sync has
		// not reached yet, which is how it has always worked.
		// Immutable: moving a value to another person would move its entity
		// id with it, emptying whatever dashboard pointed at the old one.
		// Taking it away and giving it out again says that plainly.
		field.String("user_id").NotEmpty().
			Immutable().
			Annotations(entgql.OrderField("USER_ID")),

		// Which attribute this is a copy of. Declared as a field so the edge
		// can be set by id, the way every caller addresses it.
		field.UUID("attribute_id", uuid.UUID{}).
			Immutable().
			Annotations(
				entgql.OrderField("ATTRIBUTE_ID"),
				// Set through assignAttribute, together with the value: a
				// row carrying one without the other cannot be published.
				entgql.Skip(entgql.SkipMutationCreateInput),
			),

		// Kept out of both mutation inputs: a value is written through the
		// typed mutators (setBoolAttribute and friends), which know what the
		// attribute is and refuse the wrong type.
		//
		// Optional, because being given an attribute and having a value of
		// your own are two different things. An empty one says this person
		// takes whatever the attribute's default says, today and after it
		// changes; writing to them is what makes the value theirs.
		field.JSON("json_value", map[string]interface{}{}).
			Optional().
			Annotations(entgql.Skip(entgql.SkipMutationCreateInput | entgql.SkipMutationUpdateInput)),

		// Null means "follow the attribute". Set here, this person differs
		// from everybody else holding the same attribute: one hidden
		// sleep_time among three published ones is the case this exists for.
		field.Bool("exposed").
			Optional().
			Nillable().
			Annotations(entgql.OrderField("EXPOSED")),
		field.Bool("writable").
			Optional().
			Nillable().
			Annotations(entgql.OrderField("WRITABLE")),
	}
}

func (AttributeValue) Edges() []ent.Edge {
	return []ent.Edge{
		// Required and unique: a value without its description cannot be
		// published, named or type-checked.
		edge.From("attribute", Attribute.Type).
			Ref("values").
			Unique().
			Required().
			Immutable().
			Field("attribute_id").
			Annotations(entgql.Skip(entgql.SkipMutationCreateInput | entgql.SkipMutationUpdateInput)),
	}
}

func (AttributeValue) Indexes() []ent.Index {
	return []ent.Index{
		// One copy per person: the pair that every topic is built from, and
		// the pair the typed mutators look a row up by.
		index.Fields("user_id", "attribute_id").Unique(),
	}
}

func (AttributeValue) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "attribute_values"},
	}
}

func (AttributeValue) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.AutoSchemaMixin{
			Single: "attributeValue",
			Plural: "attributeValues",
		},
	}
}
