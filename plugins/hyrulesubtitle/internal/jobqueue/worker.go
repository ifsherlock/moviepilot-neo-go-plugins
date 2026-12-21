package jobqueue

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

type execution struct {
	ctx    context.Context
	cancel context.CancelFunc
}

func (q *Queue) worker() {
	defer q.workers.Done()
	for {
		job, run, ok := q.take()
		if !ok {
			return
		}
		result, err := q.handler(run.ctx, clone(job), func(p Progress) error {
			return q.report(job.ID, run, p)
		})
		q.finish(job.ID, result, err)
		run.cancel()
	}
}

func (q *Queue) take() (Job, *execution, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for {
		if q.availableLocked() != nil {
			return Job{}, nil, false
		}
		var next Job
		for _, job := range q.jobs {
			if job.State == Queued && (next.ID == "" || before(job, next)) {
				next = job
			}
		}
		if next.ID == "" {
			q.changed.Wait()
			continue
		}
		next.State = Running
		next.Attempt++
		next.UpdatedAt = time.Now().UTC()
		if err := q.commitLocked(next); err != nil {
			return Job{}, nil, false
		}
		ctx, cancel := context.WithCancel(q.ctx)
		run := &execution{ctx: ctx, cancel: cancel}
		q.active[next.ID] = run
		return next, run, true
	}
}

func (q *Queue) report(id string, run *execution, p Progress) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.availableLocked(); err != nil {
		return err
	}
	if q.active[id] != run {
		return fmt.Errorf("jobqueue: reporter expired")
	}
	if err := run.ctx.Err(); err != nil {
		return err
	}
	if p.Percent < 0 || p.Percent > 100 {
		return fmt.Errorf("jobqueue: percent must be between 0 and 100")
	}
	job := q.jobs[id]
	job.Progress, job.UpdatedAt = p, time.Now().UTC()
	return q.commitLocked(job)
}

func (q *Queue) finish(id string, result json.RawMessage, handlerErr error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.active, id)
	q.changed.Broadcast()
	job := q.jobs[id]
	if q.failure != nil || job.State == Cancelled {
		return
	}
	switch {
	case q.ctx.Err() != nil:
		job.State, job.Progress, job.Result, job.Error = Queued, Progress{}, nil, ""
	case handlerErr != nil:
		job.State, job.Error, job.Result = Failed, handlerErr.Error(), nil
	case len(result) != 0 && !json.Valid(result):
		job.State, job.Error, job.Result = Failed, "jobqueue: handler returned invalid JSON", nil
	default:
		job.State, job.Error, job.Result = Completed, "", append(json.RawMessage(nil), result...)
		job.Progress.Percent = 100
	}
	job.UpdatedAt = time.Now().UTC()
	// The synchronous API has no completion error channel. commitLocked stops the
	// queue on failure; Close and all subsequent mutations return the actual error.
	if err := q.commitLocked(job); err != nil {
		return
	}
}
