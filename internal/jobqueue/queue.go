package jobqueue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Queue owns a fixed worker pool and one private on-disk job directory.
// Use one Queue per DataDir. See doc.go for shutdown and recovery semantics.
type Queue struct {
	mu      sync.Mutex
	changed *sync.Cond
	jobs    map[string]Job        // Only authoritative job state; no separate pending queue.
	active  map[string]*execution // Execution lifetimes only, never job states.
	store   *diskStore
	cfg     Config
	handler Handler
	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup
	done    chan struct{}
	closed  bool
	failure error
}

// New loads and validates durable jobs, requeues interrupted work, then starts
// Workers goroutines and one lifecycle goroutine. It never starts one per job.
func New(ctx context.Context, cfg Config, handler Handler) (*Queue, error) {
	if ctx == nil || handler == nil {
		return nil, fmt.Errorf("jobqueue: context and handler are required")
	}
	if strings.TrimSpace(cfg.DataDir) == "" || cfg.Workers <= 0 || cfg.Capacity <= 0 {
		return nil, fmt.Errorf("jobqueue: data_dir and positive workers/capacity are required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store, jobs, err := openStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	count := 0
	for _, job := range jobs {
		if job.State == Queued || job.State == Running {
			count++
		}
	}
	if count > cfg.Capacity {
		return nil, fmt.Errorf("%w: recovery requires capacity >= %d", ErrQueueFull, count)
	}
	for id, job := range jobs {
		if job.State != Running {
			continue
		}
		job.State, job.Progress, job.Error = Queued, Progress{}, ""
		job.UpdatedAt = time.Now().UTC()
		if _, err := store.save(job); err != nil {
			return nil, err
		}
		jobs[id] = job
	}
	runCtx, cancel := context.WithCancel(ctx)
	q := &Queue{jobs: jobs, active: make(map[string]*execution), store: store,
		cfg: cfg, handler: handler, ctx: runCtx, cancel: cancel, done: make(chan struct{})}
	q.changed = sync.NewCond(&q.mu)
	q.workers.Add(cfg.Workers)
	for i := 0; i < cfg.Workers; i++ {
		go q.worker()
	}
	go q.lifecycle()
	return q, nil
}

// Submit durably admits a job. A nonempty key is globally idempotent, including
// terminal jobs and across restarts; kind/payload on duplicate submissions are ignored.
// Empty keys opt out of deduplication. Capacity errors do not create jobs.
func (q *Queue) Submit(kind, key string, payload any) (Job, error) {
	q.mu.Lock()
	if err := q.availableLocked(); err != nil {
		q.mu.Unlock()
		return Job{}, err
	}
	if job, ok := q.byKeyLocked(key); ok {
		q.mu.Unlock()
		return clone(job), nil
	}
	q.mu.Unlock()
	if strings.TrimSpace(kind) == "" {
		return Job{}, fmt.Errorf("jobqueue: kind is required")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return Job{}, fmt.Errorf("jobqueue: encode payload: %w", err)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.availableLocked(); err != nil {
		return Job{}, err
	}
	if job, ok := q.byKeyLocked(key); ok {
		return clone(job), nil
	}
	if q.occupiedLocked() >= q.cfg.Capacity {
		return Job{}, ErrQueueFull
	}
	var rawID [16]byte
	if _, err := rand.Read(rawID[:]); err != nil {
		return Job{}, fmt.Errorf("jobqueue: ID: %w", err)
	}
	now := time.Now().UTC()
	job := Job{ID: hex.EncodeToString(rawID[:]), Key: key, Kind: kind, State: Queued,
		Payload: data, CreatedAt: now, UpdatedAt: now}
	if err := q.commitLocked(job); err != nil {
		return Job{}, err
	}
	return clone(job), nil
}

// Get returns an independent snapshot, including after Close.
func (q *Queue) Get(id string) (Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	job, ok := q.jobs[id]
	return clone(job), ok
}

// List returns independent snapshots in creation order, with ID as the tie breaker.
func (q *Queue) List() []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	jobs := make([]Job, 0, len(q.jobs))
	for _, job := range q.jobs {
		jobs = append(jobs, clone(job))
	}
	sort.Slice(jobs, func(i, j int) bool { return before(jobs[i], jobs[j]) })
	return jobs
}

func before(a, b Job) bool {
	if a.CreatedAt.Equal(b.CreatedAt) {
		return a.ID < b.ID
	}
	return a.CreatedAt.Before(b.CreatedAt)
}

func (q *Queue) byKeyLocked(key string) (Job, bool) {
	if key != "" {
		for _, job := range q.jobs {
			if job.Key == key {
				return job, true
			}
		}
	}
	return Job{}, false
}

func (q *Queue) occupiedLocked() int {
	n := len(q.active)
	for _, job := range q.jobs {
		if job.State == Queued {
			n++
		}
	}
	return n
}

func (q *Queue) availableLocked() error {
	if q.failure != nil {
		return q.failure
	}
	if q.closed || q.ctx.Err() != nil {
		return ErrClosed
	}
	return nil
}

func (q *Queue) commitLocked(job Job) error {
	committed, err := q.store.save(job)
	if committed {
		q.jobs[job.ID] = clone(job)
	}
	if err != nil {
		q.failure = err
		q.cancel()
	}
	q.changed.Broadcast()
	return err
}
