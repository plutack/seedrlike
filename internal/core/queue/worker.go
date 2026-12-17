package queue

import (
	"context"
	"errors"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/plutack/go-gofile/api"
	ws "github.com/plutack/seedrlike/internal/core/websocket"
	database "github.com/plutack/seedrlike/internal/database/sqlc"
	laravel "go.laravel.com"
	framework "go.laravel.com/queue"
)

var errDownloadFailed = errors.New("download failed; inspect Seedrlike job logs")

const (
	Connection        = "seedrlike"
	Lane              = "torrents"
	WorkerConcurrency = maxQueueSize
)

// ProcessDownload serializes only the durable domain ID, not credentials,
// magnet links, file selection, or a second copy of the job's stage.
type ProcessDownload struct {
	ID string `json:"id"`
}

func (ProcessDownload) JobName() string { return "seedrlike.download" }

func (ProcessDownload) JobOptions() framework.Options {
	return framework.Options{Queue: Lane, Tries: 100, Timeout: 48 * time.Hour, Backoff: []time.Duration{time.Second, 5 * time.Second, time.Minute}}
}

func (j ProcessDownload) Handle(ctx context.Context) error {
	return laravel.ServicesOf[*Executor](ctx).Process(ctx, j.ID)
}

// If Laravel exhausts delivery retries while the database is unavailable, the
// publisher can enqueue the still-durable record again once it recovers.
func (j ProcessDownload) Failed(ctx context.Context, _ error) error {
	q := laravel.ServicesOf[*Executor](ctx).Downloads
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, task := range q.tasks {
		if task.job.ID == j.ID {
			task.dispatched = false
			break
		}
	}
	return nil
}

type Executor struct {
	Downloads  *DownloadQueue
	Client     *torrent.Client
	NewGofile  func() *api.Api
	RemoteRoot string
	Library    *database.Queries
	Progress   *ws.WebsocketManager
	Shutdown   context.Context
}

func (e *Executor) Process(ctx context.Context, id string) error {
	q := e.Downloads
	q.mu.Lock()
	var task *DownloadTask
	for _, t := range q.tasks {
		if t.job.ID == id {
			task = t
			break
		}
	}
	if task == nil {
		q.mu.Unlock()
		return nil // A repeated delivery after terminal commit is harmless.
	}
	if task.running {
		q.mu.Unlock()
		return framework.Release(time.Second)
	}
	task.running = true
	q.mu.Unlock()
	defer func() { q.mu.Lock(); task.running = false; q.mu.Unlock() }()

	if e.Shutdown != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		stop := context.AfterFunc(e.Shutdown, cancel)
		defer cancel()
		defer stop()
		if e.Shutdown.Err() != nil {
			cancel()
		}
	}
	// The GoFile SDK mutates its HTTP client's timeout during upload.
	var remote *api.Api
	if e.NewGofile != nil {
		remote = e.NewGofile()
	}
	err := q.run(ctx, task, e.Client, remote, e.RemoteRoot, e.Library, e.Progress)
	if err != nil && errors.Is(err, ctx.Err()) {
		return framework.Release(time.Second)
	}
	if err != nil {
		return errors.New("unable to persist download outcome")
	}
	if q.current(task).Status == StatusFailed {
		return framework.Fail(errDownloadFailed)
	}
	return nil
}

func (q *DownloadQueue) releaseReservation(task *DownloadTask) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if task.reserved {
		q.activeBytes -= task.job.Reserved
		task.reserved = false
	}
}
