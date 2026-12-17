package api

import (
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"

	sqlmysql "github.com/go-sql-driver/mysql"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/middleware"
	framework "go.laravel.com/queue"

	"github.com/plutack/seedrlike/internal/core/queue"
)

func (s *Server) application(conn *db.DB) (*laravel.App, error) {
	return laravel.New(laravel.Options{
		DB:       conn,
		Routes:   laravel.Routes{Bare: s.routes},
		Jobs:     []any{queue.ProcessDownload{}},
		Services: func(*config.Env, *laravel.App) any { return s.executor },
		QueueConnections: map[string]framework.Connection{
			queue.Connection: {Driver: framework.NewDatabaseDriver(conn, "seedrlike_queue_jobs"), Queue: queue.Lane},
		},
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Queue.Failed.Table = "seedrlike_queue_failed_jobs"
		},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			// Legacy deployments may receive a proxy-rewritten Host. Absolute links
			// use APP_BASE_URL and mutations still enforce the existing origin policy.
			m.Global.Remove(middleware.TrustHosts{}, middleware.SpoofMethods{})
		},
		// Seedrlike logs route templates, not concrete paths. Continue using its
		// access logger instead of Laravel's path-based default access log.
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func openDatabase() (*db.DB, error) {
	if raw := os.Getenv("DATABASE_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || strings.TrimPrefix(u.Path, "/") == "" ||
			(u.Scheme != "mysql" && u.Scheme != "mariadb") {
			return nil, errors.New("DATABASE_URL must be a MySQL or MariaDB URL selecting an existing database")
		}
		params := u.Query()
		params.Set("parseTime", "true")
		u.RawQuery = params.Encode()
		return db.Open(db.Config{URL: u.String()}, mysql.Driver)
	}

	cfg, err := sqlmysql.ParseDSN(os.Getenv("GOOSE_DBSTRING"))
	if err != nil {
		return nil, err
	}
	if cfg.DBName == "" {
		return nil, errors.New("GOOSE_DBSTRING must select an existing database")
	}
	cfg.ParseTime = true
	return db.Open(db.Config{URL: "mysql://legacy"}, legacyMySQL{mysql.Driver, cfg})
}

// Preserve all installed MySQL DSN options, including Unix socket and TLS
// settings, while exposing the same pool through Laravel's database scope.
type legacyMySQL struct {
	db.Driver
	config *sqlmysql.Config
}

func (d legacyMySQL) Open(cfg db.Config) (*sql.DB, db.Dialect, error) {
	connector, err := sqlmysql.NewConnector(d.config.Clone())
	if err != nil {
		return nil, 0, err
	}
	pool := sql.OpenDB(cfg.WrapConnector(connector))
	cfg.Apply(pool)
	return pool, db.MySQL, nil
}
