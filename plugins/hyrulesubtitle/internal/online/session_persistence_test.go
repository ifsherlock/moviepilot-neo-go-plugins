package online

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const sessionTestOrigin = "https://subhd.example"

func sessionTestURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := parseHTTP(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func sessionTestJar(t *testing.T, file string) *privateJar {
	t.Helper()
	j, err := newPrivateJar([]string{sessionTestOrigin, "https://api.other.example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := j.enablePersistence(file, sessionTestOrigin); err != nil {
		t.Fatal(err)
	}
	return j
}

func sessionTestDocument(t *testing.T, file string) sessionDocument {
	t.Helper()
	doc, err := readSession(file)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func sessionTestNames(cookies []*http.Cookie) map[string]string {
	names := make(map[string]string, len(cookies))
	for _, c := range cookies {
		names[c.Name] = c.Value
	}
	return names
}

func TestSessionPersistenceRestartPreservesAttributes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "private", "session.json")
	u := sessionTestURL(t, sessionTestOrigin+"/api/status")
	expiry := time.Now().UTC().Truncate(time.Second).Add(30 * 24 * time.Hour)
	j := sessionTestJar(t, file)
	j.SetCookies(u, []*http.Cookie{
		{Name: "persistent", Value: "synthetic", Domain: ".subhd.example", Path: "/api", Expires: expiry, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode},
		{Name: "hostonly", Value: "temporary", Path: "/", Secure: true},
	})
	if err := j.Err(); err != nil {
		t.Fatal(err)
	}
	doc := sessionTestDocument(t, file)
	if doc.Version != 1 || len(doc.Cookies) != 2 {
		t.Fatal("expected v1 with two cookies")
	}
	want := sessionCookie{Origin: "https://subhd.example:443", Name: "persistent", Value: "synthetic", Domain: ".subhd.example", Path: "/api", Expires: expiry, Secure: true, HTTPOnly: true, SameSite: http.SameSiteLaxMode}
	if !reflect.DeepEqual(doc.Cookies[0], want) || doc.Cookies[1].Domain != "" || !doc.Cookies[1].Expires.IsZero() {
		t.Fatal("cookie attributes changed during persistence")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "max_age") || strings.Count(string(data), "expires") != 1 {
		t.Fatal("session cookie received an invented expiry")
	}
	restored := sessionTestJar(t, file)
	if got := sessionTestNames(restored.Cookies(u)); !reflect.DeepEqual(got, map[string]string{"persistent": "synthetic", "hostonly": "temporary"}) {
		t.Fatal("restart did not restore cookies")
	}
	if got := sessionTestNames(restored.Cookies(sessionTestURL(t, sessionTestOrigin+"/elsewhere"))); len(got) != 1 || got["hostonly"] != "temporary" {
		t.Fatal("path scope changed on restart")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("session file must be private")
		}
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(file), ".session-*"))
	if err != nil || len(files) != 0 {
		t.Fatal("atomic write left temporary files")
	}
}

func TestSessionPersistenceOnlySubHDOrigin(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	j := sessionTestJar(t, file)
	j.SetCookies(sessionTestURL(t, "https://api.other.example/"), []*http.Cookie{{Name: "api-key", Value: "not-for-disk"}})
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("another provider created a persistent session")
	}
	u := sessionTestURL(t, sessionTestOrigin+"/")
	j.SetCookies(u, []*http.Cookie{{Name: "auth", Value: "synthetic", Domain: ".example", Path: "/", Secure: true}})
	if err := j.Err(); err != nil {
		t.Fatal(err)
	}
	if doc := sessionTestDocument(t, file); len(doc.Cookies) != 1 || doc.Cookies[0].Origin != originName(u) {
		t.Fatal("another provider reached the session document")
	}
	j = sessionTestJar(t, file)
	for _, raw := range []string{"http://subhd.example/", "https://subhd.example:444/", "https://cdn.subhd.example/", "https://api.other.example/"} {
		if len(j.Cookies(sessionTestURL(t, raw))) != 0 {
			t.Fatalf("session leaked to %s", raw)
		}
	}
	other, err := newPrivateJar([]string{"https://api.other.example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := other.enablePersistence(file, "https://api.other.example"); err != nil {
		t.Fatal(err)
	}
	if len(other.Cookies(sessionTestURL(t, "https://api.other.example/"))) != 0 {
		t.Fatal("changing configured origin restored an old session")
	}
}

