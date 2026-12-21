package hyrule

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/state"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

type SearchRequest struct {
	Query     string         `json:"query"`
	Media     contract.Media `json:"media"`
	Providers []string       `json:"providers"`
	Languages []string       `json:"languages"`
}
type SearchResult struct {
	Candidates []online.Candidate `json:"candidates"`
	Errors     map[string]string  `json:"errors"`
}

func newOnline(cfg Config, dataDir string) (*online.Client, error) {
	raw, err := json.Marshal(cfg.Providers)
	if err != nil {
		return nil, err
	}
	var opts online.Config
	if err := json.Unmarshal(raw, &opts); err != nil {
		return nil, err
	}
	if dataDir != "" {
		opts.SessionFile = filepath.Join(dataDir, "online-sessions.json")
	}
	return online.New(opts)
}
func (s *Service) onlineClient() *online.Client { s.mu.RLock(); defer s.mu.RUnlock(); return s.online }

func (s *Service) onlineRoutes() {
	s.mux.HandleFunc("POST /online/search", s.searchOnline)
	s.mux.HandleFunc("POST /online/subhd/verify", s.verifySubHD)
	s.mux.HandleFunc("POST /online/subhd/renew", s.verifySubHD)
	s.mux.HandleFunc("POST /online/apply", s.applyOnline)
	s.mux.HandleFunc("GET /online/challenges/{id}", s.getOnlineChallenge)
	s.mux.HandleFunc("POST /online/challenges/{id}/resume", s.resumeOnlineChallenge)
	s.mux.HandleFunc("POST /online/challenges/{id}/cancel", s.cancelOnlineChallenge)
}

func (s *Service) search(ctx context.Context, req SearchRequest) (SearchResult, error) {
	if req.Query == "" {
		req.Query = req.Media.Title
	}
	if req.Query == "" && req.Media.TMDBID == 0 {
		return SearchResult{}, fmt.Errorf("请输入片名或选择已识别的媒体")
	}
	if len(req.Providers) == 0 {
		for _, name := range []string{online.SubHD, online.ASSRT, online.OpenSubtitles, online.SubtitleCat, online.SubDL} {
			if fields := s.config().Providers[name]; fields != nil && fields["enabled"] == true {
				req.Providers = append(req.Providers, name)
			}
		}
	}
	if len(req.Providers) == 0 {
		return SearchResult{}, fmt.Errorf("请在设置中启用至少一个字幕源")
	}
	if len(req.Providers) > 5 {
		return SearchResult{}, fmt.Errorf("字幕源最多5个")
	}
	q := online.Query{Keyword: req.Query, MediaType: req.Media.Type, Season: req.Media.Season, Episode: req.Media.Episode, Languages: req.Languages}
	if q.MediaType == "电影" {
		q.MediaType = "movie"
	}
	if q.MediaType == "电视剧" {
		q.MediaType = "tv"
	}
	if req.Media.TMDBID > 0 {
		q.TMDBID = strconv.Itoa(req.Media.TMDBID)
	}
	result := SearchResult{Candidates: make([]online.Candidate, 0), Errors: make(map[string]string)}
	s.mu.RLock()
	client, lifetime, closed := s.online, s.onlineCtx, s.onlineClosed
	s.mu.RUnlock()
	if closed {
		return result, errOnlineChanged
	}
	ctx, cancel := onlineLifetime(ctx, lifetime)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range req.Providers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, err := client.Search(ctx, name, q)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				result.Errors[name] = err.Error()
				return
			}
			result.Candidates = append(result.Candidates, items...)
		}()
	}
	wg.Wait()
	if len(result.Errors) == len(req.Providers) {
		b, _ := json.Marshal(result.Errors)
		return result, fmt.Errorf("字幕源搜索失败: %s", b)
	}
	s.mu.Lock()
	if s.online != client || s.onlineClosed {
		s.mu.Unlock()
		return result, errOnlineChanged
	}
	for _, c := range result.Candidates {
		s.candidates[c.Provider+":"+c.ID] = c
	}
	s.mu.Unlock()
	return result, nil
}

