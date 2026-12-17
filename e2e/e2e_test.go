// Package e2e drives a running Courier deployment through the gateway's
// public REST and WebSocket APIs, exactly like the browser client does.
//
//	COURIER_URL=http://localhost:8080 COURIER_WEB_URL=http://localhost:3000 go test -v ./...
package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

var baseURL = func() string {
	if u := os.Getenv("COURIER_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "http://localhost:8080"
}()

type user struct {
	ID       string
	Username string
	Token    string
}

type frame struct {
	Type        string          `json:"type"`
	ClientMsgID string          `json:"client_msg_id"`
	Data        json.RawMessage `json:"data"`
	Error       string          `json:"error"`
}

func TestMessagingFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	waitReady(t, ctx)

	suffix := randHex(4)
	ana := register(t, "ana_"+suffix)
	bob := register(t, "bob_"+suffix)
	cy := register(t, "cy_"+suffix)
	eve := register(t, "eve_"+suffix)

	// ana creates a private room with bob and cy.
	var created struct {
		Room struct {
			ID        string   `json:"id"`
			MemberIDs []string `json:"member_ids"`
		} `json:"room"`
	}
	call(t, ana, "POST", "/api/v1/rooms", map[string]any{
		"name": "e2e " + suffix, "members": []string{bob.Username, cy.Username}, "is_private": true,
	}, 201, &created)
	roomID := created.Room.ID
	if len(created.Room.MemberIDs) != 3 {
		t.Fatalf("room members = %v", created.Room.MemberIDs)
	}

	// ana and bob go online; cy stays offline.
	anaWS := dial(t, ctx, ana)
	bobWS := dial(t, ctx, bob)
	time.Sleep(300 * time.Millisecond) // let both gateways subscribe

	// ana sends over the WebSocket and mentions bob.
	body := fmt.Sprintf("hello @%s", bob.Username)
	if err := wsjson.Write(ctx, anaWS, map[string]string{"type": "send", "room_id": roomID, "body": body, "client_msg_id": "c1"}); err != nil {
		t.Fatal(err)
	}
	ack := readUntil(t, ctx, anaWS, "ack")
	var sent struct {
		ID       string   `json:"id"`
		Mentions []string `json:"mentions"`
	}
	_ = json.Unmarshal(ack.Data, &sent)
	if sent.ID == "" || len(sent.Mentions) != 1 || sent.Mentions[0] != bob.Username {
		t.Fatalf("ack = %s", ack.Data)
	}

	// bob gets the message live, then a mention notification.
	live := readUntil(t, ctx, bobWS, "message")
	if !bytes.Contains(live.Data, []byte(sent.ID)) {
		t.Fatalf("bob got %s", live.Data)
	}
	notif := readUntil(t, ctx, bobWS, "notification")
	if !bytes.Contains(notif.Data, []byte("NOTIFICATION_KIND_MENTION")) {
		t.Fatalf("bob's notification = %s", notif.Data)
	}

	// cy was offline, so the queue consumer leaves an inbox entry.
	eventually(t, ctx, func() bool {
		var c struct {
			Count string `json:"count"` // int64 is a JSON string in protojson
		}
		call(t, cy, "GET", "/api/v1/notifications/unread-count", nil, 200, &c)
		return c.Count == "1"
	})
	var inbox struct {
		Notifications []struct {
			Kind      string `json:"kind"`
			MessageID string `json:"message_id"`
		} `json:"notifications"`
	}
	call(t, cy, "GET", "/api/v1/notifications", nil, 200, &inbox)
	if inbox.Notifications[0].Kind != "NOTIFICATION_KIND_MESSAGE" || inbox.Notifications[0].MessageID != sent.ID {
		t.Fatalf("cy's inbox = %+v", inbox)
	}
	call(t, cy, "POST", "/api/v1/notifications/read", map[string]any{"all": true}, 200, nil)

	// Retrying with the same client_msg_id is idempotent.
	var retried struct {
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
	}
	call(t, ana, "POST", "/api/v1/rooms/"+roomID+"/messages", map[string]string{"body": body, "client_msg_id": "c1"}, 201, &retried)
	if retried.Message.ID != sent.ID {
		t.Fatalf("retry created a new message %s", retried.Message.ID)
	}
	var history struct {
		Messages []json.RawMessage `json:"messages"`
	}
	call(t, bob, "GET", "/api/v1/rooms/"+roomID+"/messages", nil, 200, &history)
	if len(history.Messages) != 1 {
		t.Fatalf("history has %d messages, want 1", len(history.Messages))
	}

	// Private room: eve can't read or join it.
	call(t, eve, "GET", "/api/v1/rooms/"+roomID+"/messages", nil, 403, nil)
	call(t, eve, "POST", "/api/v1/rooms/"+roomID+"/join", nil, 403, nil)

	// Logout revokes the token everywhere.
	call(t, ana, "POST", "/api/v1/auth/logout", nil, 204, nil)
	call(t, ana, "GET", "/api/v1/me", nil, 401, nil)

	anaWS.Close(websocket.StatusNormalClosure, "")
	bobWS.Close(websocket.StatusNormalClosure, "")
}

// ---------- helpers ----------

func waitReady(t *testing.T, ctx context.Context) {
	t.Helper()
	eventually(t, ctx, func() bool {
		resp, err := http.Get(baseURL + "/readyz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	})
}

func register(t *testing.T, name string) *user {
	t.Helper()
	var out struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		AccessToken string `json:"access_token"`
	}
	call(t, nil, "POST", "/api/v1/auth/register", map[string]string{
		"username": name, "email": name + "@example.com", "password": "correct-horse-battery",
	}, 201, &out)
	return &user{ID: out.User.ID, Username: name, Token: out.AccessToken}
}

func call(t *testing.T, u *user, method, path string, body any, want int, out any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, baseURL+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if u != nil {
		req.Header.Set("Authorization", "Bearer "+u.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw bytes.Buffer
	_, _ = raw.ReadFrom(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, want, raw.String())
	}
	if out != nil {
		if err := json.Unmarshal(raw.Bytes(), out); err != nil {
			t.Fatalf("%s %s: decoding %q: %v", method, path, raw.String(), err)
		}
	}
}

func dial(t *testing.T, ctx context.Context, u *user) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(baseURL, "http") + "/ws?token=" + u.Token
	c, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {baseURL}}})
	if err != nil {
		t.Fatalf("dial as %s: %v", u.Username, err)
	}
	return c
}

func readUntil(t *testing.T, ctx context.Context, c *websocket.Conn, typ string) frame {
	t.Helper()
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		var f frame
		if err := wsjson.Read(rctx, c, &f); err != nil {
			t.Fatalf("waiting for %q frame: %v", typ, err)
		}
		if f.Type == "error" {
			t.Fatalf("error frame: %s", f.Error)
		}
		if f.Type == typ {
			return f
		}
	}
}

func eventually(t *testing.T, ctx context.Context, cond func() bool) {
	t.Helper()
	for {
		if cond() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("condition not met before timeout")
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