func TestSessionPersistenceExpiryAndDeletion(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	u := sessionTestURL(t, sessionTestOrigin+"/api/status")
	j := sessionTestJar(t, file)
	for _, name := range []string{"maxage", "expired", "session"} {
		j.SetCookies(u, []*http.Cookie{{Name: name, Value: "synthetic", Path: "/", Expires: time.Now().Add(time.Hour)}})
	}
	j.SetCookies(u, []*http.Cookie{{Name: "maxage", Path: "/", MaxAge: -1}, {Name: "expired", Path: "/", Expires: time.Now().Add(-time.Hour)}, {Name: "session", Value: "new", Path: "/"}})
	if err := j.Err(); err != nil {
		t.Fatal(err)
	}
	doc := sessionTestDocument(t, file)
	if len(doc.Cookies) != 1 || doc.Cookies[0].Name != "session" || !doc.Cookies[0].Expires.IsZero() {
		t.Fatal("deletion or conversion to session cookie failed")
	}
	doc.Cookies = append(doc.Cookies, sessionCookie{Origin: originName(u), Name: "already-expired", Value: "old", Path: "/", Expires: time.Now().Add(-time.Minute)})
	if err := writeSession(file, doc); err != nil {
		t.Fatal(err)
	}
	if got := sessionTestNames(sessionTestJar(t, file).Cookies(u)); len(got) != 1 || got["session"] != "new" {
		t.Fatal("expired cookie was restored")
	}
}

func TestSessionPersistenceMaxAgeNeverRenews(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	u := sessionTestURL(t, sessionTestOrigin+"/")
	j := sessionTestJar(t, file)
	now := time.Now().UTC().Truncate(time.Second)
	want := now.Add(120 * time.Second)
	c := &http.Cookie{Name: "limited", Value: "synthetic", MaxAge: 120, Expires: now.Add(-time.Hour)}
	if err := j.persist(u, []*http.Cookie{c}, now); err != nil {
		t.Fatal(err)
	}
	if got := sessionTestDocument(t, file).Cookies[0].Expires; !got.Equal(want) {
		t.Fatal("Max-Age did not take precedence over Expires")
	}
	restored := sessionTestJar(t, file)
	restored.SetCookies(u, []*http.Cookie{{Name: "unrelated", Value: "new"}})
	if err := restored.Err(); err != nil {
		t.Fatal(err)
	}
	doc := sessionTestDocument(t, file)
	if !doc.Cookies[0].Expires.Equal(want) {
		t.Fatal("restart or another response renewed Max-Age")
	}
	if err := restored.persist(u, nil, want.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, saved := range sessionTestDocument(t, file).Cookies {
		if saved.Name == "limited" {
			t.Fatal("expired Max-Age cookie remained persistent")
		}
	}
}

func TestSessionPersistenceDefaultPathAndInvalidDomain(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	u := sessionTestURL(t, sessionTestOrigin+"/api/status")
	j := sessionTestJar(t, file)
	j.SetCookies(u, []*http.Cookie{{Name: "scope", Value: "api"}, {Name: "scope", Value: "root", Path: "/"}, {Name: "bad", Value: "discard", Domain: "unrelated.invalid"}})
	if err := j.Err(); err != nil {
		t.Fatal(err)
	}
	doc := sessionTestDocument(t, file)
	if len(doc.Cookies) != 2 || doc.Cookies[0].Path != "/api" || doc.Cookies[1].Path != "/" {
		t.Fatal("default path or invalid-domain handling differs from cookiejar")
	}
	got := sessionTestJar(t, file).Cookies(u)
	if len(got) != 2 || got[0].Value != "api" || got[1].Value != "root" {
		t.Fatal("same-name cookies lost path order on restart")
	}
}

func TestSessionPersistenceRejectsCorruptFile(t *testing.T) {
	for _, data := range []string{"{synthetic-private-value", `{"version":2,"cookies":[]}`, strings.Repeat("x", maxSessionBytes+1)} {
		t.Run("invalid", func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "private-file.json")
			if err := os.WriteFile(file, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			j, err := newPrivateJar([]string{sessionTestOrigin})
			if err != nil {
				t.Fatal(err)
			}
			err = j.enablePersistence(file, sessionTestOrigin)
			if err == nil || strings.Contains(err.Error(), file) || strings.Contains(err.Error(), "synthetic-private-value") {
				t.Fatal("invalid session was accepted or exposed private contents")
			}
		})
	}
}
