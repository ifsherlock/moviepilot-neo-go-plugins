package jobqueue

import (
	"fmt"
	"time"
)

// Cancel durably marks queued/running work cancelled before signalling its context.
// Cancelling an already cancelled job succeeds; other terminal states reject it.
// A still-exiting handler keeps its capacity slot and cannot yet be retried.
func (q *Queue) Cancel(id string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.availableLocked(); err != nil {
		return err
	}
	job, ok := q.jobs[id]
	if !ok {
		return ErrNotFound
	}
	if job.State == Cancelled {
		return nil
	}
	if job.State != Queued && job.State != Running {
		return fmt.Errorf("jobqueue: cannot cancel %s job", job.State)
	}
	job.State, job.Error, job.Result = Cancelled, "", nil
	job.UpdatedAt = time.Now().UTC()
	if err := q.commitLocked(job); err != nil {
		return err
	}
	if run := q.active[id]; run != nil {
		run.cancel()
	}
	return nil
}

// Retry requeues the same failed/cancelled job and clears progress/result/error.
// Attempt increments only when a worker next starts it.
func (q *Queue) Retry(id string) (Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.availableLocked(); err != nil {
		return Job{}, err
	}
	job, ok := q.jobs[id]
	if !ok {
		return Job{}, ErrNotFound
	}
	if (job.State != Failed && job.State != Cancelled) || q.active[id] != nil {
		return Job{}, ErrNotRetryable
	}
	if q.occupiedLocked() >= q.cfg.Capacity {
		return Job{}, ErrQueueFull
	}
	job.State, job.Progress, job.Result, job.Error = Queued, Progress{}, nil, ""
	job.UpdatedAt = time.Now().UTC()
	if err := q.commitLocked(job); err != nil {
		return Job{}, err
	}
	return clone(job), nil
}

// Close stops admission, cancels handlers and waits for every worker to return.
// Uncancelled work is durably requeued. It is safe to call Close concurrently
// and repeatedly, but never from a Handler. Any persistence failure is returned.
func (q *Queue) Close() error {
	q.mu.Lock()
	q.closed = true
	q.cancel()
	q.changed.Broadcast()
	q.mu.Unlock()
	<-q.done
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.failure
}

func (q *Queue) lifecycle() {
	<-q.ctx.Done()
	q.mu.Lock()
	q.closed = true
	q.changed.Broadcast()
	q.mu.Unlock()
	q.workers.Wait()
	close(q.done)
}
