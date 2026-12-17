package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/plutack/seedrlike/internal/core/queue"
	"github.com/plutack/seedrlike/internal/core/search"
	"github.com/plutack/seedrlike/internal/core/upload"
	database "github.com/plutack/seedrlike/internal/database/sqlc"
	"github.com/plutack/seedrlike/internal/notifications"
	"github.com/plutack/seedrlike/views/components"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func jsonRequest(method, target string, form url.Values) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
	r.Header.Set("Accept", "application/json")
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return r
}

func assertJSON(t *testing.T, h http.HandlerFunc, r *http.Request, status int, out any) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h(w, r)
	if w.Code != status || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Accept") {
		t.Fatalf("%s %s: expected JSON %d; got %d %v %s", r.Method, r.URL.Path, status, w.Code, w.Header(), w.Body.String())
	}
	d := json.NewDecoder(bytes.NewReader(w.Body.Bytes()))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		t.Fatalf("%s: %v: %s", r.URL.Path, err, w.Body.String())
	}
	return w
}

func TestExplicitJSONNegotiation(t *testing.T) {
	for accept, want := range map[string]bool{"": false, "*/*": false, "application/*": false, "application/json": true, "application/json;q=0": false, "text/html, application/json;q=0.1": false, "text/html;q=0.3, Application/JSON": true, "text/html, */*;q=0.5": false, "application/json;q=NaN": false} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Accept", accept)
		if got := WantsJSON(r); got != want {
			t.Errorf("Accept %q: got %v, want %v", accept, got, want)
		}
	}
	h := SameOriginMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("cross-site mutation reached handler") }))
	r := jsonRequest(http.MethodPost, "https://seed.example/downloads", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	var failure errorResponse
	assertJSON(t, h.ServeHTTP, r, http.StatusForbidden, &failure)
	if failure.Error != "Cross-site request rejected" {
		t.Fatal(failure)
	}
}

type browserQueue struct {
	request queue.DownloadRequest
	err     error
}

func (q *browserQueue) Add(r queue.DownloadRequest) error { q.request = r; return q.err }
func (*browserQueue) StopOwned(string, string) error      { return nil }

func TestDownloadSubmissionJSON(t *testing.T) {
	q := &browserQueue{}
	h := &DownloadHandler{queue: q}
	magnet := "magnet:?xt=urn:btih:0123456789012345678901234567890123456789"
	form := url.Values{"magnet-link": {magnet}, "is-zipped": {"on"}, "selection": {"explicit"}, "files": {"3", "4", "3"}}
	r := jsonRequest(http.MethodPost, "/downloads", form)
	r = r.WithContext(context.WithValue(r.Context(), UserIDKey, "owner"))
	var result messageResponse
	w := assertJSON(t, h.CreateNewDownload, r, http.StatusAccepted, &result)
	if result.Message != "Added to queue." || w.Header().Get("HX-Trigger") != "" || q.request.MagnetLink != magnet || !q.request.IsZipped || q.request.UserID == nil || *q.request.UserID != "owner" || len(q.request.Selected) != 2 {
		t.Fatalf("bad submission: %s %+v", w.Body, q.request)
	}
	var failure errorResponse
	form.Del("files")
	assertJSON(t, h.CreateNewDownload, jsonRequest(http.MethodPost, "/downloads", form), 400, &failure)
	if failure.Error != "select at least one file" {
		t.Fatal(failure)
	}
	form.Del("selection")
	q.err = errors.New("torrent already active")
	assertJSON(t, h.CreateNewDownload, jsonRequest(http.MethodPost, "/downloads", form), 409, &failure)
	q.err = errors.New("driver: private DSN and password")
	assertJSON(t, h.CreateNewDownload, jsonRequest(http.MethodPost, "/downloads", form), 503, &failure)
	if strings.Contains(failure.Error, "password") {
		t.Fatal(failure)
	}
	assertJSON(t, h.Preview, jsonRequest(http.MethodPost, "/downloads/preview", form), 503, &failure)
	assertJSON(t, h.Preview, jsonRequest(http.MethodPost, "/downloads/preview", url.Values{"magnet-link": {"invalid"}}), 400, &failure)
}

