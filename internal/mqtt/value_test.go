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
	h := held{
		v: &ent.AttributeValue{
			ID:        id,
			UserID:    "0870cc52019f46f696e3817c2b27d9d0",
			JSONValue: map[string]interface{}{"value": false},
			UpdatedAt: time.Now(),
		},
		a: &ent.Attribute{
			Name: "sick_leave",
		},
	}

	raw, err := envelope(h)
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
	h := held{
		v: &ent.AttributeValue{
			ID:        uuid.New(),
			UserID:    "u",
			JSONValue: map[string]interface{}{"time": "21:00:00", "only_fridays": false},
		},
		a: &ent.Attribute{
			Name: "sleep_time",
		},
	}

	next, err := applyCommand(h, []byte("23:30:00"))
	if err != nil {
		t.Fatalf("applyCommand: %v", err)
	}
	for _, key := range []string{"id", "attribute_name", "user_id", "updated_at"} {
		if _, ok := next[key]; ok {
			t.Errorf("%q leaked into the stored value: %v", key, next)
		}
	}
	// A time is stored like every other type now, and a row written in the
	// old shape leaves that shape behind rather than keeping two clocks.
	if next["value"] != "23:30:00" {
		t.Fatalf("the clock belongs under value: %v", next)
	}
	if _, ok := next["time"]; ok {
		t.Errorf("the old clock key must go: %v", next)
	}
	if _, ok := next["only_fridays"]; ok {
		t.Errorf("the old flag must go: %v", next)
	}
}

// A stored time of day travels as it is stored: wall-clock time, no zone and
// no date. Home Assistant turns it into a moment with today_at, because it is
// the one that knows the house's zone.
func TestTimePublishesTheStoredClock(t *testing.T) {
	h := held{
		v: &ent.AttributeValue{
			ID:        uuid.New(),
			UserID:    "u",
			JSONValue: map[string]interface{}{"time": "21:00:00", "only_fridays": false},
		},
		a: &ent.Attribute{
			Name:     "sleep_time",
			Writable: ptr(false),
		},
	}

	raw, err := envelope(h)
	if err != nil {
		t.Fatalf("envelope: %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["value"] != "21:00:00" {
		t.Errorf("want the stored clock, got %v", got["value"])
	}
	if got["time"] != "21:00:00" {
		t.Errorf("time key lost: %v", got["time"])
	}
	// Keys travel as stored, with no rewriting on the way out.
	if got["only_fridays"] != false {
		t.Errorf("stored key must reach Home Assistant unchanged: %v", got)
	}
}

// A writable time stays a bare clock: the time platform rejects a datetime.
func TestWritableTimeStaysAClock(t *testing.T) {
	h := held{
		v: &ent.AttributeValue{
			ID:        uuid.New(),
			UserID:    "u",
			JSONValue: map[string]interface{}{"time": "21:00:00"},
		},
		a: &ent.Attribute{
			Name:     "sleep_time",
			Writable: ptr(true),
		},
	}
	raw, err := envelope(h)
	if err != nil {
		t.Fatalf("envelope: %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["value"] != "21:00:00" {
		t.Errorf("want a bare clock, got %v", got["value"])
	}
}

// Keys are never rewritten, in either direction: a value spelled one way in
// the database reaches Home Assistant spelled the same way, and comes back the
// same way again. Deliberately uses a camelCase key the service does not know,
// so the test keeps its meaning whatever the real attributes are called.
func TestKeysAreNeverRewritten(t *testing.T) {
	h := held{
		v: &ent.AttributeValue{
			ID:        uuid.New(),
			UserID:    "u",
			JSONValue: map[string]interface{}{"time": "21:00:00", "someFlag": true},
		},
		a: &ent.Attribute{
			Name:     "sleep_time",
			Writable: ptr(true),
		},
	}

	raw, err := envelope(h)
	if err != nil {
		t.Fatalf("envelope: %v", err)
	}
	var published map[string]interface{}
	if err := json.Unmarshal(raw, &published); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if published["someFlag"] != true {
		t.Errorf("key was rewritten on the way out: %v", published)
	}
	if _, ok := published["some_flag"]; ok {
		t.Errorf("a snake_case twin appeared: %v", published)
	}

	next, err := applyCommand(h, []byte("22:15:00"))
	if err != nil {
		t.Fatalf("applyCommand: %v", err)
	}
	if next["someFlag"] != true {
		t.Errorf("stored key was renamed: %v", next)
	}
	if _, ok := next["some_flag"]; ok {
		t.Errorf("key was rewritten on the way in: %v", next)
	}
}

// ptr spells out a flag a test sets on purpose. The flags are nullable, and
// null means nobody said: attrs.Exposed and attrs.Writable decide those.
func ptr(b bool) *bool { return &b }
