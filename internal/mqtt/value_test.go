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

// A read-only time attribute is a sensor, and the timestamp device class needs
// a full datetime. Stored clocks are UTC, so the moment is UTC too: Home
// Assistant renders it in whatever zone the house is set to.
func TestReadOnlyTimePublishesTodaysMoment(t *testing.T) {
	a := &ent.Attribute{
		ID:            uuid.New(),
		UserID:        "u",
		AttributeName: "sleep_time",
		Writable:      false,
		JSONValue:     map[string]interface{}{"time": "18:00:00", "onlyFridays": false},
	}

	raw, err := envelope(a)
	if err != nil {
		t.Fatalf("envelope: %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	value, _ := got["value"].(string)
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("value is not a timestamp: %q", value)
	}
	today := time.Now().UTC()
	if at.Year() != today.Year() || at.YearDay() != today.YearDay() {
		t.Errorf("want today in UTC, got %s", value)
	}
	if h, m := at.UTC().Hour(), at.UTC().Minute(); h != 18 || m != 0 {
		t.Errorf("want 18:00 UTC, got %02d:%02d (%s)", h, m, value)
	}
	if _, off := at.Zone(); off != 0 {
		t.Errorf("want a UTC offset, got %s", value)
	}
	// The clock itself stays available as an attribute.
	if got["time"] != "18:00:00" {
		t.Errorf("time key lost: %v", got["time"])
	}
	// Keys travel as stored, with no rewriting on the way out.
	if got["onlyFridays"] != false {
		t.Errorf("stored key must reach Home Assistant unchanged: %v", got)
	}
}

// A writable time stays a bare clock: the time platform rejects a datetime.
func TestWritableTimeStaysAClock(t *testing.T) {
	a := &ent.Attribute{
		ID:            uuid.New(),
		UserID:        "u",
		AttributeName: "sleep_time",
		Writable:      true,
		JSONValue:     map[string]interface{}{"time": "21:00:00"},
	}
	raw, err := envelope(a)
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

// Keys are never rewritten, in either direction.
func TestCommandKeepsStoredSpelling(t *testing.T) {
	a := &ent.Attribute{
		ID:            uuid.New(),
		UserID:        "u",
		AttributeName: "sleep_time",
		Writable:      true,
		JSONValue:     map[string]interface{}{"time": "21:00:00", "onlyFridays": true},
	}
	next, err := applyCommand(a, []byte("22:15:00"))
	if err != nil {
		t.Fatalf("applyCommand: %v", err)
	}
	if next["onlyFridays"] != true {
		t.Errorf("stored key was renamed: %v", next)
	}
	if _, ok := next["only_fridays"]; ok {
		t.Errorf("key was rewritten: %v", next)
	}
}
