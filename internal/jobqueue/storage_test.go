package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"testing"
	"time"
)

func assertDiskError(t *testing.T, err error) {
	t.Helper()
	var pathErr *os.PathError
	var linkErr *os.LinkError
	if !errors.As(err, &pathErr) && !errors.As(err, &linkErr) {
		t.Fatalf("want underlying filesystem error, got %v", err)
	}
}

// A directory at the destination causes real replacement failures on Windows
// and Unix, even when tests run as an administrator/root.
func obstructRecord(t *testing.T, q *Queue, id string) {
	t.Helper()
	path := filepath.Join(q.store.dir, id+".json")
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
}

func failureQueue(t *testing.T, handler Handler) *Queue {
	t.Helper()
	q, err := New(context.Background(), Config{t.TempDir(), 1, 3}, handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { assertDiskError(t, q.Close()) })
	return q
}

func TestSubmitPersistenceFailureIsVisible(t *testing.T) {
	q := failureQueue(t, block)
	if err := os.Rename(q.store.dir, q.store.dir+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(q.store.dir, []byte("obstruction"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := q.Submit("test", "new", nil)
	assertDiskError(t, err)
	if len(q.List()) != 0 {
		t.Fatal("failed persistence admitted a job")
	}
	receive(t, q.done)
	_, err = q.Submit("test", "another", nil)
	assertDiskError(t, err)
}

func TestMutationPersistenceFailures(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		q := failureQueue(t, block)
		job := submit(t, q, "running")
		waitJob(t, q, job.ID, Running)
		obstructRecord(t, q, job.ID)
		assertDiskError(t, q.Cancel(job.ID))
		receive(t, q.done)
		waitJob(t, q, job.ID, Running) // Failed writes never publish a fake cancellation.
	})
	t.Run("retry", func(t *testing.T) {
		q := failureQueue(t, func(context.Context, Job, Reporter) (json.RawMessage, error) { return nil, errors.New("failed") })
		job := submit(t, q, "failed")
		waitJob(t, q, job.ID, Failed)
		obstructRecord(t, q, job.ID)
		_, err := q.Retry(job.ID)
		assertDiskError(t, err)
		receive(t, q.done)
		waitJob(t, q, job.ID, Failed)
	})
	t.Run("report", func(t *testing.T) {
		reports := make(chan Reporter, 1)
		q := failureQueue(t, func(ctx context.Context, _ Job, r Reporter) (json.RawMessage, error) {
			reports <- r
			return block(ctx, Job{}, r)
		})
		job := submit(t, q, "report")
		report := receive(t, reports)
		obstructRecord(t, q, job.ID)
		assertDiskError(t, report(Progress{Percent: 70, Stage: "work"}))
		receive(t, q.done)
		got := waitJob(t, q, job.ID, Running)
		if got.Progress.Percent != 0 {
			t.Fatal("failed progress was published")
		}
	})
}

func TestWorkerPersistenceFailures(t *testing.T) {
	t.Run("completion", func(t *testing.T) {
		release := make(chan struct{})
		q := failureQueue(t, func(ctx context.Context, _ Job, _ Reporter) (json.RawMessage, error) {
			select {
			case <-release:
				return json.RawMessage(`{"ok":true}`), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		job := submit(t, q, "complete")
		waitJob(t, q, job.ID, Running)
		obstructRecord(t, q, job.ID)
		close(release)
		receive(t, q.done)
		waitJob(t, q, job.ID, Running)
	})
	t.Run("start", func(t *testing.T) {
		release := make(chan struct{})
		calls := make(chan string, 3)
		q := failureQueue(t, func(ctx context.Context, j Job, _ Reporter) (json.RawMessage, error) {
			calls <- j.Key
			select {
			case <-release:
				return nil, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		submit(t, q, "first")
		receive(t, calls)
		second := submit(t, q, "second")
		obstructRecord(t, q, second.ID)
		close(release)
		receive(t, q.done)
		waitJob(t, q, second.ID, Queued)
		select {
		case got := <-calls:
			t.Fatalf("executed without durable running state: %s", got)
		default:
		}
	})
	t.Run("shutdown", func(t *testing.T) {
		q := failureQueue(t, block)
		job := submit(t, q, "close")
		waitJob(t, q, job.ID, Running)
		obstructRecord(t, q, job.ID)
		assertDiskError(t, q.Close())
		waitJob(t, q, job.ID, Running)
	})
}

func TestDurableSnapshotAndSnakeCase(t *testing.T) {
	cfg := Config{t.TempDir(), 1, 2}
	q, err := New(context.Background(), cfg, func(_ context.Context, _ Job, r Reporter) (json.RawMessage, error) {
		if err := r(Progress{Percent: 30, Stage: "work"}); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"done":true}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q.Close(); err != nil {
			t.Error(err)
		}
	})
	job := submit(t, q, "saved")
	waitJob(t, q, job.ID, Completed)
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.DataDir, "jobqueue", job.ID+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	want := []string{"attempt", "created_at", "error", "id", "key", "kind", "payload", "progress", "result", "state", "updated_at"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("JSON keys: %v", keys)
	}
	if string(object["state"]) != `"completed"` || string(object["result"]) != `{"done":true}` {
		t.Fatalf("record: %s", data)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("mode: %v", info.Mode())
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("temporary files leaked: %v", entries)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), ".jobqueue-interrupted.tmp"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	q2, err := New(context.Background(), cfg, block)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q2.Close(); err != nil {
			t.Error(err)
		}
	})
	got := waitJob(t, q2, job.ID, Completed)
	if got.Attempt != 1 || got.Key != "saved" {
		t.Fatalf("restored: %+v", got)
	}
	duplicate, err := q2.Submit("different", "saved", nil)
	if err != nil || duplicate.ID != job.ID {
		t.Fatalf("restart key: %+v %v", duplicate, err)
	}
}

func TestInvalidPersistedRecordsFailStartup(t *testing.T) {
	now := time.Now().UTC()
	valid := Job{ID: "0123456789abcdef0123456789abcdef", Key: "key", Kind: "test", State: Queued, Payload: json.RawMessage(`null`), CreatedAt: now, UpdatedAt: now}
	for _, name := range []string{"json", "state", "id", "progress", "duplicate-key", "directory", "capacity"} {
		t.Run(name, func(t *testing.T) {
			cfg := Config{t.TempDir(), 1, 1}
			dir := filepath.Join(cfg.DataDir, "jobqueue")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			job := valid
			switch name {
			case "state":
				job.State = "mystery"
			case "id":
				job.ID = "../unsafe"
			case "progress":
				job.Progress.Percent = 101
			}
			data, err := json.Marshal(job)
			if err != nil {
				t.Fatal(err)
			}
			if name == "json" {
				data = []byte("{")
			}
			path := filepath.Join(dir, valid.ID+".json")
			if name == "directory" {
				err = os.Mkdir(path, 0700)
			} else {
				err = os.WriteFile(path, data, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if name == "duplicate-key" || name == "capacity" {
				other := valid
				other.ID = "1123456789abcdef0123456789abcdef"
				if name == "capacity" {
					other.Key = "other"
				}
				data, err = json.Marshal(other)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, other.ID+".json"), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			q, err := New(context.Background(), cfg, block)
			if err == nil {
				q.Close()
				t.Fatal("invalid persisted records accepted")
			}
			if name == "capacity" && !errors.Is(err, ErrQueueFull) {
				t.Fatalf("capacity error: %v", err)
			}
		})
	}
	t.Run("data-dir-file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		_, err := New(context.Background(), Config{path, 1, 1}, block)
		assertDiskError(t, err)
	})
}
