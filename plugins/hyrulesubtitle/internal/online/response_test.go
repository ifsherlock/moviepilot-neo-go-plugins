package online

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDownloadSessionDoesNotCrossOrigins(t *testing.T) {
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("source session leaked across origins")
		}
		fileReply(t, w)
	}))
	defer foreign.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sub/detail", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "private-session", Value: "plugin-account", Path: "/"})
		jsonReply(t, w, `{"status":0,"subs":[{"id":42,"filename":"test.srt","url":"`+foreign.URL+`/file"}]}`)
	})
	client, _ := mockClient(t, mux, nil)
	assertDownload(t, client, Candidate{Provider: ASSRT, ID: "42"})
}

type failingBody struct{ readErr, closeErr error }

func (b failingBody) Read([]byte) (int, error) { return 0, b.readErr }
func (b failingBody) Close() error             { return b.closeErr }

func TestResponseReadAndCloseErrorsArePreserved(t *testing.T) {
	readErr := errors.New("read failed")
	closeErr := errors.New("close failed")
	client, err := New(Config{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: failingBody{readErr, closeErr}, Request: r}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Download(context.Background(), Candidate{Provider: SubDL, ID: "id", DownloadURL: "https://dl.subdl.com/file.srt"})
	if !errors.Is(err, readErr) || !errors.Is(err, closeErr) || !errors.Is(err, ErrHTTP) {
		t.Fatal(err)
	}
}

type endlessBody struct {
	read   int
	closed bool
}

func (b *endlessBody) Read(data []byte) (int, error) {
	for i := range data {
		data[i] = 'x'
	}
	b.read += len(data)
	return len(data), nil
}
func (b *endlessBody) Close() error { b.closed = true; return nil }

func TestUnboundedChunkedDownloadStopsAtLimit(t *testing.T) {
	body := &endlessBody{}
	client, err := New(Config{MaxDownloadBytes: 100, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: body, Request: r, ContentLength: -1}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Download(context.Background(), Candidate{Provider: SubDL, ID: "id", DownloadURL: "https://dl.subdl.com/file.srt"})
	if !errors.Is(err, ErrTooLarge) || body.read != 101 || !body.closed {
		t.Fatalf("limit enforcement: read=%d closed=%v err=%v", body.read, body.closed, err)
	}
}

func TestSubHDDownloadEnvelopeVariants(t *testing.T) {
	for _, envelope := range []string{
		`{"success":true,"data":[{"url":"/file.srt"}]}`,
		`{"success":true,"data":"{\"url\":\"/file.srt\"}"}`,
		`{"success":true,"url":"file.srt"}`,
		`{"success":true,"data":"<a href='/file.srt'>Download</a>"}`,
	} {
		t.Run(envelope, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) { htmlReply(t, w, `<a href='/down/sid'>Download</a>`) })
			mux.HandleFunc("/down/sid", func(w http.ResponseWriter, r *http.Request) {
				htmlReply(t, w, `<button class='download-submit'>Download</button>`)
			})
			mux.HandleFunc("/api/sub/down", func(w http.ResponseWriter, r *http.Request) { jsonReply(t, w, envelope) })
			mux.HandleFunc("/file.srt", func(w http.ResponseWriter, r *http.Request) { fileReply(t, w) })
			client, server := mockClient(t, mux, nil)
			assertDownload(t, client, Candidate{Provider: SubHD, ID: "id", PageURL: server.URL + "/a/id"})
		})
	}
}

func TestChallengeExpiryCancelsActiveRequest(t *testing.T) {
	entered := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) { entered <- struct{}{}; <-r.Context().Done() })
	client, _ := mockClient(t, mux, func(cfg *Config) { cfg.ChallengeTTL = 200 * time.Millisecond })
	view := pendingChallenge(t, client)
	result := make(chan error, 1)
	go func() { _, err := client.Resume(context.Background(), view.ID, Verification{}); result <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("request not started")
	}
	select {
	case err := <-result:
		if !errors.Is(err, ErrChallengeExpired) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("expired request was not cancelled")
	}
	state, _ := client.Challenge(view.ID)
	if state.State != ChallengeExpired {
		t.Fatal(state)
	}
}

func TestOpenSubtitlesBadTokenIsInvalidatedWithoutHiddenRetry(t *testing.T) {
	mux := http.NewServeMux()
	logins, posts := 0, 0
	mux.HandleFunc("/os/login", func(w http.ResponseWriter, r *http.Request) { logins++; jsonReply(t, w, `{"token":"session-token"}`) })
	mux.HandleFunc("/os/download", func(w http.ResponseWriter, r *http.Request) {
		posts++
		w.WriteHeader(401)
		jsonReply(t, w, `{"message":"bad token"}`)
	})
	client, _ := mockClient(t, mux, nil)
	for i := 0; i < 2; i++ {
		_, err := client.Download(context.Background(), Candidate{Provider: OpenSubtitles, ID: "1"})
		if !errors.Is(err, ErrAuthentication) {
			t.Fatal(err)
		}
	}
	if logins != 2 || posts != 2 {
		t.Fatalf("token invalidation/retry: logins=%d downloads=%d", logins, posts)
	}
}

func TestStaticHTMLHandlesOptionalCellsAndRejectsMalformedInput(t *testing.T) {
	// The scanner reads real static HTML and rejects changed layouts explicitly.
	root, err := parseHTML(`<!doctype html><table class=sub-table><tr><td><a href='/subs/1/a.html'>A &amp; B</a><td>100<tr><td><a href='/subs/1/b.html'>B</a></table>`)
	if err != nil {
		t.Fatal(err)
	}
	rows := root.find("tr")
	if len(rows) != 2 || len(rows[0].find("td")) != 2 || rows[0].find("a")[0].content() != "A & B" {
		t.Fatal("optional closing tags were not parsed")
	}
	for _, body := range []string{"<html", strings.Repeat("<div>", 130), "<a href='unfinished>"} {
		if _, err := parseHTML(body); !errors.Is(err, ErrProtocol) {
			t.Fatalf("invalid HTML accepted: %q", body)
		}
	}
}
