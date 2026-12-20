package ha_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/davehornigan/hassio-attributes/internal/ha"
)

// fakeHA plays the Home Assistant side of the handshake: greet, check the
// token, answer get_states.
func fakeHA(t *testing.T, token string, states string) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		require.NoError(t, conn.WriteJSON(map[string]string{"type": "auth_required", "ha_version": "2026.12.2"}))

		var auth struct {
			Type        string `json:"type"`
			AccessToken string `json:"access_token"`
		}
		if err := conn.ReadJSON(&auth); err != nil {
			return
		}
		if auth.AccessToken != token {
			_ = conn.WriteJSON(map[string]string{"type": "auth_invalid", "message": "Invalid access token"})
			return
		}
		require.NoError(t, conn.WriteJSON(map[string]string{"type": "auth_ok"}))

		var cmd struct {
			ID   int    `json:"id"`
			Type string `json:"type"`
		}
		if err := conn.ReadJSON(&cmd); err != nil {
			return
		}
		// An unrelated event first: the client must skip it.
		_ = conn.WriteJSON(map[string]interface{}{"id": 99, "type": "event"})
		_ = conn.WriteMessage(websocket.TextMessage,
			[]byte(`{"id":`+strconv.Itoa(cmd.ID)+`,"type":"result","success":true,"result":`+states+`}`))
	}))
}

func wsURL(srv *httptest.Server) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/websocket"
}

const sampleStates = `[
  {"entity_id":"person.dave","state":"home","attributes":{"user_id":"0870cc52019f46f696e3817c2b27d9d0","friendly_name":"Dave Hornigan"}},
  {"entity_id":"person.yaroslav","state":"home","attributes":{"user_id":"45640a935f714f768c5e23ad891b1668","friendly_name":"Yaroslav"}},
  {"entity_id":"person.guest","state":"away","attributes":{"friendly_name":"Guest without a login"}},
  {"entity_id":"sensor.dave_benefit_money","state":"150","attributes":{"friendly_name":"Dave - Benefit Money"}}
]`

func TestFetchPersonsReturnsOnlyPeopleWithLogins(t *testing.T) {
	srv := fakeHA(t, "good-token", sampleStates)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	got, err := ha.Client{WSURL: wsURL(srv), Token: "good-token"}.FetchPersons(ctx)
	require.NoError(t, err)

	require.Equal(t, []ha.Person{
		{UserID: "0870cc52019f46f696e3817c2b27d9d0", Name: "Dave Hornigan"},
		{UserID: "45640a935f714f768c5e23ad891b1668", Name: "Yaroslav"},
	}, got, "a person without user_id and a non-person entity must be skipped")
}

func TestFetchPersonsRejectsBadToken(t *testing.T) {
	srv := fakeHA(t, "good-token", sampleStates)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := ha.Client{WSURL: wsURL(srv), Token: "wrong"}.FetchPersons(ctx)
	require.Error(t, err)
	require.Contains(t, err.Error(), "authentication rejected")
}
