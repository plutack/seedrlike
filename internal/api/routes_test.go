package api

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	ws "github.com/plutack/seedrlike/internal/core/websocket"
	"github.com/plutack/seedrlike/internal/observability"
)

func TestLaravelRoutesPreserveBrowserContract(t *testing.T) {
	t.Setenv("APP_BASE_URL", "")
	s := &Server{websocketManager: ws.New()}
	app, err := s.application(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	h := observability.HTTP(app)
	for _, tc := range []struct {
		method, path, body, wantBody string
		code                         int
	}{
		{"GET", "/assets/images/file.svg", "", "svg", 200},
		{"GET", "/login", "", "username", 200},
		{"POST", "/register", "username=&password=", "Username and password required", 200},
		{"DELETE", "/downloads/test-job", "", "Sign in", 401},
		{"GET", "/admin", "", "Unauthorized", 401},
		{"GET", "/settings", "", "Sign in", 401},
		{"GET", "/search?q=ab", "", "", 200},
		{"GET", "/downloads/test-job", "", "", 405},
		{"GET", "/unknown", "", "", 404},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("X-Request-ID", "caller-id")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.wantBody) {
				t.Fatalf("want status %d and body containing %q; got %d: %.300s", tc.code, tc.wantBody, w.Code, w.Body)
			}
			if id := w.Header().Get("X-Request-ID"); id == "" || id == "caller-id" {
				t.Fatalf("invalid request ID %q", id)
			}
		})
	}

	r := httptest.NewRequest("POST", "/downloads", nil)
	r.Header.Set("Origin", "https://elsewhere.example")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("cross-origin mutation returned %d", w.Code)
	}
}

func TestBrowserLoadsSvelteShellAndEmbeddedBundle(t *testing.T) {
	s := &Server{}
	app, err := s.application(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h := observability.HTTP(app)
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	asset := regexp.MustCompile(`src="(/workspace-assets/assets/[^\"]+\.js)"`).FindStringSubmatch(w.Body.String())
	if w.Code != 200 || len(asset) != 2 || strings.Contains(w.Body.String(), "htmx") {
		t.Fatalf("bad workspace response: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", asset[1], nil))
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), "javascript") || w.Body.Len() < 1024 {
		t.Fatalf("bundle not served: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestLaravelRouteCanUpgradeWebSocket(t *testing.T) {
	manager := ws.New()
	go manager.Run()
	s := &Server{websocketManager: manager}
	app, err := s.application(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	manager.SendProgress(ws.TorrentUpdate{Type: "torrent update", ID: "test-job", Status: "downloading"})
	server := httptest.NewServer(observability.HTTP(app))
	defer server.Close()
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", http.Header{"Origin": {server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var update ws.TorrentUpdate
	if err := c.ReadJSON(&update); err != nil || update.ID != "test-job" {
		t.Fatalf("initial progress update: %+v, %v", update, err)
	}
}