func (s *Service) searchOnline(w http.ResponseWriter, r *http.Request) {
	var req SearchRequest
	if err := httpapi.Decode(w, r, &req, 1<<20); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	result, err := s.search(r.Context(), req)
	if err != nil {
		httpapi.Error(w, 502, err)
		return
	}
	httpapi.OK(w, result)
}

func subtitleCandidateName(base, name string) bool {
	return len(name) > len(base)+1 && name[:len(base)+1] == base+"." && subtitle.SupportedExtension(name)
}
func detectNameLanguage(name string) bool { return subtitle.DetectLanguage(name, nil).Chinese }

func (s *Service) downloadAssets(ctx context.Context, candidate online.Candidate) ([]subtitle.Asset, error) {
	result, err := s.downloadBound(ctx, candidate)
	if err != nil {
		return nil, err
	}
	return prepareFiles(ctx, result.Filename, result.Content, subtitle.Options{Simplify: s.config().Simplify})
}

func combineErrors(errs []error) error { return errors.Join(errs...) }

func onlineLifetime(parent, lifetime context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(lifetime, cancel)
	return ctx, func() { stop(); cancel() }
}

func (s *Service) downloadBound(ctx context.Context, candidate online.Candidate) (online.DownloadResult, error) {
	if run, ok := ctx.Value(onlineRunKey{}).(onlineRun); ok {
		if run.request.ChallengeID == "" {
			return run.client.Download(ctx, candidate)
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		b, err := s.challengeLocked(run.request.ChallengeID)
		if err != nil {
			return online.DownloadResult{}, err
		}
		if b.request != run.request.OnlineRequest || candidate != b.request.Candidate || run.client != b.client {
			return online.DownloadResult{}, fmt.Errorf("验证下载与原请求目标不一致")
		}
		if b.cancelled {
			return online.DownloadResult{}, online.ErrChallengeCancelled
		}
		if !b.cached {
			return online.DownloadResult{}, fmt.Errorf("验证下载缓存不可用，请重新下载")
		}
		var result online.DownloadResult
		found, err := state.Read(s.challengeCachePath(run.request.ChallengeID), &result)
		if err != nil {
			return online.DownloadResult{}, err
		}
		if !found {
			return online.DownloadResult{}, online.ErrChallengeExpired
		}
		if result.Candidate != candidate {
			return online.DownloadResult{}, fmt.Errorf("验证缓存候选与请求不一致")
		}
		return result, nil
	}
	s.mu.RLock()
	client, lifetime, closed := s.online, s.onlineCtx, s.onlineClosed
	s.mu.RUnlock()
	if closed {
		return online.DownloadResult{}, errOnlineChanged
	}
	ctx, cancel := onlineLifetime(ctx, lifetime)
	defer cancel()
	return client.Download(ctx, candidate)
}

func (s *Service) challengeCachePath(id string) string {
	return filepath.Join(s.dir, "online-challenges", id+".json")
}

func (s *Service) removeChallengeCache(id string) error {
	err := os.Remove(s.challengeCachePath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Challenge sessions are ephemeral; cached files from a previous process have
// no live target binding and must never be consumed by a new request.
func (s *Service) cleanChallengeCache() error {
	dir := filepath.Join(s.dir, "online-challenges")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		name := entry.Name()
		id, decodeErr := hex.DecodeString(strings.TrimSuffix(name, ".json"))
		valid := strings.HasSuffix(name, ".json") && decodeErr == nil && len(id) == 16
		if !entry.Type().IsRegular() || (!valid && !strings.HasPrefix(name, ".state-")) {
			return fmt.Errorf("验证缓存目录包含未知文件: %s", name)
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) makeChallengeRoomLocked() error {
	if len(s.challenges) < 64 {
		return nil
	}
	for id, b := range s.challenges {
		if b.busy {
			continue
		}
		if b.continuationID != "" {
			job, _ := s.queue.Get(b.continuationID)
			if job.State == "queued" || job.State == "running" {
				continue
			}
		}
		view, found := b.client.Challenge(id)
		if b.client == s.online && found && (view.State == online.ChallengeWaiting || view.State == online.ChallengeResuming) {
			continue
		}
		if err := s.removeChallengeCache(id); err != nil {
			return err
		}
		delete(s.challenges, id)
		return nil
	}
	return online.ErrChallengeCapacity
}
