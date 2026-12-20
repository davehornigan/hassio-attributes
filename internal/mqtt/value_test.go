package mqtt

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/google/uuid"
)

// The state carries the row's identity so a Home Assistant script can mutate
// the attribute without decoding a global id out of the REST sensor.
func TestEnvelopeCarriesTheRowIdentity(t *testing.T) {
	id := uuid.New()
	a := &ent.Attribute{
		ID:            id,
		UserID:        "0870cc52019f46f696e3817c2b27d9d0",
		AttributeName: "sick_leave",
		JSONValue:     map[string]interface{}{"value": false},
		UpdatedAt:     time.Now(),
	}

	raw, err := envelope(a)
	if err != nil {
		t.Fatalf("envelope: %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	for key, want := range map[string]interface{}{
		"id":             id.String(),
		"attribute_name": "sick_leave",
		"user_id":        "0870cc52019f46f696e3817c2b27d9d0",
		"value":          false,
	} {
		if got[key] != want {
			t.Errorf("%s: want %v, got %v", key, want, got[key])
		}
	}
}

// A command must not fold the metadata back into the stored value: it is read
// from the row, never from the envelope we published.
func TestCommandDoesNotStoreEnvelopeMetadata(t *testing.T) {
	a := &ent.Attribute{
		ID:            uuid.New(),
		UserID:        "u",
		AttributeName: "sleep_time",
		JSONValue:     map[string]interface{}{"time": "21:00:00", "onlyFridays": false},
	}

	next, err := applyCommand(a, []byte("23:30:00"))
	if err != nil {
		t.Fatalf("applyCommand: %v", err)
	}
	for _, key := range []string{"id", "attribute_name", "user_id", "updated_at"} {
		if _, ok := next[key]; ok {
			t.Errorf("%q leaked into the stored value: %v", key, next)
		}
	}
	if next["time"] != "23:30:00" || next["onlyFridays"] != false {
		t.Fatalf("the other keys must survive: %v", next)
	}
}