func TestTorrentMultipartJSON(t *testing.T) {
	info := metainfo.Info{Name: "bundle", PieceLength: 16384, Pieces: make([]byte, 20), Files: []metainfo.FileInfo{{Length: 3, Path: []string{"folder", "wanted.txt"}}}}
	raw, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: raw, Announce: "https://tracker.invalid/private-key"}
	var torrent bytes.Buffer
	if err := mi.Write(&torrent); err != nil {
		t.Fatal(err)
	}
	newRequest := func(action, selection, fileIndex string) *http.Request {
		t.Helper()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("torrent-file", "bundle.torrent")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(torrent.Bytes()); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"action": action, "selection": selection, "files": fileIndex, "is-zipped": "on"} {
			if err := writer.WriteField(name, value); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/downloads/torrent", &body)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		r.Header.Set("Accept", "application/json")
		return r
	}
	q := &browserQueue{}
	h := &DownloadHandler{queue: q}
	var preview previewResponse
	w := assertJSON(t, h.UploadTorrent, newRequest("preview", "", ""), 200, &preview)
	if preview.Name != "bundle" || !preview.IsZipped || len(preview.Files) != 1 || preview.Files[0] != (previewFile{0, "folder/wanted.txt", 3}) || q.request.TorrentData != nil || strings.Contains(w.Body.String(), "private-key") {
		t.Fatalf("bad preview: %s", w.Body)
	}
	var failure errorResponse
	assertJSON(t, h.UploadTorrent, newRequest("", "explicit", "9"), 400, &failure)
	var queued messageResponse
	assertJSON(t, h.UploadTorrent, newRequest("", "explicit", "0"), 202, &queued)
	if !bytes.Equal(q.request.TorrentData, torrent.Bytes()) || len(q.request.Selected) != 1 || q.request.Selected[0] != 0 {
		t.Fatal("not submitted with selection")
	}
}

func TestSearchJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "offline" {
			http.Error(w, "private upstream details", 500)
			return
		}
		if r.URL.Query().Get("q") != "ubuntu" {
			t.Errorf("unexpected search: %s", r.URL)
		}
		w.Write([]byte(`{"results":[{"name":"Ubuntu","magnet":"magnet:?xt=urn:btih:test","size_bytes":100,"seeders":2,"unknown_private":"secret"}],"matched_query":"ubuntu"}`))
	}))
	defer server.Close()
	router := routing.New()
	router.Get("/search", NewSearchHandler(search.New(server.URL, "", "")).Search)
	routes, err := router.Handler()
	if err != nil {
		t.Fatal(err)
	}
	h := &web.Kernel{Handler: routes}
	var result searchResponse
	assertJSON(t, h.ServeHTTP, jsonRequest(http.MethodGet, "/search?magnet-link=ubuntu", nil), 200, &result)
	if result.MatchedQuery != "ubuntu" || len(result.Results) != 1 || result.Results[0].Name != "Ubuntu" {
		t.Fatal(result)
	}
	assertJSON(t, h.ServeHTTP, jsonRequest(http.MethodGet, "/search?q=ab", nil), 200, &result)
	if result.Results == nil || len(result.Results) != 0 {
		t.Fatal(result)
	}
	var failure errorResponse
	assertJSON(t, h.ServeHTTP, jsonRequest(http.MethodGet, "/search?q=offline", nil), 502, &failure)
	if failure.Error == "" || strings.Contains(failure.Error, "private") {
		t.Fatal(failure)
	}
}

type browserAccount struct{ user database.User }

