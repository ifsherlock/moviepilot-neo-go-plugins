package online

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func pendingChallenge(t *testing.T, c *Client) Challenge {
	t.Helper()
	item := Candidate{Provider: SubHD, ID: "id"}
	view, err := c.addChallenge(subhdStep{item: item, pageURL: c.cfg.SubHD.BaseURL + "/a/id"}, verificationPending{kind: "browser", pageURL: c.cfg.SubHD.BaseURL + "/a/id"})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestChallengeCancellationSignalsInFlightHTTP(t *testing.T) {
	entered := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) { entered <- struct{}{}; <-r.Context().Done() })
	client, _ := mockClient(t, mux, nil)
	view := pendingChallenge(t, client)
	result := make(chan error, 1)
	go func() { _, err := client.Resume(context.Background(), view.ID, Verification{}); result <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	if _, err := client.Resume(context.Background(), view.ID, Verification{}); !errors.Is(err, ErrChallengeState) {
		t.Fatalf("parallel resume: %v", err)
	}
	if err := client.CancelChallenge(view.ID); err != nil {
		t.Fatal(err)
	}
	if err := client.CancelChallenge(view.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, ErrChallengeCancelled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP not cancelled")
	}
	state, _ := client.Challenge(view.ID)
	if state.State != ChallengeCancelled {
		t.Fatal(state)
	}
	if _, err := client.Resume(context.Background(), view.ID, Verification{}); !errors.Is(err, ErrChallengeCancelled) {
		t.Fatal(err)
	}
}

func TestChallengeExpiryCapacityAndMissingIDs(t *testing.T) {
	client, _ := mockClient(t, http.NewServeMux(), nil)
	if _, ok := client.Challenge("missing"); ok {
		t.Fatal("unknown challenge found")
	}
	if err := client.CancelChallenge("missing"); !errors.Is(err, ErrChallengeNotFound) {
		t.Fatal(err)
	}
	if _, err := client.Resume(context.Background(), "missing", Verification{}); !errors.Is(err, ErrChallengeNotFound) {
		t.Fatal(err)
	}
	var first Challenge
	for i := 0; i < 64; i++ {
		view := pendingChallenge(t, client)
		if i == 0 {
			first = view
		}
	}
	if _, err := client.addChallenge(subhdStep{}, verificationPending{}); !errors.Is(err, ErrChallengeCapacity) {
		t.Fatal(err)
	}
	// Expiry is deterministic: adjust the recorded deadline instead of sleeping.
	client.mu.Lock()
	client.challenges[first.ID].view.ExpiresAt = time.Now().Add(-time.Second)
	client.mu.Unlock()
	expired, ok := client.Challenge(first.ID)
	if !ok || expired.State != ChallengeExpired {
		t.Fatalf("expiry: %+v", expired)
	}
	if _, err := client.Resume(context.Background(), first.ID, Verification{}); !errors.Is(err, ErrChallengeExpired) {
		t.Fatal(err)
	}
	if err := client.CancelChallenge(first.ID); !errors.Is(err, ErrChallengeExpired) {
		t.Fatal(err)
	}
	pendingChallenge(t, client)
	if _, ok := client.Challenge(first.ID); ok {
		t.Fatal("terminal challenge was not evicted at capacity")
	}
}

func TestResumeCallerCancellation(t *testing.T) {
	entered := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) { entered <- struct{}{}; <-r.Context().Done() })
	client, _ := mockClient(t, mux, nil)
	view := pendingChallenge(t, client)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := client.Resume(ctx, view.ID, Verification{}); result <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("request not started")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("resume ignored context")
	}
	state, _ := client.Challenge(view.ID)
	if state.State != ChallengeCancelled {
		t.Fatal(state)
	}
}
