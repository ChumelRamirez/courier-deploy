package e2e

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// webURL is the Angular app (courier-web). Its nginx serves the bundle and
// proxies /api and /ws to the gateway, which is what these tests check.
var webURL = func() string {
	if u := os.Getenv("COURIER_WEB_URL"); u != "" {
		return strings.TrimRight(u, "/")
	}
	return "http://localhost:3000"
}()

func TestWebApp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	eventually(t, ctx, func() bool {
		resp, err := http.Get(webURL + "/healthz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	})

	t.Run("serves the app for client-side routes", func(t *testing.T) {
		for _, path := range []string{"/", "/login", "/rooms/abc"} {
			resp, err := http.Get(webURL + path)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 || !strings.Contains(string(body), "<app-root>") {
				t.Fatalf("GET %s: %d, want the Angular index", path, resp.StatusCode)
			}
		}
	})

	t.Run("proxies the REST API", func(t *testing.T) {
		resp, err := http.Get(webURL + "/api/v1/me")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("GET /api/v1/me through web: %d, want 401 from the gateway", resp.StatusCode)
		}
	})

	t.Run("proxies the WebSocket", func(t *testing.T) {
		u := register(t, "web_"+randHex(4))
		url := "ws" + strings.TrimPrefix(webURL, "http") + "/ws?token=" + u.Token
		// Same-origin, as a browser on the web app would send it.
		c, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {webURL}}})
		if err != nil {
			t.Fatalf("dial through web: %v", err)
		}
		defer c.CloseNow()
		if err := wsjson.Write(ctx, c, map[string]string{"type": "ping"}); err != nil {
			t.Fatal(err)
		}
		readUntil(t, ctx, c, "pong")
	})
}
