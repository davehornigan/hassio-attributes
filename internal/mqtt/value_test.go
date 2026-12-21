package mqtt

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
	"github.com/google/uuid"
)

// The state carries the row's identity so a Home Assistant script can mutate
// the attribute without decoding a global id out of the REST sensor.
func TestEnvelopeCarriesTheRowIdentity(t *testing.T) {
	id := uuid.New()
	h := heldValue(&ent.AttributeValue{
		ID:        id,
		UserID:    "0870cc52019f46f696e3817c2b27d9d0",
		JSONValue: map[string]interface{}{"value": false},
		UpdatedAt: time.Now(),
	}, &ent.Attribute{
		Name: "sick_leave",
	})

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
	h := heldValue(&ent.AttributeValue{
		ID:        uuid.New(),
		UserID:    "u",
		JSONValue: map[string]interface{}{"time": "21:00:00", "only_fridays": false},
	}, &ent.Attribute{
		Name: "sleep_time",
	})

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
	h := heldValue(&ent.AttributeValue{
		ID:        uuid.New(),
		UserID:    "u",
		JSONValue: map[string]interface{}{"time": "21:00:00", "only_fridays": false},
	}, &ent.Attribute{
		Name:     "sleep_time",
		Writable: ptr(false),
	})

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
	h := heldValue(&ent.AttributeValue{
		ID:        uuid.New(),
		UserID:    "u",
		JSONValue: map[string]interface{}{"time": "21:00:00"},
	}, &ent.Attribute{
		Name:     "sleep_time",
		Writable: ptr(true),
	})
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
	h := heldValue(&ent.AttributeValue{
		ID:        uuid.New(),
		UserID:    "u",
		JSONValue: map[string]interface{}{"time": "21:00:00", "someFlag": true},
	}, &ent.Attribute{
		Name:     "sleep_time",
		Writable: ptr(true),
	})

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

// Being given an attribute and having a value of it are two different
// things. Somebody given one without a value follows the attribute's
// default, and the state has to say so: a script reading the envelope sees
// "default": true, and knows the number it found is the attribute's rather
// than this person's answer.
func TestADefaultStandsInUntilTheyWriteTheirOwn(t *testing.T) {
	a := &ent.Attribute{
		Name:         "wake_time",
		ValueType:    attribute.ValueTypeTime,
		DefaultValue: map[string]interface{}{"value": "07:30:00"},
		UpdatedAt:    time.Now(),
	}
	h := heldValue(&ent.AttributeValue{
		ID:     uuid.New(),
		UserID: "0870cc52019f46f696e3817c2b27d9d0",
	}, a)

	if h.own() {
		t.Fatal("a default is not the person's own value")
	}
	if !h.publishable() {
		t.Fatal("a default is something to publish")
	}
	if got := h.stored()["value"]; got != "07:30:00" {
		t.Fatalf("stored: got %v, want the attribute's default", got)
	}

	raw, err := envelope(h)
	if err != nil {
		t.Fatalf("envelope: %v", err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out["value"] != "07:30:00" {
		t.Errorf("value: got %v, want 07:30:00", out["value"])
	}
	if out["default"] != true {
		t.Errorf("default: got %v, want true", out["default"])
	}
	// The row is what gives them the attribute, so a script has something
	// to write to even before anybody has written anything.
	if out["id"] == nil {
		t.Error("id: the row giving them the attribute is still a row")
	}
	if out["user_id"] != "0870cc52019f46f696e3817c2b27d9d0" {
		t.Errorf("user_id: got %v", out["user_id"])
	}
}

// A person's own value wins over the default, and the entity goes back to
// carrying a row id.
func TestTheirOwnValueWinsOverTheDefault(t *testing.T) {
	a := &ent.Attribute{
		Name:         "wake_time",
		ValueType:    attribute.ValueTypeTime,
		DefaultValue: map[string]interface{}{"value": "07:30:00"},
	}
	h := heldValue(&ent.AttributeValue{
		ID:        uuid.New(),
		UserID:    "u",
		JSONValue: map[string]interface{}{"value": "06:15:00"},
		UpdatedAt: time.Now(),
	}, a)

	if got := h.stored()["value"]; got != "06:15:00" {
		t.Fatalf("stored: got %v, want their own value", got)
	}
	raw, err := envelope(h)
	if err != nil {
		t.Fatalf("envelope: %v", err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := out["default"]; ok {
		t.Error("a value of their own is not a default")
	}
	if out["id"] == nil {
		t.Error("id: a value of their own has a row to point at")
	}
}

// Nothing is published to somebody who was never given the attribute,
// default or no default: having it is a row, not a house rule.
func TestAnAttributeNobodyGaveThemIsNotTheirs(t *testing.T) {
	withDefault := &ent.Attribute{
		Name:         "wake_time",
		ValueType:    attribute.ValueTypeTime,
		DefaultValue: map[string]interface{}{"value": "07:30:00"},
	}

	h := unbound("0870cc52019f46f696e3817c2b27d9d0", withDefault)
	if h.bound() {
		t.Error("nobody gave them this attribute")
	}
	if h.publishable() {
		t.Error("an attribute nobody gave them has no entity, default or not")
	}
}

// A row with no value and an attribute with no default describes an entity
// with nothing to show, so there is nothing to publish.
func TestNoValueAndNoDefaultIsNothingToPublish(t *testing.T) {
	h := heldValue(&ent.AttributeValue{
		ID:     uuid.New(),
		UserID: "0870cc52019f46f696e3817c2b27d9d0",
	}, &ent.Attribute{Name: "wake_time", ValueType: attribute.ValueTypeTime})

	if !h.bound() {
		t.Error("they were given the attribute")
	}
	if h.publishable() {
		t.Error("nobody has said what it holds, so there is nothing to publish")
	}
}
