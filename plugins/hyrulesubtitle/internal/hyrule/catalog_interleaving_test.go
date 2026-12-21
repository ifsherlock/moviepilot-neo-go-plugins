package hyrule

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

type catalogGatedBridge struct {
	*catalogTestBridge
	full             bool
	entered, release chan struct{}
	once             sync.Once
}

func (b *catalogGatedBridge) wait(ctx context.Context) error {
	b.once.Do(func() { close(b.entered) })
	select {
	case <-b.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *catalogGatedBridge) ListDirectories(ctx context.Context) ([]pluginsdk.DirectoryMapping, error) {
	if b.full {
		if err := b.wait(ctx); err != nil {
			return nil, err
		}
	}
	return b.catalogTestBridge.ListDirectories(ctx)
}

func (b *catalogGatedBridge) ListStorageFiles(ctx context.Context, storage, dir string) ([]pluginsdk.StorageEntry, error) {
	if !b.full && dir == "/media/Film" {
		if err := b.wait(ctx); err != nil {
			return nil, err
		}
	}
	return b.catalogTestBridge.ListStorageFiles(ctx, storage, dir)
}

func latestCatalogJob(t *testing.T, s *Service, kind string) jobqueue.Job {
	t.Helper()
	var latest jobqueue.Job
	for _, job := range s.queue.List() {
		if job.Kind == kind {
			latest = job
		}
	}
	if latest.ID == "" {
		t.Fatalf("missing %s job", kind)
	}
	return latest
}

func waitCatalogJobState(t *testing.T, s *Service, id, state string) jobqueue.Job {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		job, ok := s.queue.Get(id)
		if ok && job.State == state {
			return job
		}
		time.Sleep(time.Millisecond)
	}
	job, _ := s.queue.Get(id)
	t.Fatalf("job %s: got %s, want %s: %s", id, job.State, state, job.Error)
	return jobqueue.Job{}
}

func refreshCatalogHTTP(t *testing.T, s *Service) CatalogStatus {
	t.Helper()
	var status CatalogStatus
	if code := catalogHTTP(t, s, "POST", "/catalog/refresh", &status); code != 200 {
		t.Fatalf("refresh HTTP %d", code)
	}
	return status
}

func requireCatalogFullFailure(t *testing.T, s *Service, message string) {
	t.Helper()
	page := waitCatalog(t, s)
	if !strings.Contains(page.Error, message) || len(page.Items) != 1 || page.Items[0].SubtitleCount != 1 {
		t.Fatalf("directory success hid full failure or lost its subtitle update: %+v", page)
	}
	s.catalog.mu.RLock()
	defer s.catalog.mu.RUnlock()
	if s.catalog.status.State != "error" || !strings.Contains(s.catalog.status.Error, message) {
		t.Fatalf("full status was cleared by directory work: %+v", s.catalog.status)
	}
}

func TestCatalogFullFailureSurvivesDirectorySuccessAndRestart(t *testing.T) {
	for _, observeFailure := range []bool{false, true} {
		name := "unobserved failure"
		if observeFailure {
			name = "observed failure"
		}
		t.Run(name, func(t *testing.T) {
			s, bridge := subtitleCatalogService(t, map[string][]byte{"/media/Film/Film.mkv": nil})
			b := bridge.catalogTestBridge
			b.mu.Lock()
			b.err = errors.New("full index unavailable")
			b.mu.Unlock()
			refreshCatalogHTTP(t, s)
			full := latestCatalogJob(t, s, "catalog")
			waitCatalogJobState(t, s, full.ID, jobqueue.Failed)
			if observeFailure {
				if page := catalogPage(t, s, "/catalog"); !strings.Contains(page.Error, "full index unavailable") {
					t.Fatalf("full failure not exposed: %+v", page)
				}
			}
			b.add("local", "/media/Film/Film.chs.srt", []byte("fixture"))
			if err := s.catalogSubtitlesChanged(contract.Media{Storage: "local", Path: "/media/Film/Film.mkv"}); err != nil {
				t.Fatal(err)
			}
			requireCatalogFullFailure(t, s, "full index unavailable")
			if err := s.Close(context.Background()); err != nil {
				t.Fatal(err)
			}
			restarted := catalogTestService(t, b, s.dir)
			requireCatalogFullFailure(t, restarted, "full index unavailable")
			if len(restarted.queue.List()) != 3 {
				t.Fatal("reading the failed full index started another full scan")
			}
			b.mu.Lock()
			b.err = nil
			b.mu.Unlock()
			refreshCatalogHTTP(t, restarted)
			if page := waitCatalog(t, restarted); page.Error != "" || page.Items[0].SubtitleCount != 1 {
				t.Fatalf("successful full refresh did not clear its own failure: %+v", page)
			}
		})
	}
}

