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
)

// Person is a Home Assistant person entity that is linked to a login.
type Person struct {
	UserID string
	Name   string
}

type Client struct {
	WSURL string
	Token string
}

type envelope struct {
	ID      int             `json:"id,omitempty"`
	Type    string          `json:"type"`
	Success *bool           `json:"success,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Message string          `json:"message,omitempty"`
}

type state struct {
	EntityID   string `json:"entity_id"`
	Attributes struct {
		UserID       string `json:"user_id"`
		FriendlyName string `json:"friendly_name"`
	} `json:"attributes"`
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
		return personsFrom(states), nil
	}
}

func personsFrom(states []state) []Person {
	out := make([]Person, 0, len(states))
	for _, s := range states {
		if !strings.HasPrefix(s.EntityID, "person.") {
			continue
		}
		if s.Attributes.UserID == "" {
			continue
		}
		name := s.Attributes.FriendlyName
		if name == "" {
			name = strings.TrimPrefix(s.EntityID, "person.")
		}
		out = append(out, Person{UserID: s.Attributes.UserID, Name: name})
	}
	return out
}
