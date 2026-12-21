package jobqueue

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

type crashJobs struct {
	Running   string `json:"running"`
	Queued    string `json:"queued"`
	Failed    string `json:"failed"`
	Cancelled string `json:"cancelled"`
}

// This helper is executed in a separate OS process and deliberately killed
// without Close. Recovery therefore exercises an actual process interruption.
func TestCrashProcess(t *testing.T) {
	dir := os.Getenv("JOBQUEUE_CRASH_DIR")
	if dir == "" {
		t.Skip("subprocess helper")
	}
	started := make(chan struct{}, 1)
	q, err := New(context.Background(), Config{dir, 1, 4}, func(ctx context.Context, j Job, report Reporter) (json.RawMessage, error) {
		if j.Key == "failed" {
			return nil, errors.New("expected failure")
		}
		if err := report(Progress{Percent: 42, Stage: "interrupted"}); err != nil {
			return nil, err
		}
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	failed := submit(t, q, "failed")
	waitJob(t, q, failed.ID, Failed)
	running := submit(t, q, "running")
	receive(t, started)
	queued := submit(t, q, "queued")
	cancelled := submit(t, q, "cancelled")
	if err := q.Cancel(cancelled.ID); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(crashJobs{running.ID, queued.ID, failed.ID, cancelled.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(os.Stdout, string(data)); err != nil {
		t.Fatal(err)
	}
	for {
		time.Sleep(time.Hour)
	}
}

func TestRecoveryAfterProcessKill(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrashProcess$")
	cmd.Env = append(os.Environ(), "JOBQUEUE_CRASH_DIR="+dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState != nil {
			return
		}
		if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Error(err)
		}
		if err := cmd.Wait(); err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Error(err)
			}
		}
	}()
	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() {
		t.Fatalf("helper did not start: %v %s", scanner.Err(), stderr.String())
	}
	var ids crashJobs
	if err := json.Unmarshal(scanner.Bytes(), &ids); err != nil {
		t.Fatalf("helper: %s (%v)", scanner.Bytes(), err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("helper exited without being killed")
	}
	cancel()
	data, err := os.ReadFile(filepath.Join(dir, "jobqueue", ids.Running+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var interrupted Job
	if err := json.Unmarshal(data, &interrupted); err != nil {
		t.Fatal(err)
	}
	if interrupted.State != Running || interrupted.Attempt != 1 || interrupted.Progress.Percent != 42 {
		t.Fatalf("crash snapshot: %+v", interrupted)
	}
	calls := make(chan Job, 4)
	q, err := New(context.Background(), Config{dir, 2, 4}, func(_ context.Context, j Job, _ Reporter) (json.RawMessage, error) {
		calls <- j
		return json.RawMessage(`{"recovered":true}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q.Close(); err != nil {
			t.Error(err)
		}
	})
	running := waitJob(t, q, ids.Running, Completed)
	queued := waitJob(t, q, ids.Queued, Completed)
	if running.Attempt != 2 || queued.Attempt != 1 {
		t.Fatalf("attempts: running=%d queued=%d", running.Attempt, queued.Attempt)
	}
	for i := 0; i < 2; i++ {
		call := receive(t, calls)
		if call.Progress != (Progress{}) {
			t.Fatalf("old progress replayed: %+v", call)
		}
		if call.ID != ids.Running && call.ID != ids.Queued {
			t.Fatalf("terminal task replayed: %+v", call)
		}
	}
	waitJob(t, q, ids.Failed, Failed)
	waitJob(t, q, ids.Cancelled, Cancelled)
	duplicate, err := q.Submit("other", "running", nil)
	if err != nil || duplicate.ID != ids.Running {
		t.Fatalf("key not recovered: %+v %v", duplicate, err)
	}
	for _, id := range []string{ids.Failed, ids.Cancelled} {
		if _, err := q.Retry(id); err != nil {
			t.Fatal(err)
		}
		waitJob(t, q, id, Completed)
	}
}

func TestCloseThenReopenRunsPreservedJobs(t *testing.T) {
	cfg := Config{t.TempDir(), 1, 2}
	q, err := New(context.Background(), cfg, block)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := q.Close(); err != nil {
			t.Error(err)
		}
	})
	first := submit(t, q, "running")
	waitJob(t, q, first.ID, Running)
	second := submit(t, q, "queued")
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := New(context.Background(), cfg, func(context.Context, Job, Reporter) (json.RawMessage, error) { return nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := next.Close(); err != nil {
			t.Error(err)
		}
	})
	if got := waitJob(t, next, first.ID, Completed); got.Attempt != 2 {
		t.Fatalf("running attempts: %d", got.Attempt)
	}
	if got := waitJob(t, next, second.ID, Completed); got.Attempt != 1 {
		t.Fatalf("queued attempts: %d", got.Attempt)
	}
}
