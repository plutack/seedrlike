package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/plutack/seedrlike/internal/auth"
	"github.com/plutack/seedrlike/internal/core/queue"
	"github.com/plutack/seedrlike/internal/database/migrations"
	database "github.com/plutack/seedrlike/internal/database/sqlc"
	"github.com/plutack/seedrlike/internal/jobs"
	"github.com/plutack/seedrlike/internal/observability"
	framework "go.laravel.com/queue"
	"golang.org/x/crypto/bcrypt"
)

// Use a disposable schema: this test applies real migrations and inserts fixtures.
func TestLaravelWithExistingMySQLData(t *testing.T) {
	dsn := os.Getenv("SEEDRLIKE_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set SEEDRLIKE_TEST_MYSQL_DSN to a disposable MySQL or MariaDB schema")
	}
	t.Setenv("GOOSE_DBSTRING", dsn)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("APP_BASE_URL", "")
	t.Setenv("ADMIN_USERNAME", "seedrlike-test-admin")
	conn, err := openDatabase()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	pool := conn.Pool()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := migrations.Up(ctx, pool); err != nil {
		t.Fatal(err)
	}
	queries := database.New(pool)
	password := "test-password"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	const userID = "f210c4b6-d128-4d49-86f1-4b27bd8eaecd"
	if err := queries.CreateUser(ctx, database.CreateUserParams{ID: userID, Username: "seedrlike-test-admin", PasswordHash: string(hash)}); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Up(ctx, pool); err != nil {
		t.Fatalf("reopening existing migration history: %v", err)
	}

	store := jobs.New(pool)
	legacy := jobs.Job{ID: uuid.NewString(), InfoHash: strings.Repeat("a", 40), Status: queue.StatusUploading, Stage: queue.StatusUploading}
	legacy.Magnet = "magnet:?xt=urn:btih:" + legacy.InfoHash
	if err := store.Create(ctx, &legacy); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	interrupted := filepath.Join(dataDir, "jobs", legacy.ID)
	if err := os.MkdirAll(interrupted, 0700); err != nil {
		t.Fatal(err)
	}
	downloads := queue.New()
	if err := downloads.Configure(store, dataDir, nil); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: pool, dbQueries: queries, jobStore: store, queue: downloads,
		executor: &queue.Executor{Downloads: downloads}}
	lock, err := lockDownloadRuntime(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := lockDownloadRuntime(ctx, pool); err == nil {
		_ = closeRuntimeLock(other)
		t.Fatal("second download runtime acquired the database")
	}
	defer closeRuntimeLock(lock)
	app, err := s.application(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	s.app = app
	workerContext := app.Context(ctx)
	if _, err := framework.From(workerContext).Connection(queue.Connection).Dispatch(workerContext, queue.ProcessDownload{ID: legacy.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.resetDownloadLane(ctx); err != nil {
		t.Fatal(err)
	}
	if err := downloads.Publish(workerContext); err != nil {
		t.Fatal(err)
	}
	if err := s.WorkDownloads(ctx, "--stop-when-empty"); err != nil {
		t.Fatal(err)
	}
	if active, err := store.Active(ctx); err != nil || len(active) != 0 {
		t.Fatalf("legacy upload was not settled: %+v, %v", active, err)
	}
	if _, err := os.Stat(interrupted); err != nil {
		t.Fatalf("interrupted upload artifacts were lost: %v", err)
	}
	h := observability.HTTP(app)
	request := func(method, target string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	login := request("POST", "/login", url.Values{"username": {"seedrlike-test-admin"}, "password": {password}, "remember_me": {"on"}}, nil)
	cookies := login.Result().Cookies()
	if login.Code != http.StatusSeeOther || len(cookies) != 1 || cookies[0].Name != "token" || cookies[0].MaxAge != int(auth.RememberTokenDuration/time.Second) {
		t.Fatalf("existing login: %d, %s", login.Code, login.Body)
	}
	for _, target := range []string{"/", "/admin", "/settings", "/health"} {
		if w := request("GET", target, nil, cookies[0]); w.Code != 200 {
			t.Errorf("GET %s: %d: %.300s", target, w.Code, w.Body)
		}
	}
	magnet := url.Values{"magnet-link": {"magnet:?xt=urn:btih:0123456789012345678901234567890123456789&dn=integration"}}
	queued := request("POST", "/downloads", magnet, cookies[0])
	if queued.Code != 200 || queued.Header().Get("HX-Trigger") != "download-queued" {
		t.Fatalf("authenticated enqueue: %d, %s", queued.Code, queued.Body)
	}
	active, err := store.Active(ctx)
	if err != nil || len(active) != 1 || active[0].UserID != userID {
		t.Fatalf("queued job did not retain owner: %+v, %v", active, err)
	}
	if w := request("DELETE", "/downloads/"+active[0].ID, nil, cookies[0]); w.Code != 200 {
		t.Fatalf("owner cancellation: %d, %s", w.Code, w.Body)
	}
	if err := downloads.Publish(workerContext); err != nil {
		t.Fatal(err)
	}
	if err := s.WorkDownloads(ctx, "--stop-when-empty"); err != nil {
		t.Fatal(err)
	}
	metrics, err := store.Metrics(ctx)
	counts := make(map[string]int64)
	for _, metric := range metrics {
		counts[metric.Status] = metric.Jobs
	}
	if err != nil || len(counts) != 2 || counts["failed"] != 1 || counts["stopped"] != 1 {
		t.Fatalf("expected one interrupted upload and one stopped job: %+v, %v", metrics, err)
	}
	registration := request("POST", "/register", url.Values{"username": {"seedrlike-test-registration"}, "password": {password}}, nil)
	if registration.Code != http.StatusSeeOther || len(registration.Result().Cookies()) != 1 {
		t.Fatalf("new registration: %d, %s", registration.Code, registration.Body)
	}
	verified, err := queries.GetUserByUsername(ctx, "seedrlike-test-registration")
	if err != nil || !verified.CreatedAt.Valid || !auth.CheckPasswordHash(password, verified.PasswordHash) {
		t.Fatalf("registered user not readable by existing queries: %v", err)
	}
}
