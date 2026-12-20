package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCapacityIncludesRunningAndDedupBypassesCapacity(t *testing.T) {
	q := newTestQueue(t, 1, 2, block)
	first := submit(t, q, "first")
	waitJob(t, q, first.ID, Running)
	second := submit(t, q, "second")
	if _, err := q.Submit("test", "third", nil); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("full: %v", err)
	}
	duplicate, err := q.Submit("different", "first", make(chan int))
	if err != nil || duplicate.ID != first.ID || duplicate.Kind != "test" {
		t.Fatalf("idempotent submission: %+v, %v", duplicate, err)
	}
	if err := q.Cancel(second.ID); err != nil {
		t.Fatal(err)
	}
	submit(t, q, "third")
	if _, err := q.Retry(second.ID); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("retry full: %v", err)
	}
	if len(q.List()) != 3 {
		t.Fatal("rejected admission created a record")
	}
}

func TestBoundedConcurrency(t *testing.T) {
	var active, peak, executed atomic.Int32
	started := make(chan struct{}, 12)
	release := make(chan struct{})
	q := newTestQueue(t, 3, 12, func(ctx context.Context, _ Job, _ Reporter) (json.RawMessage, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		executed.Add(1)
		started <- struct{}{}
		select {
		case <-release:
			return json.RawMessage(`{"ok":true}`), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	var jobs []Job
	for i := 0; i < 12; i++ {
		jobs = append(jobs, submit(t, q, fmt.Sprint(i)))
	}
	for i := 0; i < 3; i++ {
		receive(t, started)
	}
	running, queued := 0, 0
	for _, j := range q.List() {
		if j.State == Running {
			running++
		}
		if j.State == Queued {
			queued++
		}
	}
	if running != 3 || queued != 9 {
		t.Fatalf("running=%d queued=%d", running, queued)
	}
	close(release)
	for _, j := range jobs {
		waitJob(t, q, j.ID, Completed)
	}
	if peak.Load() != 3 || executed.Load() != 12 {
		t.Fatalf("peak=%d executed=%d", peak.Load(), executed.Load())
	}
}

func TestConcurrentIdempotentSubmission(t *testing.T) {
	q := newTestQueue(t, 2, 2, block)
	type outcome struct {
		job Job
		err error
	}
	results := make(chan outcome, 40)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Go(func() { j, err := q.Submit("test", "same", nil); results <- outcome{j, err} })
	}
	wg.Wait()
	close(results)
	id := ""
	for got := range results {
		if got.err != nil {
			t.Fatal(got.err)
		}
		if id == "" {
			id = got.job.ID
		}
		if got.job.ID != id {
			t.Fatalf("duplicate jobs: %s and %s", id, got.job.ID)
		}
	}
	if len(q.List()) != 1 {
		t.Fatal("expected exactly one job")
	}
}

func TestSnapshotsAndCompletedKeyRetention(t *testing.T) {
	q := newTestQueue(t, 1, 4, func(_ context.Context, j Job, report Reporter) (json.RawMessage, error) {
		j.Payload[0] = 0 // Handler cannot mutate the queue-owned payload.
		if err := report(Progress{Percent: 45, Stage: "work", Message: "working"}); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"answer":42}`), nil
	})
	first := submit(t, q, "durable-key")
	first.Payload[0] = 0
	finished := waitJob(t, q, first.ID, Completed)
	if !json.Valid(finished.Payload) || finished.Progress.Percent != 100 || finished.Progress.Stage != "work" {
		t.Fatalf("bad snapshot: %+v", finished)
	}
	listed := q.List()
	listed[0].Result[0] = 0
	finished.Result[0] = 0
	again, _ := q.Get(first.ID)
	if !json.Valid(again.Result) {
		t.Fatal("caller mutated result")
	}
	dup, err := q.Submit("other", "durable-key", nil)
	if err != nil || dup.ID != first.ID || dup.State != Completed {
		t.Fatalf("terminal key lost: %+v %v", dup, err)
	}
	if _, err := q.Retry(first.ID); !errors.Is(err, ErrNotRetryable) {
		t.Fatalf("retry completed: %v", err)
	}
	if err := q.Cancel(first.ID); err == nil {
		t.Fatal("cancel completed succeeded")
	}
	a := submit(t, q, "")
	b := submit(t, q, "")
	if a.ID == b.ID {
		t.Fatal("empty keys should be independent")
	}
}

func TestInputValidationAndMissingIDs(t *testing.T) {
	handler := Handler(block)
	for _, cfg := range []Config{{"", 1, 1}, {t.TempDir(), 0, 1}, {t.TempDir(), 1, 0}, {t.TempDir(), -1, 1}} {
		if q, err := New(context.Background(), cfg, handler); err == nil {
			q.Close()
			t.Fatalf("accepted config %+v", cfg)
		}
	}
	if _, err := New(nil, Config{t.TempDir(), 1, 1}, handler); err == nil {
		t.Fatal("nil context accepted")
	}
	if _, err := New(context.Background(), Config{t.TempDir(), 1, 1}, nil); err == nil {
		t.Fatal("nil handler accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(ctx, Config{t.TempDir(), 1, 1}, handler); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	q := newTestQueue(t, 1, 2, handler)
	if _, err := q.Submit(" ", "", nil); err == nil {
		t.Fatal("empty kind accepted")
	}
	if _, err := q.Submit("test", "", make(chan int)); err == nil {
		t.Fatal("invalid payload accepted")
	}
	if _, ok := q.Get("missing"); ok {
		t.Fatal("missing job found")
	}
	if err := q.Cancel("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := q.Retry("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if len(q.List()) != 0 {
		t.Fatal("invalid submissions admitted")
	}
}
