package jobqueue

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func newTestQueue(t *testing.T, workers, capacity int, handler Handler) *Queue {
	t.Helper()
	q, err := New(context.Background(), Config{t.TempDir(), workers, capacity}, handler)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q.Close(); err != nil {
			t.Error(err)
		}
	})
	return q
}

func submit(t *testing.T, q *Queue, key string) Job {
	t.Helper()
	job, err := q.Submit("test", key, map[string]int{"value": 1})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func waitJob(t *testing.T, q *Queue, id, state string) Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, ok := q.Get(id)
		if ok && job.State == state {
			return job
		}
		time.Sleep(time.Millisecond)
	}
	job, _ := q.Get(id)
	t.Fatalf("job %s: want %s, got %+v", id, state, job)
	return Job{}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for handler")
	}
	var zero T
	return zero
}

func block(ctx context.Context, _ Job, _ Reporter) (json.RawMessage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
