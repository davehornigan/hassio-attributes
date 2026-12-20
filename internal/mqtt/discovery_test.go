package mqtt

import (
	"testing"

	"github.com/davehornigan/hassio-attributes/ent"
)

// Home Assistant builds an entity id from the device and entity names unless
// the discovery payload carries object_id. Dashboards and templates reference
// those ids, so the ones we publish must match the entities we replace.
func TestObjectIDMatchesTheEntitiesWeReplace(t *testing.T) {
	cases := []struct {
		name     string
		slug     string
		attr     *ent.Attribute
		expected string
	}{
		{
			name:     "entity id follows the attribute name",
			slug:     "dave",
			attr:     &ent.Attribute{AttributeName: "sick_leave"},
			expected: "dave_sick_leave",
		},
		{
			name:     "entity_slug wins when the name never matched",
			slug:     "dave",
			attr:     &ent.Attribute{AttributeName: "automation_disabled", EntitySlug: "automations_disabled"},
			expected: "dave_automations_disabled",
		},
		{
			name:     "no slug yet: let Home Assistant choose, as before",
			slug:     "",
			attr:     &ent.Attribute{AttributeName: "sick_leave"},
			expected: "",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := objectID(c.slug, c.attr); got != c.expected {
				t.Fatalf("want %q, got %q", c.expected, got)
			}
		})
	}
}

// The name shown in Home Assistant is derived from the attribute name unless
// the attribute carries one of its own.
func TestDisplayNameOverridesTheDerivedName(t *testing.T) {
	tp := topics{prefix: "hassio-attributes", discoveryPrefix: "homeassistant"}

	_, cfg := buildDiscovery(&ent.Attribute{
		UserID: "u", AttributeName: "sick_leave", JSONValue: map[string]interface{}{"value": false},
	}, "Dave Hornigan", "dave", tp)
	if cfg["name"] != "Sick leave" {
		t.Fatalf("derived name: want %q, got %q", "Sick leave", cfg["name"])
	}

	_, cfg = buildDiscovery(&ent.Attribute{
		UserID: "u", AttributeName: "sick_leave", DisplayName: "Sick Leave",
		JSONValue: map[string]interface{}{"value": false},
	}, "Dave Hornigan", "dave", tp)
	if cfg["name"] != "Sick Leave" {
		t.Fatalf("explicit name: want %q, got %q", "Sick Leave", cfg["name"])
	}
}
