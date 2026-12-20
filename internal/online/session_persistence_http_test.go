package online

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type sessionResponseBody struct {
	read, closed bool
}

func (b *sessionResponseBody) Read([]byte) (int, error) { b.read = true; return 0, io.EOF }
func (b *sessionResponseBody) Close() error             { b.closed = true; return nil }

func TestSessionPersistenceClientRequestAndRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	expiry := time.Now().UTC().Truncate(time.Second).Add(30 * 24 * time.Hour)
	calls := 0
	cfg := Config{SessionFile: file, SubHD: SubHDConfig{BaseURL: sessionTestOrigin}}
	cfg.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 && r.Header.Get("Cookie") != "" {
			t.Error("first client imported a cookie")
		}
		if calls == 2 {
			cookie, err := r.Cookie("wechat-session")
			if err != nil || cookie.Value != "synthetic" {
				t.Error("restarted client failed to send persisted session")
			}
		}
		h := make(http.Header)
		if calls == 1 {
			cookie := &http.Cookie{Name: "wechat-session", Value: "synthetic", Path: "/api", Expires: expiry, Secure: true, HttpOnly: true}
			h.Add("Set-Cookie", cookie.String())
		}
		return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader("ok")), Request: r}, nil
	})}
	data, err := json.Marshal(cfg)
	if err != nil || strings.Contains(string(data), "SessionFile") || strings.Contains(string(data), "session.json") {
		t.Fatal("private session path was serialized into public config")
	}
	for range 2 {
		client, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.request(context.Background(), SubHD, http.MethodGet, sessionTestOrigin+"/api/wechat-gate/status", sessionTestOrigin, nil, nil, 1024); err != nil {
			t.Fatal(err)
		}
	}
	doc := sessionTestDocument(t, file)
	if len(doc.Cookies) != 1 || !doc.Cookies[0].Expires.Equal(expiry) || !doc.Cookies[0].HTTPOnly || !doc.Cookies[0].Secure {
		t.Fatal("HTTP response lost expiry or cookie attributes")
	}
}

func TestSessionPersistenceRequestSurfacesDiskFailure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	body := &sessionResponseBody{}
	cfg := Config{SessionFile: file, SubHD: SubHDConfig{BaseURL: sessionTestOrigin}, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Set-Cookie": {"auth=synthetic-private-value; Path=/; Secure; HttpOnly"}}, Body: body, Request: r}, nil
	})}}
	client, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	_, err = client.request(context.Background(), SubHD, http.MethodGet, sessionTestOrigin+"/api/status", sessionTestOrigin, nil, nil, 1024)
	var source *Error
	if !errors.As(err, &source) || source.Operation != "persist session" || !errors.Is(err, client.persistSession()) {
		t.Fatalf("request did not expose persistence failure: %v", err)
	}
	if !body.closed || body.read {
		t.Fatal("request consumed or leaked a response after cookie persistence failed")
	}
	if strings.Contains(err.Error(), "synthetic-private-value") || strings.Contains(err.Error(), file) {
		t.Fatal("request error exposed a cookie or private path")
	}
}

func TestSessionPersistenceRedirectFailureRetainsDiskError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	transportErr := errors.New("synthetic transport failure")
	calls := 0
	cfg := Config{SessionFile: file, SubHD: SubHDConfig{BaseURL: sessionTestOrigin}, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > 1 {
			return nil, transportErr
		}
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Set-Cookie": {"auth=synthetic; Path=/"}, "Location": {sessionTestOrigin + "/next"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}}
	client, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	_, err = client.request(context.Background(), SubHD, http.MethodGet, sessionTestOrigin+"/start", sessionTestOrigin, nil, nil, 1024)
	if client.persistSession() == nil || !errors.Is(err, client.persistSession()) || !errors.Is(err, transportErr) {
		t.Fatal("transport failure hid the earlier redirect cookie write failure")
	}
}

func TestSessionPersistenceManualCookieInjection(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "disk-failure"}[fail], func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "session.json")
			client, err := New(Config{SessionFile: file, SubHD: SubHDConfig{BaseURL: sessionTestOrigin}})
			if err != nil {
				t.Fatal(err)
			}
			if fail {
				if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
			}
			err = client.verifyInput(Verification{Cookies: []*http.Cookie{{Name: "verified", Value: "synthetic", Secure: true, HttpOnly: true}}})
			if fail {
				if err == nil || !errors.Is(err, client.persistSession()) {
					t.Fatal("manual cookie injection swallowed a disk error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := sessionTestNames(sessionTestJar(t, file).Cookies(sessionTestURL(t, sessionTestOrigin+"/"))); got["verified"] != "synthetic" {
				t.Fatal("manually injected cookie did not survive restart")
			}
		})
	}
}

func TestSessionPersistenceClientRejectsCorruptFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(file, []byte("{synthetic-private-value"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := New(Config{SessionFile: file, SubHD: SubHDConfig{BaseURL: sessionTestOrigin}})
	if err == nil || strings.Contains(err.Error(), file) || strings.Contains(err.Error(), "synthetic-private-value") {
		t.Fatal("client ignored corrupt session or leaked its contents")
	}
}
