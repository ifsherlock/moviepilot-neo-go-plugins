package hyrule

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
)

func TestOnlineChallengeHTTPCancelWaiting(t *testing.T) {
	site := newChallengeSite(t, "captcha")
	s, bridge, _ := newChallengeService(t, site)
	job, waiting := startChallengeJob(t, s)
	base := "/online/challenges/" + waiting.ChallengeID
	view := decodeChallenge(t, challengeRequest(t, s, "POST", base+"/cancel", nil, 200))
	if view.Status != "cancelled" {
		t.Fatalf("cancel: %+v", view)
	}
	challengeRequest(t, s, "POST", base+"/cancel", nil, 200)
	view = decodeChallenge(t, challengeRequest(t, s, "GET", base, nil, 200))
	if view.Status != "cancelled" {
		t.Fatalf("cancel snapshot: %+v", view)
	}
	challengeRequest(t, s, "POST", base+"/resume", map[string]string{"captcha_code": "valid-code"}, 409)
	challengeRequest(t, s, "POST", "/jobs/"+job.ID+"/retry", nil, 409)
	bridge.mu.Lock()
	writes := bridge.writes
	bridge.mu.Unlock()
	if writes != 0 || site.files.Load() != 0 {
		t.Fatal("cancelled wait produced a download/write")
	}
	challengeRequest(t, s, "GET", "/online/challenges/missing", nil, 404)
}

func TestOnlineChallengeTargetCannotChange(t *testing.T) {
	site := newChallengeSite(t, "captcha")
	s, bridge, _ := newChallengeService(t, site)
	_, waiting := startChallengeJob(t, s)
	base := "/online/challenges/" + waiting.ChallengeID
	challengeRequest(t, s, "POST", base+"/resume", map[string]any{"captcha_code": "valid-code", "media": map[string]string{"path": "/media/Other.mkv"}}, 400)
	view := decodeChallenge(t, challengeRequest(t, s, "POST", base+"/resume", map[string]string{"captcha_code": "valid-code"}, 202))
	waitChallengeJob(t, s, view.ContinuationJobID, jobqueue.Completed)
	s.mu.RLock()
	forged := s.challenges[waiting.ChallengeID].request
	s.mu.RUnlock()
	forged.Media.Path = "/media/Other.mkv"
	job, err := s.queue.Submit("online", "", boundOnlineRequest{OnlineRequest: forged, ChallengeID: waiting.ChallengeID})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitChallengeJob(t, s, job.ID, jobqueue.Failed)
	if !strings.Contains(failed.Error, "目标不一致") {
		t.Fatalf("target check: %+v", failed)
	}
	bridge.mu.Lock()
	writes := bridge.writes
	bridge.mu.Unlock()
	if writes != 1 || site.files.Load() != 1 {
		t.Fatal("a different target reused the verified file")
	}
}

func TestOnlineChallengeConfigLifecycle(t *testing.T) {
	site := newChallengeSite(t, "captcha")
	s, _, cfg := newChallengeService(t, site)
	_, waiting := startChallengeJob(t, s)
	base := "/online/challenges/" + waiting.ChallengeID
	originalClient := s.onlineClient()
	cfg["simplify"] = true
	challengeRequest(t, s, "POST", "/config", cfg, 200)
	if s.onlineClient() != originalClient {
		t.Fatal("unrelated settings destroyed the verification client")
	}
	challengeRequest(t, s, "GET", base, nil, 200)
	other := newChallengeSite(t, "captcha")
	cfg["providers"].(map[string]any)["subhd"].(map[string]any)["base_url"] = other.server.URL
	challengeRequest(t, s, "POST", "/config", cfg, 200)
	if s.onlineClient() == originalClient {
		t.Fatal("source configuration did not replace the client")
	}
	challengeRequest(t, s, "GET", base, nil, 410)
	challengeRequest(t, s, "POST", base+"/resume", map[string]string{"captcha_code": "valid-code"}, 410)
	if site.files.Load() != 0 || other.files.Load() != 0 {
		t.Fatal("invalidated session downloaded a file")
	}
}

