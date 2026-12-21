package online

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxSessionBytes = 4 << 20

// A config change can briefly keep two clients alive. Merge under one disk lock
// so a retiring client's update cannot erase a newer cookie for another path.
var sessionDiskMu sync.Mutex

type sessionCookie struct {
	Origin      string        `json:"origin"`
	Name        string        `json:"name"`
	Value       string        `json:"value"`
	Domain      string        `json:"domain"`
	Path        string        `json:"path"`
	Expires     time.Time     `json:"expires,omitzero"`
	Secure      bool          `json:"secure"`
	HTTPOnly    bool          `json:"httponly"`
	Quoted      bool          `json:"quoted,omitempty"`
	SameSite    http.SameSite `json:"same_site,omitempty"`
	Partitioned bool          `json:"partitioned,omitempty"`
}

type sessionDocument struct {
	Version int             `json:"version"`
	Cookies []sessionCookie `json:"cookies"`
}

// Never wrap JSON, OS, or URL errors: they may contain private paths or values.
func sessionFailure(operation string) error {
	return fmt.Errorf("private cookie session %s failed", operation)
}

func checkSessionPath(file string) error {
	if !filepath.IsAbs(file) || filepath.Clean(file) != file {
		return sessionFailure("path validation")
	}
	for path := file; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return sessionFailure("path inspection")
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return sessionFailure("symlink validation")
		}
		if path == filepath.Dir(path) {
			return nil
		}
	}
}

