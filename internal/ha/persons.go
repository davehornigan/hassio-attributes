// Package ha talks to Home Assistant over its WebSocket API.
//
// Only what the attribute service needs: the list of people, so an attribute's
// device carries a human name instead of a 32 hex user id.
package ha

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

// Person is a Home Assistant person entity that is linked to a login.
type Person struct {
	UserID string
	Name   string
	// Slug is the entity id suffix: "dave" for person.dave.
	Slug string
}

type Client struct {
	WSURL string
	Token string
	// Log is optional: it only reports entities that had to be skipped.
	Log *logrus.Entry
}

type envelope struct {
	ID      int             `json:"id,omitempty"`
	Type    string          `json:"type"`
	Success *bool           `json:"success,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Message string          `json:"message,omitempty"`
}

type state struct {
	EntityID string `json:"entity_id"`
	// Attributes stay raw on purpose. get_states returns every entity in the
	// installation, and other integrations put values of their own under
	// user_id (a number, for one). Decoding all of them into a typed struct
	// meant a single unrelated entity failed the whole sync.
	Attributes json.RawMessage `json:"attributes"`
}

// personAttributes is only ever decoded for person.* entities.
type personAttributes struct {
	UserID       string `json:"user_id"`
	FriendlyName string `json:"friendly_name"`
}

// FetchPersons returns every person entity that is tied to a Home Assistant
// user. People without a login are skipped: there is nothing to attach
// attributes to.
func (c Client) FetchPersons(ctx context.Context) ([]Person, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, c.WSURL, http.Header{})
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", c.WSURL, err)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(deadline)
		_ = conn.SetWriteDeadline(deadline)
	}

	// 1. Home Assistant greets with auth_required.
	var greeting envelope
	if err := conn.ReadJSON(&greeting); err != nil {
		return nil, fmt.Errorf("read greeting: %w", err)
	}
	if greeting.Type != "auth_required" {
		return nil, fmt.Errorf("unexpected greeting %q", greeting.Type)
	}

	// 2. Authenticate with a long-lived access token.
	if err := conn.WriteJSON(map[string]string{
		"type":         "auth",
		"access_token": c.Token,
	}); err != nil {
		return nil, fmt.Errorf("send auth: %w", err)
	}
	var authResult envelope
	if err := conn.ReadJSON(&authResult); err != nil {
		return nil, fmt.Errorf("read auth result: %w", err)
	}
	if authResult.Type != "auth_ok" {
		return nil, fmt.Errorf("authentication rejected: %s %s", authResult.Type, authResult.Message)
	}

	// 3. Ask for the states and keep the person entities.
	if err := conn.WriteJSON(map[string]interface{}{
		"id":   1,
		"type": "get_states",
	}); err != nil {
		return nil, fmt.Errorf("send get_states: %w", err)
	}

	for {
		var msg envelope
		if err := conn.ReadJSON(&msg); err != nil {
			return nil, fmt.Errorf("read states: %w", err)
		}
		// Anything that is not our answer (events, pings) is ignored.
		if msg.Type != "result" || msg.ID != 1 {
			continue
		}
		if msg.Success != nil && !*msg.Success {
			return nil, fmt.Errorf("get_states failed: %s", msg.Message)
		}
		var states []state
		if err := json.Unmarshal(msg.Result, &states); err != nil {
			return nil, fmt.Errorf("decode states: %w", err)
		}
		persons, skipped := personsFrom(states)
		if len(skipped) > 0 && c.Log != nil {
			c.Log.WithField("entities", skipped).
				Warn("ha: skipped person entities with unreadable attributes")
		}
		return persons, nil
	}
}

// personsFrom keeps the people with a login and reports the person entities
// whose attributes could not be read, so one odd entity costs us that person
// and not the whole sync.
func personsFrom(states []state) (persons []Person, skipped []string) {
	persons = make([]Person, 0, len(states))
	for _, s := range states {
		if !strings.HasPrefix(s.EntityID, "person.") {
			continue
		}
		var attrs personAttributes
		if err := json.Unmarshal(s.Attributes, &attrs); err != nil {
			skipped = append(skipped, s.EntityID)
			continue
		}
		if attrs.UserID == "" {
			continue
		}
		slug := strings.TrimPrefix(s.EntityID, "person.")
		name := attrs.FriendlyName
		if name == "" {
			name = slug
		}
		persons = append(persons, Person{UserID: attrs.UserID, Name: name, Slug: slug})
	}
	return persons, skipped
}
