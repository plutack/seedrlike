package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"time"

	"go.laravel.com/console"
	framework "go.laravel.com/queue"

	"github.com/plutack/seedrlike/internal/core/queue"
)

func lockDownloadRuntime(ctx context.Context, pool *sql.DB) (*sql.Conn, error) {
	conn, err := pool.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var name string
	if err := conn.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&name); err != nil {
		_ = conn.Close()
		return nil, err
	}
	lock := fmt.Sprintf("seedrlike:runtime:%x", sha256.Sum256([]byte(name)))[:64]
	var acquired sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, 0)", lock).Scan(&acquired); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		_ = conn.Close()
		return nil, errors.New("another Seedrlike torrent runtime owns this database")
	}
	return conn, nil
}

// resetDownloadLane runs only under the single-runtime lock, before HTTP and
// queue:work start. Laravel messages here are replaceable pointers; the
// existing Download_Jobs table is the source of truth, including on upgrades.
func (s *Server) resetDownloadLane(ctx context.Context) error {
	ctx = s.app.Context(ctx)
	_, err := framework.From(ctx).Clear(ctx, queue.Connection, queue.Lane)
	return err
}

// WorkDownloads runs Laravel's actual worker command inside the HTTP process.
// The shared runtime keeps disk reservations, cancellation and /ws consistent.
func (s *Server) WorkDownloads(ctx context.Context, extra ...string) error {
	ctx = s.app.Context(ctx)
	args := []string{"queue:work", queue.Connection, "--queue=" + queue.Lane,
		"--concurrency=" + strconv.Itoa(queue.WorkerConcurrency), "--sleep=1"}
	args = append(args, extra...)
	out := io.Writer(io.Discard)
	if len(extra) > 0 {
		out = os.Stderr
	}
	return s.app.Call(ctx, console.New(os.Stdin, out, out), args...)
}

// WatchDownloadRuntime stops the process if its lock-owning session is lost.
func (s *Server) WatchDownloadRuntime(ctx context.Context) error {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			check, cancel := context.WithTimeout(ctx, 3*time.Second)
			err := s.runtimeLock.PingContext(check)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Error("download_runtime_lock_lost", "error_type", fmt.Sprintf("%T", err))
				return errors.New("download runtime lost database session")
			}
		}
	}
}

func (s *Server) PublishDownloads(ctx context.Context) {
	s.queue.DispatchPending(s.app.Context(ctx))
}

// Returning a named-lock session to sql.DB does not release its lock.
func closeRuntimeLock(conn *sql.Conn) error {
	err := conn.Raw(func(any) error { return driver.ErrBadConn })
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) {
		return nil
	}
	return errors.Join(err, conn.Close())
}

func (s *Server) Close() {
	s.previewClient.Close()
	s.torrentClient.Close()
	if err := closeRuntimeLock(s.runtimeLock); err != nil {
		slog.Warn("download_runtime_lock_close_failed", "error_type", fmt.Sprintf("%T", err))
	}
	_ = s.app.Close()
}
