package jobqueue

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Job states are persisted as lower-case strings.
const (
	Queued    = "queued"
	Running   = "running"
	Completed = "completed"
	Failed    = "failed"
	Cancelled = "cancelled"
)

var (
	// ErrQueueFull means all admission slots are occupied.
	ErrQueueFull = errors.New("jobqueue: queue full")
	// ErrNotFound means the job ID does not exist.
	ErrNotFound = errors.New("jobqueue: job not found")
	// ErrNotRetryable means the job is not failed/cancelled, or is still exiting.
	ErrNotRetryable = errors.New("jobqueue: job not retryable")
	// ErrClosed means shutdown has started; reads remain available.
	ErrClosed = errors.New("jobqueue: queue closed")
)

// Config requires a plugin-private DataDir and positive Workers and Capacity.
// Capacity bounds queued jobs plus handler invocations that have not returned.
type Config struct {
	DataDir  string `json:"data_dir"`
	Workers  int    `json:"workers"`
	Capacity int    `json:"capacity"`
}

// Progress is a durable progress report. Percent must be between 0 and 100.
type Progress struct {
	Percent int    `json:"percent"`
	Stage   string `json:"stage"`
	Message string `json:"message,omitempty"`
}

// Job is a detached snapshot. Attempt counts handler invocations, starting at 0.
type Job struct {
	ID        string          `json:"id"`
	Key       string          `json:"key"`
	Kind      string          `json:"kind"`
	State     string          `json:"state"`
	Progress  Progress        `json:"progress"`
	Payload   json.RawMessage `json:"payload"`
	Result    json.RawMessage `json:"result"`
	Error     string          `json:"error"`
	Attempt   int             `json:"attempt"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// Reporter persists progress before returning. It expires when its handler exits.
type Reporter func(Progress) error

// Handler runs synchronously in a worker and must return promptly on cancellation.
// Handlers must tolerate replay after process interruption (at-least-once delivery).
type Handler func(context.Context, Job, Reporter) (json.RawMessage, error)

func clone(job Job) Job {
	job.Payload = append(json.RawMessage(nil), job.Payload...)
	job.Result = append(json.RawMessage(nil), job.Result...)
	return job
}