func TestOnlineChallengeHTTPCancelInFlight(t *testing.T) {
	site := newChallengeSite(t, "blocked")
	s, bridge, _ := newChallengeService(t, site)
	_, waiting := startChallengeJob(t, s)
	base := "/online/challenges/" + waiting.ChallengeID
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.ServeHTTP(w, httptest.NewRequest("POST", base+"/resume", bytes.NewBufferString(`{"captcha_code":"valid-code"}`)))
		close(done)
	}()
	select {
	case <-site.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("resume did not start file request")
	}
	view := decodeChallenge(t, challengeRequest(t, s, "GET", base, nil, 200))
	if view.Status != "resuming" {
		t.Fatalf("in-flight view: %+v", view)
	}
	challengeRequest(t, s, "POST", base+"/resume", map[string]any{}, 409)
	challengeRequest(t, s, "POST", base+"/cancel", nil, 200)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP resume ignored cancellation")
	}
	if w.Code != http.StatusConflict {
		t.Fatalf("cancelled resume: %d %s", w.Code, w.Body.String())
	}
	view = decodeChallenge(t, challengeRequest(t, s, "GET", base, nil, 200))
	if view.Status != "cancelled" || view.ContinuationJobID != "" {
		t.Fatalf("late continuation published: %+v", view)
	}
	bridge.mu.Lock()
	writes := bridge.writes
	bridge.mu.Unlock()
	if writes != 0 {
		t.Fatal("cancelled resume wrote a subtitle")
	}
}

func TestOnlineChallengeContinuationAfterRestartFailsExplicitly(t *testing.T) {
	site := newChallengeSite(t, "captcha")
	s, _, _ := newChallengeService(t, site)
	_, waiting := startChallengeJob(t, s)
	s.mu.RLock()
	req := s.challenges[waiting.ChallengeID].request
	s.mu.RUnlock()
	// A durable continuation must not turn a lost ephemeral session into a new download.
	s.mu.Lock()
	delete(s.challenges, waiting.ChallengeID)
	s.mu.Unlock()
	job, err := s.queue.Submit("online", "", boundOnlineRequest{OnlineRequest: req, ChallengeID: waiting.ChallengeID})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitChallengeJob(t, s, job.ID, jobqueue.Failed)
	if !strings.Contains(failed.Error, "challenge not found") || site.posts.Load() != 1 || site.files.Load() != 0 {
		t.Fatalf("lost session restarted download: %+v", failed)
	}
	if err := s.Configure(context.Background(), map[string]any{"auto_refresh": false}); err != nil {
		t.Fatal(err)
	}
}

func TestOnlineChallengeCacheFailureCanRetryWithoutProvider(t *testing.T) {
	site := newChallengeSite(t, "captcha")
	s, _, _ := newChallengeService(t, site)
	_, waiting := startChallengeJob(t, s)
	cache := s.challengeCachePath(waiting.ChallengeID)
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	base := "/online/challenges/" + waiting.ChallengeID
	body := map[string]string{"captcha_code": "valid-code"}
	challengeRequest(t, s, "POST", base+"/resume", body, 500)
	posts := site.posts.Load()
	if site.files.Load() != 1 {
		t.Fatal("source download did not finish before cache failure")
	}
	if err := os.Remove(cache); err != nil {
		t.Fatal(err)
	}
	view := decodeChallenge(t, challengeRequest(t, s, "POST", base+"/resume", body, 202))
	waitChallengeJob(t, s, view.ContinuationJobID, jobqueue.Completed)
	if site.posts.Load() != posts || site.files.Load() != 1 {
		t.Fatal("cache retry re-entered the source")
	}
}

func TestOnlineChallengeForeignCookieRejectedWithoutEcho(t *testing.T) {
	site := newChallengeSite(t, "browser")
	s, _, _ := newChallengeService(t, site)
	_, waiting := startChallengeJob(t, s)
	base := "/online/challenges/" + waiting.ChallengeID
	body := map[string]any{"cookies": []any{map[string]string{"name": "verified-session", "value": "test-session-secret", "domain": "foreign.invalid"}}}
	challengeRequest(t, s, "POST", base+"/resume", body, 400)
	view := decodeChallenge(t, challengeRequest(t, s, "GET", base, nil, 200))
	if view.Status != "waiting_verification" || site.files.Load() != 0 {
		t.Fatalf("bad cookie changed session: %+v", view)
	}
}

func TestOnlineChallengeClosePreservesInterruptedQueueWork(t *testing.T) {
	site := newChallengeSite(t, "direct-blocked")
	s, _, _ := newChallengeService(t, site)
	req := OnlineRequest{Candidate: online.Candidate{Provider: online.SubHD, ID: "id"}, Media: contract.Media{Storage: "local", Path: "/media/Film.mkv"}}
	job, err := s.queue.Submit("online", "", req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-site.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("queued download did not start")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	job, found := s.queue.Get(job.ID)
	if !found || job.State != jobqueue.Queued {
		t.Fatalf("shutdown lost interrupted work: %+v", job)
	}
}
