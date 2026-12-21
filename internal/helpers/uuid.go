package helpers

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// UUIDFromString reads a row id in either of the two spellings this API hands
// out.
//
// A query returns the Relay global id — base64 of "Attribute:<uuid>" — so
// anything that reads a row and then changes it passes that straight back.
// A script written against the table passes the bare UUID instead. Taking
// only the second one meant the page's own settings and delete buttons were
// refused on every row, with a message about a UUID the caller never typed.
func UUIDFromString(id string) (*uuid.UUID, error) {
	if uid, err := uuid.Parse(id); err == nil {
		return &uid, nil
	}
	if uid, ok := uuidFromGlobalID(id); ok {
		return uid, nil
	}
	return nil, fmt.Errorf("invalid ID %q: neither a UUID nor a global id", id)
}

// uuidFromGlobalID undoes GraphQLStringIDFromUUID. The type in front of the
// colon is not checked against anything: the resolver looks the id up in the
// table it owns, so an id from another type simply finds nothing.
func uuidFromGlobalID(id string) (*uuid.UUID, bool) {
	raw, err := base64.StdEncoding.DecodeString(id)
	if err != nil {
		return nil, false
	}
	_, tail, found := strings.Cut(string(raw), ":")
	if !found {
		return nil, false
	}
	uid, err := uuid.Parse(tail)
	if err != nil {
		return nil, false
	}
	return &uid, true
}

func GraphQLStringIDFromUUID(uid uuid.UUID, resourceName string) string {
	id := fmt.Sprintf("%s:%s", resourceName, uid.String())

	return base64.StdEncoding.EncodeToString([]byte(id))
}
