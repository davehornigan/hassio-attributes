package schema

import (
	"entgo.io/contrib/entgql"
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"github.com/davehornigan/hassio-attributes/ent/mixin"
)

type User struct {
	ent.Schema
}

func (User) Fields() []ent.Field {
	return []ent.Field{
		// The Home Assistant user id (32 hex), which is also what
		// attributes.user_id holds.
		field.String("external_id").NotEmpty().Unique().Annotations(
			entgql.QueryField(),
			entgql.OrderField("ExternalID"),
		),

		// Human readable name, used for the device an attribute hangs off in
		// Home Assistant. Filled by the person sync and editable by hand.
		field.String("display_name").Optional().Annotations(
			entgql.OrderField("DISPLAY_NAME"),
		),

		// Whether anything of this person's is published to Home Assistant.
		//
		// Off by default, and deliberately not nillable: a person appears
		// here because Home Assistant has one, which says nothing about
		// whether their attributes belong on anybody's dashboard. An
		// attribute with a default reaches everybody, so without this a new
		// person would silently acquire an entity for each of them.
		//
		// This is a switch above the others, not another opinion beside
		// them: turned off, nothing of theirs is published however their
		// attributes and values are set, and the entities they already have
		// are retracted.
		field.Bool("exposed").
			Default(false).
			Annotations(entgql.OrderField("EXPOSED")),

		// When the sync last confirmed this user against Home Assistant.
		// Slug is the person entity's suffix in Home Assistant ("dave" from
		// person.dave). Entity ids there are built from it, so publishing
		// must reuse it or dashboards lose their entities.
		field.String("slug").Optional().
			Annotations(entgql.OrderField("SLUG")),
		field.Time("synced_at").Optional().Nillable().Annotations(
			entgql.OrderField("SYNCED_AT"),
		),
	}
}

func (User) Edges() []ent.Edge {
	return []ent.Edge{
		//edge.From("attributes", Attribute.Type).Ref("user").Field("external_id").Unique(),
	}
}

func (User) Indexes() []ent.Index {
	return []ent.Index{}
}

func (User) Mixin() []ent.Mixin {
	return []ent.Mixin{
		mixin.AutoSchemaMixin{
			Single: "user",
			Plural: "users",
		},
	}
}
