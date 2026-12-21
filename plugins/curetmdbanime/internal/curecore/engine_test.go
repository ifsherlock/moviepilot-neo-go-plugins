package curecore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func fixtures(t *testing.T, data map[string]string) roundTrip {
	return func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			defer r.Body.Close()
		}
		key := r.URL.Host + r.URL.Path
		response, ok := data[key]
		if !ok {
			return nil, fmt.Errorf("unexpected request %s", key)
		}
		if (r.URL.Host == "api.themoviedb.org") != (r.URL.Query().Get("api_key") == "test-only") {
			t.Errorf("wrong API key scope: %s", key)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(response))}, nil
	}
}

func TestOnlinePartialUsesActualSeasons(t *testing.T) {
	// The explicit S01E13-14 take the first two slots in S02. The next source is S02E01, not S01E15.
	var eps []string
	for i := 1; i <= 14; i++ {
		eps = append(eps, fmt.Sprintf(`{"episode_number":%d,"air_date":"2024-01-%02d"}`, i, i))
	}
	tr := fixtures(t, map[string]string{
		"api.themoviedb.org/3/tv/123":          `{"id":123,"number_of_seasons":2,"seasons":[{"season_number":1,"episode_count":14},{"season_number":2,"episode_count":1}]}`,
		"api.themoviedb.org/3/tv/123/season/1": `{"season_number":1,"episodes":[` + strings.Join(eps, ",") + `]}`,
		"api.themoviedb.org/3/tv/123/season/2": `{"season_number":2,"episodes":[{"episode_number":1,"air_date":"2024-03-01"}]}`,
	})
	e, err := newEngine(Options{TMDBAPIKey: "test-only", Rules: []byte(partial)}, tr)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	m, err := e.Resolve(t.Context(), 123)
	if err != nil || len(m.Episodes) != 15 || m.Source != "curetmdb" || m.SeasonCounts[2] != 3 {
		t.Fatalf("%+v %v", m, err)
	}
	for i, ep := range m.Episodes[:12] {
		if ep.Season != 1 || ep.Episode != i+1 || ep.SourceSeason != 1 || ep.SourceEpisode != i+1 || ep.AirDate != fmt.Sprintf("2024-01-%02d", i+1) {
			t.Fatalf("missing or incorrect S01 episode: %+v", ep)
		}
	}
	if ep := m.Episodes[12]; ep.Season != 2 || ep.Episode != 1 || ep.SourceEpisode != 13 || ep.AirDate != "2024-01-13" {
		t.Fatal(ep)
	}
	if ep := m.Episodes[14]; ep.Season != 2 || ep.Episode != 3 || ep.SourceSeason != 2 || ep.SourceEpisode != 1 || ep.AirDate != "2024-03-01" {
		t.Fatal(ep)
	}
}

func TestAutomaticReferences(t *testing.T) {
	for _, source := range []string{"tvdb", "bangumi", "curetmdb"} {
		t.Run(source, func(t *testing.T) {
			tr := fixtures(t, map[string]string{
				"api.themoviedb.org/3/tv/123":                        `{"id":123,"original_name":"test","first_air_date":"2024-01-01","number_of_seasons":1,"seasons":[{"season_number":1,"episode_count":4,"air_date":"2024-01-01"}],"genres":[{"id":16}],"origin_country":["JP"],"external_ids":{"tvdb_id":7}}`,
				"api.themoviedb.org/3/tv/123/season/1":               `{"season_number":1,"episodes":[{"episode_number":1,"air_date":"2024-01-01"},{"episode_number":2,"air_date":"2024-01-08"},{"episode_number":3,"air_date":"2024-07-01"},{"episode_number":4,"air_date":"2024-07-08"}]}`,
				"api4.thetvdb.com/v4/login":                          `{"data":{"token":"fixture"}}`,
				"api4.thetvdb.com/v4/series/7/episodes/official/eng": `{"data":{"episodes":[{"seasonNumber":1,"number":1},{"seasonNumber":1,"number":2},{"seasonNumber":2,"number":1},{"seasonNumber":2,"number":2}]},"links":{"next":null}}`,
				"api.bgm.tv/v0/search/subjects":                      `{"data":[{"id":11}]}`,
				"api.bgm.tv/v0/subjects/11/subjects":                 `[{"relation":"续集","id":12}]`,
				"api.bgm.tv/v0/subjects/12/subjects":                 `[]`,
				"api.bgm.tv/v0/subjects/11":                          `{"name":"Test","eps":2}`,
				"api.bgm.tv/v0/subjects/12":                          `{"name":"Test Season 2","eps":2}`,
			})
			opts := Options{TMDBAPIKey: "test-only"}
			switch source {
			case "tvdb":
				opts.TVDBAPIKey = "fixture"
			case "curetmdb":
				opts.Rules = []byte(`{"123":{"seasons":[{"season_number":1,"episode_count":2},{"season_number":2,"episode_count":2}]}}`)
			}
			e, err := newEngine(opts, tr)
			if err != nil {
				t.Fatal(err)
			}
			defer e.Stop()
			m, err := e.Resolve(t.Context(), 123)
			if err != nil || m.Source != source || len(m.Episodes) != 4 || m.SeasonCounts[2] != 2 {
				t.Fatalf("%+v %v", m, err)
			}
			if ep := m.Episodes[2]; ep.SourceEpisode != 3 || ep.Season != 2 || ep.Episode != 1 || ep.AirDate != "2024-07-01" {
				t.Fatal(ep)
			}
		})
	}
}

func TestStopCancelsRequests(t *testing.T) {
	started := make(chan struct{})
	e, err := newEngine(Options{TMDBAPIKey: "test-only"}, roundTrip(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := e.Resolve(t.Context(), 123); done <- err }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request never started")
	}
	e.Stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := e.Resolve(t.Context(), 123); !errors.Is(err, ErrStopped) {
		t.Fatal(err)
	}
	if err := e.UpdateRules(nil); !errors.Is(err, ErrStopped) {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
}