func (a *browserAccount) GetUserByUsername(_ context.Context, username string) (database.User, error) {
	if a.user.Username == "" || a.user.Username != username {
		return database.User{}, sql.ErrNoRows
	}
	return a.user, nil
}
func (a *browserAccount) CreateUser(_ context.Context, p database.CreateUserParams) error {
	a.user = database.User{ID: p.ID, Username: p.Username, PasswordHash: p.PasswordHash}
	return nil
}

func TestAuthMutationsJSON(t *testing.T) {
	t.Setenv("ADMIN_USERNAME", "operator")
	h := NewAuthHandler(&browserAccount{})
	form := url.Values{"username": {"operator"}, "password": {"private-password"}, "remember_me": {"on"}}
	var result authResponse
	registered := assertJSON(t, h.Register, jsonRequest(http.MethodPost, "/register", form), 201, &result)
	if !result.Authenticated || !result.IsAdmin || result.Username != "operator" || registered.Result().Cookies()[0].MaxAge != 0 {
		t.Fatal(result)
	}
	var failure errorResponse
	assertJSON(t, h.Register, jsonRequest(http.MethodPost, "/register", form), 409, &failure)
	loggedIn := assertJSON(t, h.Login, jsonRequest(http.MethodPost, "/login", form), 200, &result)
	cookie := loggedIn.Result().Cookies()[0]
	if cookie.MaxAge <= 0 || !cookie.HttpOnly || strings.Contains(loggedIn.Body.String(), "private-password") || strings.Contains(loggedIn.Body.String(), cookie.Value) || loggedIn.Header().Get("Location") != "" {
		t.Fatal("invalid login response")
	}
	form.Set("password", "wrong")
	assertJSON(t, h.Login, jsonRequest(http.MethodPost, "/login", form), 401, &failure)
	result = authResponse{}
	loggedOut := assertJSON(t, h.Logout, jsonRequest(http.MethodPost, "/logout", nil), 200, &result)
	if result.Authenticated || result.IsAdmin || result.Username != "" || loggedOut.Result().Cookies()[0].MaxAge != -1 {
		t.Fatal(result)
	}
}

type browserNotificationSettings struct {
	state   notifications.Settings
	testErr error
}

func (s *browserNotificationSettings) Settings(context.Context, string) (notifications.Settings, error) {
	return s.state, nil
}
func (s *browserNotificationSettings) Save(_ context.Context, _, email string, completed, failed bool) error {
	s.state = notifications.Settings{Email: email, Completed: completed, Failed: failed}
	return nil
}
func (*browserNotificationSettings) RequestVerification(context.Context, string) error { return nil }
func (s *browserNotificationSettings) Verify(_ context.Context, _, token string) error {
	if token != "opaque-token" {
		return notifications.ErrInvalidToken
	}
	s.state.Verified = true
	return nil
}
func (s *browserNotificationSettings) Test(context.Context, string) error { return s.testErr }

func TestSettingsJSONAndCSRF(t *testing.T) {
	svc := &browserNotificationSettings{}
	h := &SettingsHandler{service: svc}
	owner := func(r *http.Request) *http.Request {
		return r.WithContext(context.WithValue(r.Context(), UserIDKey, "owner"))
	}
	var result settingsResponse
	w := assertJSON(t, h.Settings, owner(jsonRequest(http.MethodGet, "/settings", nil)), 200, &result)
	cookie := w.Result().Cookies()[0]
	if cookie.Value != result.CSRF || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("invalid CSRF cookie")
	}
	var confirmation settingsVerificationResponse
	r := owner(jsonRequest(http.MethodGet, "/settings/verify?token=opaque-token", nil))
	r.AddCookie(cookie)
	assertJSON(t, h.Verify, r, 200, &confirmation)
	if confirmation.CSRF != result.CSRF || svc.state.Verified {
		t.Fatal("GET consumed verification token")
	}
	post := func(target string, form url.Values) *http.Request {
		form.Set("csrf", cookie.Value)
		r := owner(jsonRequest(http.MethodPost, target, form))
		r.AddCookie(cookie)
		return r
	}
	form := url.Values{"email": {"owner@example.invalid"}, "completed": {"on"}, "action": {"verify"}}
	var failure errorResponse
	assertJSON(t, h.Save, owner(jsonRequest(http.MethodPost, "/settings", form)), 403, &failure)
	assertJSON(t, h.Save, post("/settings", form), 200, &result)
	if result.CSRF != cookie.Value || result.Verified || !result.Completed || result.Failed || result.Email != "owner@example.invalid" {
		t.Fatal(result)
	}
	assertJSON(t, h.Verify, post("/settings/verify", url.Values{"token": {"wrong"}}), 400, &failure)
	assertJSON(t, h.Verify, post("/settings/verify", url.Values{"token": {"opaque-token"}}), 200, &result)
	if !result.Verified {
		t.Fatal(result)
	}
	assertJSON(t, h.Test, post("/settings/test", url.Values{}), 200, &result)
	if result.Message != "Test email sent." {
		t.Fatal(result)
	}
	svc.testErr = notifications.ErrRateLimited
	w = assertJSON(t, h.Test, post("/settings/test", url.Values{}), 429, &failure)
	if w.Header().Get("Retry-After") != "60" {
		t.Fatal("missing retry header")
	}
}

