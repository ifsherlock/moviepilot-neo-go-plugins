package aisubtitle

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

type jobView struct {
	SourcePolicy   string            `json:"source_policy,omitempty"`
	ResolvedSource string            `json:"resolved_source,omitempty"`
	SourceLanguage string            `json:"source_language,omitempty"`
	ReuseJobID     string            `json:"reuse_job_id,omitempty"`
	Model          string            `json:"model,omitempty"`
	ID             string            `json:"id"`
	RequestID      string            `json:"request_id"`
	State          string            `json:"state"`
	Kind           string            `json:"kind"`
	Media          contract.Media    `json:"media"`
	ProfileID      string            `json:"profile_id,omitempty"`
	Progress       jobqueue.Progress `json:"progress"`
	Error          string            `json:"error,omitempty"`
	Attempt        int               `json:"attempt"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	Result         json.RawMessage   `json:"result,omitempty"`
}

func viewJob(j jobqueue.Job, detail bool) jobView {
	var req contract.GenerateRequest
	_ = json.Unmarshal(j.Payload, &req)
	if j.Kind == contract.ActionCompleted {
		var payload callbackPayload
		_ = json.Unmarshal(j.Payload, &payload)
		req.RequestID = payload.Completion.RequestID
		req.Media = payload.Completion.Media
	}
	view := jobView{ID: j.ID, RequestID: req.RequestID, State: j.State, Kind: j.Kind, Media: req.Media, ProfileID: req.ProfileID, Progress: j.Progress, Error: j.Error, Attempt: j.Attempt, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt}
	view.SourcePolicy = req.SourcePolicy
	view.SourceLanguage = req.SourceLanguage
	view.ReuseJobID = req.ReuseJobID
	if len(j.Result) > 0 {
		var summary struct {
			ResolvedSource string `json:"resolved_source"`
			SourceLanguage string `json:"source_language"`
		}
		if json.Unmarshal(j.Result, &summary) == nil {
			view.ResolvedSource = summary.ResolvedSource
			if summary.SourceLanguage != "" {
				view.SourceLanguage = summary.SourceLanguage
			}
		}
	}
	if j.Kind == downloadModelKind {
		var request ModelDownloadRequest
		if json.Unmarshal(j.Payload, &request) == nil {
			view.ProfileID = request.ProfileID
			view.Model = request.Model
		}
	}
	if detail {
		view.Result = j.Result
	}
	return view
}
func (s *Service) queue(name string) (*jobqueue.Queue, error) {
	switch name {
	case "", "generation":
		return s.jobs, nil
	case "callbacks":
		return s.callbacks, nil
	default:
		return nil, fmt.Errorf("queue只能为generation或callbacks")
	}
}
func (s *Service) listJobs(name string, limit int) ([]jobView, error) {
	q, err := s.queue(name)
	if err != nil {
		return nil, err
	}
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 500 {
		return nil, fmt.Errorf("limit必须在1~500之间")
	}
	jobs := q.List()
	out := make([]jobView, 0, min(limit, len(jobs)))
	for i := len(jobs) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, viewJob(jobs[i], false))
	}
	return out, nil
}
func (s *Service) jobsHTTP(w http.ResponseWriter, r *http.Request) {
	if id := r.URL.Query().Get("id"); id != "" {
		r.SetPathValue("id", id)
		s.jobHTTP(w, r)
		return
	}
	limit := 0
	if text := r.URL.Query().Get("limit"); text != "" {
		var err error
		limit, err = strconv.Atoi(text)
		if err != nil {
			httpapi.Error(w, 400, fmt.Errorf("limit必须为整数"))
			return
		}
	}
	jobs, err := s.listJobs(r.URL.Query().Get("queue"), limit)
	if err != nil {
		s.httpError(w, err)
		return
	}
	httpapi.OK(w, jobs)
}
func (s *Service) jobHTTP(w http.ResponseWriter, r *http.Request) {
	q, err := s.queue(r.URL.Query().Get("queue"))
	if err != nil {
		s.httpError(w, err)
		return
	}
	j, ok := q.Get(r.PathValue("id"))
	if !ok {
		s.httpError(w, jobqueue.ErrNotFound)
		return
	}
	httpapi.OK(w, viewJob(j, true))
}
func (s *Service) control(operation, name, id string) (jobView, error) {
	q, err := s.queue(name)
	if err != nil {
		return jobView{}, err
	}
	if id == "" {
		return jobView{}, fmt.Errorf("id必填")
	}
	switch operation {
	case "cancel":
		err = q.Cancel(id)
	case "retry":
		if q == s.jobs && !s.Enabled() {
			job, ok := q.Get(id)
			if !ok {
				return jobView{}, jobqueue.ErrNotFound
			}
			if job.Kind != downloadModelKind {
				return jobView{}, fmt.Errorf("AI字幕插件未启用")
			}
		}
		_, err = q.Retry(id)
	default:
		return jobView{}, fmt.Errorf("仅支持cancel或retry")
	}
	if err != nil {
		return jobView{}, err
	}
	j, ok := q.Get(id)
	if !ok {
		return jobView{}, jobqueue.ErrNotFound
	}
	return viewJob(j, false), nil
}
func (s *Service) controlHTTP(w http.ResponseWriter, r *http.Request) {
	result, err := s.control(r.PathValue("operation"), r.URL.Query().Get("queue"), r.PathValue("id"))
	if err != nil {
		s.httpError(w, err)
		return
	}
	httpapi.OK(w, result)
}
