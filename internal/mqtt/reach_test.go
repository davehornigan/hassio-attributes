package mqtt

import (
	"encoding/json"
	"testing"
)

// Deleting an attribute has to retract an entity from everybody it reached,
// and a default reaches further than the rows in the values table: anybody
// without a value of their own was still being published the default. The
// list of people is read before the delete, because afterwards there is
// nothing left to work it out from — and a reconcile is no help either, since
// an attribute that is gone is not in the list it walks.
func TestEverybodyAnAttributeReachedIsToldOnce(t *testing.T) {
	known := []string{"alice", "dave", "eris"}
	holders := []string{"dave", "yaroslav", "dave"}

	got := mergePeople(known, holders...)

	want := []string{"alice", "dave", "eris", "yaroslav"}
	if len(got) != len(want) {
		t.Fatalf("reached %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("reached %v, want %v", got, want)
		}
	}
}

// An id that is not an id reaches nobody, and must not become a topic.
func TestNobodyIsNotSomebody(t *testing.T) {
	if got := mergePeople([]string{"", "alice"}, "", "alice"); len(got) != 1 || got[0] != "alice" {
		t.Fatalf("reached %v, want [alice]", got)
	}
}

// The retraction travels as one notification naming everybody, so a replica
// that is not the publisher can hand the whole job over in a single message.
func TestADeletedAttributeNamesItsPeopleInOneNotification(t *testing.T) {
	raw, err := json.Marshal(changeEvent{
		AttributeName: "bedtime_procrastination_minutes",
		Users:         []string{"alice", "dave"},
		Deleted:       true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var got changeEvent
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !got.Deleted || got.AttributeName != "bedtime_procrastination_minutes" {
		t.Fatalf("event came back as %+v", got)
	}
	if len(got.Users) != 2 || got.Users[0] != "alice" || got.Users[1] != "dave" {
		t.Fatalf("people came back as %v", got.Users)
	}
}
