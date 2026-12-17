package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/plutack/seedrlike/internal/api"
	"github.com/plutack/seedrlike/internal/observability"
)

func main() {
	if err := observability.Configure(os.Stdout, os.Getenv("LOG_LEVEL")); err != nil {
		slog.Error("logging_configuration_failed", "reason", "invalid_log_level")
		os.Exit(1)
	}
	if err := run(); err != nil {
		slog.Error("application_failed", "error_type", fmt.Sprintf("%T", err), "reason", "check_startup_steps_and_worker_logs")
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	slog.Info("application_starting")
	slog.Info("same_origin_policy", "app_base_url", os.Getenv("APP_BASE_URL"))
	s, err := api.New(ctx)
	if err != nil {
		return err
	}
	defer s.Close()

	listener, err := net.Listen("tcp", ":3000")
	if err != nil {
		reason := "http_listener_failed"
		if errors.Is(err, syscall.EADDRINUSE) {
			reason = "http_port_in_use_stop_existing_instance"
		}
		slog.Error("startup_step_failed", "step", "http_listen", "port", 3000, "reason", reason)
		return err
	}
	httpServer := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	webDone, workerDone, lockDone := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	go func() { lockDone <- s.WatchDownloadRuntime(ctx) }()
	publishDone := make(chan struct{})
	go func() { defer close(publishDone); s.PublishDownloads(ctx) }()
	go func() { workerDone <- s.WorkDownloads(ctx) }()
	go func() { webDone <- httpServer.Serve(listener) }()
	slog.Info("http_server_starting", "address", ":3000", "worker", "laravel queue:work")

	var stoppedWorker bool
	select {
	case err = <-webDone:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	case err = <-workerDone:
		stoppedWorker = true
		if err == nil && ctx.Err() == nil {
			err = errors.New("Laravel worker stopped unexpectedly")
		}
	case err = <-lockDone:
		if err != nil {
			// Do not let an old worker keep uploading without its exclusive lock.
			os.Exit(1)
		}
	case <-ctx.Done():
	}
	stop() // A second SIGINT/SIGTERM uses the process default again.
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if e := httpServer.Shutdown(shutdown); e != nil {
		_ = httpServer.Close()
	}
	<-publishDone
	if !stoppedWorker {
		err = errors.Join(err, <-workerDone)
	}
	return err
}