func readSession(file string) (sessionDocument, error) {
	doc := sessionDocument{Version: 1, Cookies: []sessionCookie{}}
	if err := checkSessionPath(file); err != nil {
		return doc, err
	}
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return doc, nil
	}
	if err != nil {
		return doc, sessionFailure("read")
	}
	info, statErr := f.Stat()
	if statErr != nil || !info.Mode().IsRegular() || info.Size() > maxSessionBytes {
		if err := f.Close(); err != nil {
			return doc, sessionFailure("close")
		}
		return doc, sessionFailure("file validation")
	}
	if err := f.Chmod(0600); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return doc, sessionFailure("close")
		}
		return doc, sessionFailure("permissions")
	}
	data, readErr := io.ReadAll(io.LimitReader(f, maxSessionBytes+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(data) > maxSessionBytes {
		return doc, sessionFailure("read")
	}
	if json.Unmarshal(data, &doc) != nil || doc.Version != 1 {
		return doc, sessionFailure("decode")
	}
	return doc, nil
}

func (saved sessionCookie) cookie() *http.Cookie {
	return &http.Cookie{Name: saved.Name, Value: saved.Value, Domain: saved.Domain,
		Path: saved.Path, Expires: saved.Expires, Secure: saved.Secure, HttpOnly: saved.HTTPOnly,
		Quoted: saved.Quoted, SameSite: saved.SameSite, Partitioned: saved.Partitioned}
}

func (saved sessionCookie) key() string {
	domain := strings.TrimPrefix(strings.ToLower(saved.Domain), ".")
	if domain == "" {
		u, err := parseHTTP(saved.Origin)
		if err == nil {
			domain = strings.ToLower(u.Hostname())
		}
	}
	return saved.Origin + "\x00" + domain + "\x00" + saved.Path + "\x00" + saved.Name
}

func normalizeSessionCookie(u *url.URL, c *http.Cookie, now time.Time) (sessionCookie, bool, bool) {
	if c == nil {
		return sessionCookie{}, false, false
	}
	copy := *c
	if !strings.HasPrefix(copy.Path, "/") {
		copy.Path = "/"
		if at := strings.LastIndex(u.Path, "/"); at > 0 {
			copy.Path = u.Path[:at]
		}
	}
	if copy.Valid() != nil {
		return sessionCookie{}, false, false
	}
	// Keep standard-library domain validation as the single cookie scope rule.
	probe, err := cookiejar.New(nil)
	if err != nil {
		return sessionCookie{}, false, false
	}
	test := copy
	test.MaxAge, test.Expires, test.Secure = 0, time.Time{}, false
	probeURL := *u
	probeURL.Path = copy.Path
	probe.SetCookies(&probeURL, []*http.Cookie{&test})
	if len(probe.Cookies(&probeURL)) == 0 {
		return sessionCookie{}, false, false
	}
	remove := copy.MaxAge < 0
	if copy.MaxAge > 0 {
		// Persist Max-Age as one absolute deadline; restart must not reset its clock.
		const maxAgeSeconds = int64((1<<63 - 1) / int64(time.Second))
		if int64(copy.MaxAge) > maxAgeSeconds {
			copy.Expires = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
		} else {
			copy.Expires = now.Add(time.Duration(copy.MaxAge) * time.Second)
		}
	} else if !copy.Expires.IsZero() && !copy.Expires.After(now) {
		remove = true
	}
	return sessionCookie{Origin: originName(u), Name: copy.Name, Value: copy.Value, Domain: copy.Domain,
		Path: copy.Path, Expires: copy.Expires, Secure: copy.Secure, HTTPOnly: copy.HttpOnly,
		Quoted: copy.Quoted, SameSite: copy.SameSite, Partitioned: copy.Partitioned}, remove, true
}

func (j *privateJar) enablePersistence(file, origin string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if file == "" && origin == "" {
		return nil
	}
	u, err := parseHTTP(origin)
	if err != nil || j.origins[originName(u)] == nil {
		return sessionFailure("origin validation")
	}
	j.origin = originName(u)
	if file == "" {
		return nil
	}
	sessionDiskMu.Lock()
	defer sessionDiskMu.Unlock()
	doc, err := readSession(file)
	if err != nil {
		return err
	}
	j.file = file
	now := time.Now()
	for _, saved := range doc.Cookies {
		if saved.Origin != j.origin || !saved.Expires.IsZero() && !saved.Expires.After(now) {
			continue
		}
		j.origins[j.origin].SetCookies(u, []*http.Cookie{saved.cookie()})
		if saved.Name == subhdGrantName && saved.Path == "/" {
			j.grant = saved
		}
	}
	return nil
}

func (j *privateJar) persist(u *url.URL, cookies []*http.Cookie, now time.Time) error {
	sessionDiskMu.Lock()
	defer sessionDiskMu.Unlock()
	doc, err := readSession(j.file)
	if err != nil {
		return err
	}
	kept := doc.Cookies[:0]
	for _, saved := range doc.Cookies {
		if saved.Origin == j.origin && (saved.Expires.IsZero() || saved.Expires.After(now)) {
			kept = append(kept, saved)
		}
	}
	doc.Cookies = kept
	for _, c := range cookies {
		saved, remove, valid := normalizeSessionCookie(u, c, now)
		if !valid {
			continue
		}
		key := saved.key()
		kept = doc.Cookies[:0]
		for _, previous := range doc.Cookies {
			if previous.key() != key {
				kept = append(kept, previous)
			}
		}
		doc.Cookies = kept
		if !remove {
			doc.Cookies = append(doc.Cookies, saved)
		}
	}
	return writeSession(j.file, doc)
}

func writeSession(file string, doc sessionDocument) (err error) {
	data, err := json.Marshal(doc)
	if err != nil || len(data) > maxSessionBytes {
		return sessionFailure("encode")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return sessionFailure("create directory")
	}
	if err := checkSessionPath(file); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".session-*")
	if err != nil {
		return sessionFailure("create temporary file")
	}
	defer func() {
		if removeErr := os.Remove(f.Name()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = sessionFailure("temporary cleanup")
		}
	}()
	if err := f.Chmod(0600); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return sessionFailure("close")
		}
		return sessionFailure("permissions")
	}
	if _, err := f.Write(data); err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return sessionFailure("close")
		}
		return sessionFailure("write")
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return sessionFailure("flush")
	}
	if err := os.Rename(f.Name(), file); err != nil {
		return sessionFailure("replace")
	}
	return nil
}
