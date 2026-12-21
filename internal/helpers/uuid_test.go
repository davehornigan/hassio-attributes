package helpers

import (
	"testing"

	"github.com/google/uuid"
)

// The id a caller has is whichever one they were given, and a query gives
// them the global id. Both have to lead back to the same row.
func TestUUIDFromStringTakesBothSpellings(t *testing.T) {
	want := uuid.MustParse("1a72eef3-0ea8-4eb2-a9af-edb1c35110ed")

	for name, id := range map[string]string{
		"bare uuid":                want.String(),
		"global id":                GraphQLStringIDFromUUID(want, "Attribute"),
		"another type's global id": GraphQLStringIDFromUUID(want, "User"),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := UUIDFromString(id)
			if err != nil {
				t.Fatalf("%s: %v", id, err)
			}
			if *got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		})
	}
}

func TestUUIDFromStringRefusesNonsense(t *testing.T) {
	for name, id := range map[string]string{
		"empty":                "",
		"not an id at all":     "hello",
		"base64 of not an id":  "aGVsbG86d29ybGQ=", // "hello:world"
		"base64 with no colon": "aGVsbG8=",         // "hello"
		"uuid missing a digit": "1a72eef3-0ea8-4eb2-a9af-edb1c35110e",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := UUIDFromString(id); err == nil {
				t.Errorf("accepted %q as %s", id, got)
			}
		})
	}
}
