package online

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestSessionPersistenceDiskFailureIsVisible(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	j := sessionTestJar(t, file)
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	u := sessionTestURL(t, sessionTestOrigin+"/")
	j.SetCookies(u, []*http.Cookie{{Name: "auth", Value: "synthetic-private-value"}})
	client := &Client{http: &http.Client{Jar: j}}
	err := client.persistSession()
	if err == nil || err != j.Err() {
		t.Fatal("CookieJar disk error was swallowed")
	}
	if strings.Contains(err.Error(), "synthetic-private-value") || strings.Contains(err.Error(), file) {
		t.Fatal("disk error exposed session contents or path")
	}
	if len(j.Cookies(u)) != 0 {
		t.Fatal("failed session continued sending cookies")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	j.SetCookies(u, []*http.Cookie{{Name: "auth", Value: "retry"}})
	if client.persistSession() == nil {
		t.Fatal("a later SetCookies hid the earlier disk failure")
	}
}

func TestSessionPersistenceConcurrentClientsMerge(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	jars := []*privateJar{sessionTestJar(t, file), sessionTestJar(t, file)}
	u := sessionTestURL(t, sessionTestOrigin+"/")
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			j := jars[i%len(jars)]
			j.SetCookies(u, []*http.Cookie{{Name: fmt.Sprintf("cookie%d", i), Value: "synthetic", Path: "/"}})
			j.Cookies(u)
		})
	}
	wg.Wait()
	for _, j := range jars {
		if err := j.Err(); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(sessionTestJar(t, file).Cookies(u)); got != 24 {
		t.Fatalf("concurrent config clients lost cookies: got %d, want 24", got)
	}
}

func TestSessionPersistenceRejectsSymlinks(t *testing.T) {
	for _, parent := range []bool{false, true} {
		t.Run(fmt.Sprint("parent-", parent), func(t *testing.T) {
			root := t.TempDir()
			target, link := filepath.Join(root, "target"), filepath.Join(root, "link")
			file := link
			if parent {
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
				file = filepath.Join(link, "session.json")
			} else if err := os.WriteFile(target, []byte(`{"version":1,"cookies":[]}`), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				if runtime.GOOS == "windows" {
					t.Skip("Windows symlink permission unavailable")
				}
				t.Fatal(err)
			}
			if _, err := readSession(file); err == nil {
				t.Fatal("followed a session symlink")
			}
			if err := writeSession(file, sessionDocument{Version: 1}); err == nil {
				t.Fatal("wrote through a session symlink")
			}
		})
	}
}

func TestSessionPersistenceInvalidPathAndOrigin(t *testing.T) {
	j, err := newPrivateJar([]string{sessionTestOrigin})
	if err != nil {
		t.Fatal(err)
	}
	if err := j.enablePersistence("relative-session.json", sessionTestOrigin); err == nil {
		t.Fatal("relative session path was accepted")
	}
	file := filepath.Join(t.TempDir(), "session.json")
	for _, origin := range []string{"not a URL", "https://unconfigured.example"} {
		if err := j.enablePersistence(file, origin); err == nil {
			t.Fatal("invalid or unconfigured persistence origin accepted")
		}
	}
	if err := j.enablePersistence("", ""); err != nil {
		t.Fatal("disabled persistence should keep normal memory-only behavior")
	}
}

func TestSessionPersistenceWriteFailureKeepsPreviousFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	j := sessionTestJar(t, file)
	u := sessionTestURL(t, sessionTestOrigin+"/")
	j.SetCookies(u, []*http.Cookie{{Name: "auth", Value: "original"}})
	if err := j.Err(); err != nil {
		t.Fatal(err)
	}
	j.SetCookies(u, []*http.Cookie{{Name: "oversized", Value: strings.Repeat("x", maxSessionBytes)}})
	if j.Err() == nil {
		t.Fatal("oversized session write succeeded")
	}
	if got := sessionTestNames(sessionTestJar(t, file).Cookies(u)); len(got) != 1 || got["auth"] != "original" {
		t.Fatal("failed atomic update damaged previous session")
	}
}
