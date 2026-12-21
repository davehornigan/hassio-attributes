package legacy

import (
	"testing"

	"github.com/davehornigan/hassio-attributes/ent"
)

func flag(v bool) *bool { return &v }

func exposedOf(r row) *bool { return r.exposed }

// The old table repeated every setting on every person's row, so the one
// attribute now has to pick a single answer. Picking the wrong one is quiet:
// an entity that used to be in Home Assistant stops being published, and the
// only way to notice is to miss it.
func TestTheHouseRuleIsWhatMostPeopleHad(t *testing.T) {
	cases := []struct {
		name  string
		group []row
		want  *bool
	}{
		{
			name:  "nobody said anything",
			group: []row{{}, {}, {}},
			want:  nil,
		},
		{
			name:  "everybody agreed",
			group: []row{{exposed: flag(true)}, {exposed: flag(true)}},
			want:  flag(true),
		},
		{
			name:  "one person differs, the rest decide",
			group: []row{{exposed: flag(true)}, {exposed: flag(true)}, {exposed: flag(false)}},
			want:  flag(true),
		},
		{
			name:  "the quiet ones do not vote",
			group: []row{{}, {}, {exposed: flag(false)}},
			want:  flag(false),
		},
		{
			// Rows arrive oldest first, and the oldest is the one Home
			// Assistant's entities were created from.
			name:  "a tie goes to the oldest row that said something",
			group: []row{{}, {exposed: flag(false)}, {exposed: flag(true)}},
			want:  flag(false),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := majorityFlag(c.group, exposedOf)
			switch {
			case c.want == nil && got != nil:
				t.Fatalf("expected no house rule, got %v", *got)
			case c.want != nil && got == nil:
				t.Fatalf("expected %v, got no house rule", *c.want)
			case c.want != nil && *got != *c.want:
				t.Fatalf("expected %v, got %v", *c.want, *got)
			}
		})
	}
}

// Whoever disagreed with the house rule has to keep disagreeing, or the
// migration publishes an entity somebody had switched off.
func TestOnlyTheOddOneOutKeepsItsOwnRule(t *testing.T) {
	cases := []struct {
		name        string
		mine, house *bool
		want        bool
	}{
		{"said nothing, follows the house", nil, flag(true), false},
		{"said nothing, and there is no house rule", nil, nil, false},
		{"agrees with the house", flag(true), flag(true), false},
		{"disagrees with the house", flag(false), flag(true), true},
		{"said something where nobody else did", flag(false), nil, true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := differs(c.mine, c.house); got != c.want {
				t.Fatalf("expected %v, got %v", c.want, got)
			}
		})
	}
}

// One description is kept for everybody, and an empty field is not a
// description: the first person to have filled one in wins, not the first
// person.
func TestTheFirstDescriptionThatSaysAnythingWins(t *testing.T) {
	group := []row{
		{icon: "", displayName: "Sleep Time"},
		{icon: "mdi:bed-clock", displayName: "Bedtime"},
		{icon: "mdi:sleep", displayName: "Sleepy"},
	}

	if got := first(group, func(r row) string { return r.icon }); got != "mdi:bed-clock" {
		t.Fatalf("expected the first icon anybody set, got %q", got)
	}
	if got := first(group, func(r row) string { return r.displayName }); got != "Sleep Time" {
		t.Fatalf("expected the first display name, got %q", got)
	}
	if got := first(nil, func(r row) string { return r.icon }); got != "" {
		t.Fatalf("expected nothing from an empty group, got %q", got)
	}
}

func TestLimitsComeFromWhoeverSetThem(t *testing.T) {
	min := 5.0
	group := []row{{valueMin: nil}, {valueMin: &min}, {valueMin: new(float64)}}

	got := firstFloat(group, func(r row) *float64 { return r.valueMin })
	if got == nil || *got != 5 {
		t.Fatalf("expected 5, got %v", got)
	}
	// Zero is a limit somebody chose, so it cannot be skipped as if unset.
	zero := 0.0
	only := []row{{valueMax: &zero}}
	if got := firstFloat(only, func(r row) *float64 { return r.valueMax }); got == nil || *got != 0 {
		t.Fatalf("expected a kept zero, got %v", got)
	}
}

// The per-person publishing switch is off by default, which is right for
// somebody Home Assistant syncs tomorrow and wrong for everybody whose
// entities exist today. The administrator is the exception: an account
// rather than a member of the household.
func TestOnlyTheAdministratorStaysUnpublishedAfterMigrating(t *testing.T) {
	for _, c := range []struct {
		name, slug, display string
		admin               bool
	}{
		{"the administrator, by slug", "admin", "Administrator", true},
		{"the administrator, by name", "", "admin", true},
		{"spelled with capitals", "Admin", "", true},
		{"somebody in the household", "dave", "Dave Hornigan", false},
		{"a name that merely contains it", "admin-assistant", "Admin Assistant", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := &ent.User{Slug: c.slug, DisplayName: c.display}
			if got := isAdministrator(u); got != c.admin {
				t.Fatalf("expected administrator=%v, got %v", c.admin, got)
			}
		})
	}
}