func TestLibraryJSON(t *testing.T) {
	state := &refreshState{items: [][]driver.Value{{"file", "file-id", "clip.mp4", int64(123), "2026-12-16 00:00:00", "store1"}}}
	db := sql.OpenDB(refreshConnector{state})
	defer db.Close()
	queries := database.New(db)
	var lib libraryResponse
	r := jsonRequest(http.MethodGet, "/?sort=name", nil)
	r = r.WithContext(context.WithValue(context.WithValue(r.Context(), UserIDKey, "private-owner"), AdminKey, true))
	assertJSON(t, GetTorrentsFromDBHomepage(queries, "remote-root"), r, 200, &lib)
	if !lib.Authenticated || !lib.IsAdmin || lib.FolderID != upload.RootFolderPlaceholder || lib.FolderName != "Home" || lib.Sort != "name" || lib.Order != "asc" || len(lib.Items) != 1 || lib.Items[0].MediaURL != "/media/file-id" || lib.Items[0].DownloadURL != "https://store1.gofile.io/download/web/file-id/clip.mp4" {
		t.Fatal(lib)
	}
	var failure errorResponse
	assertJSON(t, DeleteContentFromDB(nil, nil, nil), jsonRequest(http.MethodDelete, "/contents/file-id?type=file", nil), 401, &failure)
	assertJSON(t, DeleteStaleContentFromDB(nil, nil, nil), jsonRequest(http.MethodDelete, "/contents", nil), 401, &failure)
}

func TestAdminJSON(t *testing.T) {
	t.Setenv("ADMIN_USERNAME", "operator")
	h := &AdminHandler{queries: &adminLookupStub{user: database.User{Username: "operator"}}, dataDir: t.TempDir()}
	var failure errorResponse
	assertJSON(t, h.Dashboard, jsonRequest(http.MethodGet, "/admin?username=operator", nil), 401, &failure)
	r := jsonRequest(http.MethodGet, "/admin", nil)
	r = r.WithContext(context.WithValue(r.Context(), UserIDKey, "operator-id"))
	var result adminResponse
	assertJSON(t, h.Dashboard, r, 200, &result)
	if !result.DiskAvailable || result.QueueAvailable || result.MetricsAvailable || result.Stages == nil || result.Tasks == nil || result.Outcomes == nil {
		t.Fatal(result)
	}
	v := adminView(components.AdminDashboardData{Tasks: []components.AdminTask{{ID: "job-id", UserID: "private-owner-id", Speed: math.Inf(1)}}})
	body, err := json.Marshal(v)
	if err != nil || strings.Contains(string(body), "private-owner-id") || v.Tasks[0].Speed != 0 {
		t.Fatalf("unsafe admin task: %s %v", body, err)
	}
}
