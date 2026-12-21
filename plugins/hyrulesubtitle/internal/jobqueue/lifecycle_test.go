package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestRunningCancellationAndRetryNeverOverlap(t *testing.T) {
	started := make(chan Reporter, 2)
	cancelled := make(chan struct{}, 1)
	release := make(chan struct{})
	q := newTestQueue(t, 2, 1, func(ctx context.Context, j Job, report Reporter) (json.RawMessage, error) {
		started <- report
		if j.Attempt == 1 {
			<-ctx.Done()
			cancelled <- struct{}{}
			<-release // Deliberately hold the old execution while testing Retry.
		}
		return json.RawMessage(`{"done":true}`), nil
	})
	// Release even if an assertion fails, so cleanup can join the handler.
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	job := submit(t, q, "key")
	oldReporter := receive(t, started)
	if err := oldReporter(Progress{Percent: 25, Stage: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := q.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	receive(t, cancelled)
	if err := q.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := oldReporter(Progress{Percent: 90}); !errors.Is(err, context.Canceled) {
		t.Fatalf("late report: %v", err)
	}
	if _, err := q.Retry(job.ID); !errors.Is(err, ErrNotRetryable) {
		t.Fatalf("overlapping retry: %v", err)
	}
	if _, err := q.Submit("test", "next", nil); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("exiting handler freed capacity: %v", err)
	}
	if got, _ := q.Get(job.ID); got.State != Cancelled || got.Progress.Percent != 25 {
		t.Fatalf("cancel state: %+v", got)
	}
	once.Do(func() { close(release) })
	deadline := time.Now().Add(5 * time.Second)
	for {
		retried, err := q.Retry(job.ID)
		if err == nil {
			if retried.ID != job.ID || retried.State != Queued || retried.Attempt != 1 || retried.Progress.Percent != 0 {
				t.Fatalf("retry: %+v", retried)
			}
			break
		}
		if !errors.Is(err, ErrNotRetryable) || time.Now().After(deadline) {
			t.Fatalf("retry after exit: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	receive(t, started)
	finished := waitJob(t, q, job.ID, Completed)
	if finished.Attempt != 2 {
		t.Fatalf("attempts: %d", finished.Attempt)
	}
	if err := oldReporter(Progress{Percent: 1}); err == nil {
		t.Fatal("expired reporter accepted")
	}
	if got, _ := q.Get(job.ID); got.Progress.Percent != 100 {
		t.Fatal("old attempt corrupted progress")
	}
}

func TestQueuedCancellationNeverExecutes(t *testing.T) {
	calls := make(chan string, 3)
	q := newTestQueue(t, 1, 3, func(ctx context.Context, j Job, _ Reporter) (json.RawMessage, error) {
		calls <- j.Key
		if j.Key == "blocker" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return nil, nil
	})
	first := submit(t, q, "blocker")
	receive(t, calls)
	second := submit(t, q, "cancel-me")
	if err := q.Cancel(second.ID); err != nil {
		t.Fatal(err)
	}
	third := submit(t, q, "third")
	if err := q.Cancel(first.ID); err != nil {
		t.Fatal(err)
	}
	waitJob(t, q, third.ID, Completed)
	if got := receive(t, calls); got != "third" {
		t.Fatalf("cancelled queued job executed: %s", got)
	}
	cancelled := waitJob(t, q, second.ID, Cancelled)
	if cancelled.Attempt != 0 {
		t.Fatal("cancelled queued job started")
	}
}

func TestFailureAndRetry(t *testing.T) {
	q := newTestQueue(t, 1, 2, func(_ context.Context, j Job, report Reporter) (json.RawMessage, error) {
		if j.Attempt == 1 {
			if err := report(Progress{Percent: 60, Stage: "failed-step"}); err != nil {
				return nil, err
			}
			return json.RawMessage(`{"partial":true}`), errors.New("provider unavailable")
		}
		if j.Progress != (Progress{}) || j.Error != "" || j.Result != nil {
			return nil, errors.New("retry retained old output")
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	job := submit(t, q, "failure")
	failed := waitJob(t, q, job.ID, Failed)
	if failed.Error != "provider unavailable" || failed.Result != nil || failed.Attempt != 1 {
		t.Fatalf("failure: %+v", failed)
	}
	if _, err := q.Retry(job.ID); err != nil {
		t.Fatal(err)
	}
	finished := waitJob(t, q, job.ID, Completed)
	if finished.Attempt != 2 || finished.Error != "" || string(finished.Result) != `{"ok":true}` {
		t.Fatalf("retry result: %+v", finished)
	}
}

func TestInvalidReportsAndResults(t *testing.T) {
	for _, percent := range []int{-1, 101} {
		t.Run(strconv.Itoa(percent), func(t *testing.T) {
			q := newTestQueue(t, 1, 1, func(_ context.Context, _ Job, report Reporter) (json.RawMessage, error) {
				if err := report(Progress{Percent: percent}); err == nil {
					return nil, errors.New("invalid report accepted")
				}
				return json.RawMessage(`not-json`), nil
			})
			job := submit(t, q, "bad-result")
			got := waitJob(t, q, job.ID, Failed)
			if got.Error != "jobqueue: handler returned invalid JSON" || got.Progress.Percent != 0 {
				t.Fatalf("invalid result: %+v", got)
			}
		})
	}
}

func TestCloseRequeuesAndRejectsMutation(t *testing.T) {
	q := newTestQueue(t, 1, 2, block)
	first := submit(t, q, "running")
	waitJob(t, q, first.ID, Running)
	second := submit(t, q, "queued")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Go(func() { errs <- q.Close() })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{first.ID, second.ID} {
		waitJob(t, q, id, Queued)
	}
	if _, err := q.Submit("test", "", nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := q.Cancel(first.ID); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if _, err := q.Retry(first.ID); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if len(q.List()) != 2 {
		t.Fatal("Close discarded work")
	}
}

func TestParentCancellationJoinsWorkers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	q, err := New(ctx, Config{t.TempDir(), 2, 2}, block)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q.Close(); err != nil {
			t.Error(err)
		}
	})
	job := submit(t, q, "running")
	waitJob(t, q, job.ID, Running)
	cancel()
	receive(t, q.done)
	waitJob(t, q, job.ID, Queued)
	if _, err := q.Submit("test", "new", nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}
