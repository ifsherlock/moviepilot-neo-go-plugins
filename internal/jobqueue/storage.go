package jobqueue

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type diskStore struct{ dir string }

func openStore(dataDir string) (*diskStore, map[string]Job, error) {
	store := &diskStore{dir: filepath.Join(dataDir, "jobqueue")}
	if err := os.MkdirAll(store.dir, 0700); err != nil {
		return nil, nil, fmt.Errorf("jobqueue: create private directory: %w", err)
	}
	entries, err := os.ReadDir(store.dir)
	if err != nil {
		return nil, nil, fmt.Errorf("jobqueue: read directory: %w", err)
	}
	jobs := make(map[string]Job)
	keys := make(map[string]bool)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if !entry.Type().IsRegular() {
			return nil, nil, fmt.Errorf("jobqueue: non-regular job file %s", entry.Name())
		}
		data, err := os.ReadFile(filepath.Join(store.dir, entry.Name()))
		if err != nil {
			return nil, nil, fmt.Errorf("jobqueue: read %s: %w", entry.Name(), err)
		}
		var job Job
		if err := json.Unmarshal(data, &job); err != nil {
			return nil, nil, fmt.Errorf("jobqueue: decode %s: %w", entry.Name(), err)
		}
		if err := validateStored(job, entry.Name()); err != nil {
			return nil, nil, err
		}
		if job.Key != "" && keys[job.Key] {
			return nil, nil, fmt.Errorf("jobqueue: duplicate persisted key in %s", entry.Name())
		}
		keys[job.Key] = true
		jobs[job.ID] = job
	}
	return store, jobs, nil
}

func validateStored(job Job, filename string) error {
	id, err := hex.DecodeString(job.ID)
	if err != nil || len(id) != 16 || filename != job.ID+".json" {
		return fmt.Errorf("jobqueue: invalid persisted ID in %s", filename)
	}
	switch job.State {
	case Queued, Running, Completed, Failed, Cancelled:
	default:
		return fmt.Errorf("jobqueue: invalid persisted state in %s", filename)
	}
	if strings.TrimSpace(job.Kind) == "" || job.Attempt < 0 ||
		job.CreatedAt.IsZero() || job.UpdatedAt.Before(job.CreatedAt) ||
		job.Progress.Percent < 0 || job.Progress.Percent > 100 || !json.Valid(job.Payload) ||
		(len(job.Result) != 0 && !json.Valid(job.Result)) {
		return fmt.Errorf("jobqueue: invalid persisted job in %s", filename)
	}
	return nil
}

func (s *diskStore) save(job Job) (bool, error) {
	data, err := json.Marshal(job)
	if err != nil {
		return false, fmt.Errorf("jobqueue: encode %s: %w", job.ID, err)
	}
	committed, err := atomicWrite(s.dir, job.ID+".json", data)
	if err != nil {
		return committed, fmt.Errorf("jobqueue: persist %s: %w", job.ID, err)
	}
	return committed, nil
}

// The rename is the commit point. If the subsequent directory sync fails, the
// caller still publishes the renamed record, then stops the queue with an error.
func atomicWrite(dir, name string, data []byte) (committed bool, err error) {
	file, err := os.CreateTemp(dir, ".jobqueue-*.tmp")
	if err != nil {
		return false, err
	}
	temp := file.Name()
	defer func() {
		if !committed {
			if cleanupErr := os.Remove(temp); cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("remove temporary file: %w", cleanupErr))
			}
		}
	}()
	n, writeErr := file.Write(data)
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return false, err
	}
	if err := os.Rename(temp, filepath.Join(dir, name)); err != nil {
		return false, err
	}
	return true, syncDirectory(dir)
}
