package aisubtitle

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func TestDirectoriesHTTPReturnsSDKMappings(t *testing.T) {
	mappings := []pluginsdk.DirectoryMapping{{
		Name: "movies", Storage: "u115", LibraryStorage: "local",
		DownloadPath: "/downloads/movies", LibraryPath: "/library/movies", StrmPath: "/strm/movies",
		MediaType: "movie", MediaCategory: "电影",
	}}
	for _, tc := range []struct {
		name     string
		mappings []pluginsdk.DirectoryMapping
		failure  error
	}{
		{name: "actual mappings", mappings: mappings},
		{name: "empty mappings"},
		{name: "SDK error", failure: errors.New("SDK directories failed fixture-key")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{files: map[string][]byte{"/unrelated.mkv": []byte("media")}, directories: tc.mappings, directoryErr: tc.failure}
			s, _ := openService(t, h, configMap(t, "http://127.0.0.1:1/v1"), nil)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest("GET", "/directories?storage=ignored&path=/", nil))
			var envelope struct {
				Success bool            `json:"success"`
				Data    json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if tc.failure != nil {
				if w.Code != http.StatusBadGateway || envelope.Success || strings.Contains(w.Body.String(), "fixture-key") {
					t.Fatalf("SDK failure was hidden or leaked: HTTP %d %s", w.Code, w.Body.String())
				}
				return
			}
			var actual []pluginsdk.DirectoryMapping
			if err := json.Unmarshal(envelope.Data, &actual); err != nil {
				t.Fatal(err)
			}
			expected := tc.mappings
			if expected == nil {
				expected = []pluginsdk.DirectoryMapping{}
			}
			if w.Code != http.StatusOK || !envelope.Success || !reflect.DeepEqual(actual, expected) {
				t.Fatalf("directories did not return actual SDK mappings: HTTP %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestMediaHTTPRequiresExplicitPath(t *testing.T) {
	h := &fakeHost{files: map[string][]byte{"/movie.mkv": []byte("media")}}
	s, _ := openService(t, h, configMap(t, "http://127.0.0.1:1/v1"), nil)
	for _, target := range []string{"/media", "/media?storage=local", "/media?path=", "/media?path=relative", "/media?path=/library/../"} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
		var envelope struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusBadRequest || envelope.Success || envelope.Message == "" {
			t.Fatalf("%s silently browsed a fallback root: HTTP %d %s", target, w.Code, w.Body.String())
		}
	}
}

func TestMediaHTTPBrowsesSelectedDirectory(t *testing.T) {
	h := &fakeHost{files: map[string][]byte{
		"/library/movies/movie.mkv":  []byte("media"),
		"/library/movies/movie.srt":  []byte("subtitle"),
		"/library/movies/movie.strm": []byte("remote"),
		"/other.mkv":                 []byte("media"),
	}}
	s, _ := openService(t, h, configMap(t, "http://127.0.0.1:1/v1"), nil)
	var entries []pluginsdk.StorageEntry
	requestAI(t, s, "GET", "/media?storage=local&path=/library/movies", nil, &entries)
	if len(entries) != 1 || entries[0].Path != "/library/movies/movie.mkv" {
		t.Fatalf("selected directory or media filter changed: %#v", entries)
	}
}
