package queue

import (
	"context"
	"crypto/sha1"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/google/uuid"
	"github.com/plutack/seedrlike/internal/jobs"
)

func TestRecoveredDownloadRechecksPartialDataAndCanPause(t *testing.T) {
	first := sha1.Sum([]byte("abcd"))
	second := sha1.Sum([]byte("efgh"))
	info, err := bencode.Marshal(metainfo.Info{Name: "partial.bin", Length: 8, PieceLength: 4, Pieces: append(first[:], second[:]...)})
	if err != nil {
		t.Fatal(err)
	}
	meta := &metainfo.MetaInfo{InfoBytes: info}
	hash := meta.HashInfoBytes().String()
	job := jobs.Job{ID: uuid.NewString(), InfoHash: hash, Magnet: "magnet:?xt=urn:btih:" + hash, Status: StatusDownloading, Stage: StatusDownloading}
	s := &fakeStore{active: []jobs.Job{job}}
	q := configured(t, s)
	jobDir := filepath.Join(q.dataDir, job.ID)
	if err = os.MkdirAll(filepath.Join(jobDir, "torrent"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = persistMetadata(jobDir, meta); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(jobDir, "torrent", "partial.bin"), []byte("abcd"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := torrent.NewDefaultClientConfig()
	cfg.DataDir = t.TempDir()
	cfg.NoDHT = true
	cfg.NoDefaultPortForwarding = true
	cfg.DisableTrackers = true
	cfg.DisablePEX = true
	cfg.DisableTCP = true
	cfg.DisableUTP = true
	cfg.DisableWebtorrent = true
	cfg.DisableWebseeds = true
	c, err := torrent.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- q.run(ctx, q.tasks[0], c, nil, "", nil, nil) }()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
verify:
	for {
		tasks := q.Snapshot().Tasks
		if len(tasks) == 1 && tasks[0].Completed == 4 {
			break verify
		}
		select {
		case err := <-done:
			t.Fatalf("download ended before partial data was verified: %v", err)
		case <-ctx.Done():
			t.Fatal("did not verify saved piece")
		case <-tick.C:
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("pause: %v", err)
	}
	if len(s.finished) != 0 || q.Snapshot().ReservedBytes != 0 {
		t.Fatal("pause settled a resumable job or leaked its reservation")
	}
	if _, err := os.Stat(filepath.Join(jobDir, "metadata.torrent")); err != nil {
		t.Fatal(err)
	}
}
