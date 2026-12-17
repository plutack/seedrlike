package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	laravel "go.laravel.com"

	"github.com/plutack/seedrlike/internal/database/migrations"
	"github.com/plutack/seedrlike/internal/jobs"
	"github.com/plutack/seedrlike/internal/notifications"
	"github.com/plutack/seedrlike/internal/observability"

	"github.com/anacrolix/torrent"
	"github.com/plutack/go-gofile/api"
	"github.com/plutack/seedrlike/internal/core/client"
	"github.com/plutack/seedrlike/internal/core/queue"
	ws "github.com/plutack/seedrlike/internal/core/websocket"
	database "github.com/plutack/seedrlike/internal/database/sqlc"
)

type Server struct {
	app              *laravel.App
	http             http.Handler
	torrentClient    *torrent.Client
	queue            *queue.DownloadQueue
	gofileClient     *api.Api
	rootFolderID     string
	db               *sql.DB
	dbQueries        *database.Queries
	websocketManager *ws.WebsocketManager
	previewClient    *torrent.Client
	jobStore         *jobs.Store
	dataDir          string
	runtimeLock      *sql.Conn
	executor         *queue.Executor
}

func storageDirectory() (string, error) {
	p := os.Getenv("DOWNLOAD_DIR")
	if p == "" {
		p = "./data/downloads"
	}
	return filepath.Abs(p)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.http.ServeHTTP(w, r)
}

func New(ctx context.Context) (*Server, error) {
	// Schema must be ready before torrent clients, remote calls, or workers start.
	frameworkDB, err := openDatabase()
	if err != nil {
		slog.Error("startup_step_failed", "step", "database_configuration", "error_type", fmt.Sprintf("%T", err))
		return nil, err
	}
	conn := frameworkDB.Pool()
	ready := false
	defer func() {
		if !ready {
			frameworkDB.Close()
		}
	}()
	startupCtx, cancelStartup := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelStartup()
	if err = conn.PingContext(startupCtx); err != nil {
		slog.Error("startup_step_failed", "step", "database_connect", "error_type", fmt.Sprintf("%T", err))
		return nil, fmt.Errorf("database: %w", err)
	}
	slog.Info("startup_step_completed", "step", "database_connect")
	if err = migrations.Up(startupCtx, conn); err != nil {
		return nil, err
	}
	runtimeLock, err := lockDownloadRuntime(startupCtx, conn)
	if err != nil {
		slog.Error("startup_step_failed", "step", "download_runtime_lock", "error_type", fmt.Sprintf("%T", err))
		return nil, fmt.Errorf("acquire download runtime: %w", err)
	}
	defer func() {
		if !ready {
			_ = closeRuntimeLock(runtimeLock)
		}
	}()
	dataDir, err := storageDirectory()
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dataDir, 0700); err != nil {
		slog.Error("startup_step_failed", "step", "download_directory", "error_type", fmt.Sprintf("%T", err))
		return nil, err
	}
	config := torrent.NewDefaultClientConfig()
	config.DataDir = dataDir
	c, err := client.New(config)
	if err != nil {
		reason := "torrent_client_initialization_failed"
		if errors.Is(err, syscall.EADDRINUSE) {
			reason = "torrent_port_in_use_stop_existing_instance"
		}
		slog.Error("startup_step_failed", "step", "torrent_client", "port", config.ListenPort, "reason", reason, "error_type", fmt.Sprintf("%T", err))
		return nil, err
	}

	timeout := 60
	retryCount := 2
	apiToken := os.Getenv("GOFILE_API_KEY")
	newGofile := func() *api.Api {
		return api.New(&api.Options{APIToken: &apiToken, RetryCount: &retryCount, Timeout: &timeout})
	}
	u := newGofile()
	q := queue.New()
	wm := ws.New()

	userInfo, err := u.GetAccountID()
	if err != nil {
		slog.Error("startup_step_failed", "step", "gofile_account", "error_type", fmt.Sprintf("%T", err))
		c.Close()
		return nil, err
	}
	accountInfo, err := u.GetAccountInformation(userInfo.Data.ID)
	if err != nil {
		slog.Error("startup_step_failed", "step", "gofile_account_information", "error_type", fmt.Sprintf("%T", err))
		c.Close()
		return nil, err
	}
	db := database.New(conn)
	store := jobs.New(conn)
	if err = q.Configure(store, dataDir, notifications.New(conn).Notify); err != nil {
		c.Close()
		slog.Error("startup_step_failed", "step", "queue_recovery", "error_type", fmt.Sprintf("%T", err))
		return nil, fmt.Errorf("recover jobs after schema migration: %w", err)
	}
	previewConfig := torrent.NewDefaultClientConfig()
	previewConfig.DataDir = filepath.Join(dataDir, "metadata")
	previewConfig.ListenPort = 0
	previewConfig.NoUpload = true
	previewClient, err := client.New(previewConfig)
	if err != nil {
		c.Close()
		return nil, err
	}
	r := accountInfo.Data.RootFolder
	// make rootFolder public
	u.UpdateContent(r, "public", true)
	s := &Server{
		torrentClient:    c,
		queue:            q,
		gofileClient:     u,
		rootFolderID:     r,
		db:               conn,
		dbQueries:        db,
		websocketManager: wm,
		previewClient:    previewClient,
		jobStore:         store,
		dataDir:          dataDir,
		runtimeLock:      runtimeLock,
		executor: &queue.Executor{Downloads: q, Client: c, NewGofile: newGofile, RemoteRoot: r,
			Library: db, Progress: wm, Shutdown: ctx},
	}
	s.app, err = s.application(frameworkDB)
	if err != nil {
		previewClient.Close()
		c.Close()
		return nil, err
	}
	if err := s.resetDownloadLane(startupCtx); err != nil {
		s.Close()
		return nil, fmt.Errorf("reconcile download queue: %w", err)
	}
	s.http = observability.HTTP(s.app)
	ready = true
	go wm.Run()
	return s, nil
}