func TestCatalogExplicitFullRefreshQueuesBehindRunningDirectory(t *testing.T) {
	s, bridge := subtitleCatalogService(t, map[string][]byte{"/media/Film/Film.mkv": nil})
	b := &catalogGatedBridge{catalogTestBridge: bridge.catalogTestBridge, entered: make(chan struct{}), release: make(chan struct{})}
	s.host = b
	b.add("local", "/media/Film/Film.chs.srt", []byte("fixture"))
	if err := s.catalogSubtitlesChanged(contract.Media{Storage: "local", Path: "/media/Film/Film.mkv"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-b.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("directory read did not start")
	}
	directory := latestCatalogJob(t, s, catalogSubtitlesKind)
	if !catalogPage(t, s, "/catalog").Refreshing {
		t.Fatal("list did not expose directory refresh progress")
	}
	for range 3 {
		if status := refreshCatalogHTTP(t, s); !status.Refreshing || status.State != jobqueue.Queued {
			t.Fatalf("explicit full refresh was lost behind the directory: %+v", status)
		}
	}
	full := latestCatalogJob(t, s, "catalog")
	if full.State != jobqueue.Queued || full.Attempt != 0 || len(s.queue.List()) != 3 {
		t.Fatalf("full refresh was dropped, duplicated or ran concurrently: %+v", s.queue.List())
	}
	close(b.release)
	if page := waitCatalog(t, s); page.Error != "" || page.Items[0].SubtitleCount != 1 {
		t.Fatalf("interleaved refresh did not complete: %+v", page)
	}
	directory = waitCatalogJobState(t, s, directory.ID, jobqueue.Completed)
	full = waitCatalogJobState(t, s, full.ID, jobqueue.Completed)
	if full.Attempt != 1 || full.UpdatedAt.Before(directory.UpdatedAt) {
		t.Fatalf("jobs did not finish serially: directory=%+v full=%+v", directory, full)
	}
}

func TestCatalogRunningFullFailureRemainsAfterQueuedDirectorySucceeds(t *testing.T) {
	s, bridge := subtitleCatalogService(t, map[string][]byte{"/media/Film/Film.mkv": nil})
	b := &catalogGatedBridge{catalogTestBridge: bridge.catalogTestBridge, full: true, entered: make(chan struct{}), release: make(chan struct{})}
	s.host = b
	b.mu.Lock()
	b.err = errors.New("interleaved full failure")
	b.mu.Unlock()
	refreshCatalogHTTP(t, s)
	select {
	case <-b.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("full refresh did not start")
	}
	b.add("local", "/media/Film/Film.chs.srt", []byte("fixture"))
	if err := s.catalogSubtitlesChanged(contract.Media{Storage: "local", Path: "/media/Film/Film.mkv"}); err != nil {
		t.Fatal(err)
	}
	if directory := latestCatalogJob(t, s, catalogSubtitlesKind); directory.State != jobqueue.Queued {
		t.Fatalf("directory ran concurrently with full refresh: %+v", directory)
	}
	refreshCatalogHTTP(t, s)
	if len(s.queue.List()) != 3 {
		t.Fatal("directory work caused a duplicate full refresh")
	}
	close(b.release)
	requireCatalogFullFailure(t, s, "interleaved full failure")
}
