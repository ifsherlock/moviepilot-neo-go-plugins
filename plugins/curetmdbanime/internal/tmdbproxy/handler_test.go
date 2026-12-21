package tmdbproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

type fixture struct {
	mu         sync.Mutex
	mapping    Mapping
	mappingErr error
	responses  map[string]json.RawMessage
	calls      []string
}

func (f *fixture) Mapping(_ context.Context, id int) (Mapping, error) {
	if id != 42 {
		return Mapping{}, fmt.Errorf("unexpected id %d", id)
	}
	return f.mapping, f.mappingErr
}
func (f *fixture) Fetch(_ context.Context, path string, q url.Values) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, path+"?"+q.Encode())
	q.Set("api_key", "provider-only")
	raw, ok := f.responses[path]
	if !ok {
		return nil, errors.New("private upstream failure")
	}
	return raw, nil
}

func TestPassthroughAndCredentialIsolation(t *testing.T) {
	f := splitFixture()
	f.mapping = Mapping{}
	h := New(f)
	path := "/3/tv/42?api_key=incoming&API_KEY=other&session_id=session&language=zh-CN"
	want := string(f.responses["tv/42"])
	if got := request(t, h, path, 200); got != want {
		t.Fatal("unmapped metadata changed", got)
	}
	if len(f.calls) != 1 || f.calls[0] != "tv/42?language=zh-CN" {
		t.Fatal("credentials reached provider", f.calls)
	}
	request(t, h, path, 200)
	if len(f.calls) != 1 {
		t.Fatal("response cache missed")
	}
	for _, path := range []string{"/3/tv/42/%2e%2e", "/3/tv/42?language=%zz", "/3/../tv/42"} {
		request(t, h, path, 400)
	}
	r := httptest.NewRequest(http.MethodPost, "/3/tv/42", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
}

func TestMissingSourcesAndErrorsAreNotCached(t *testing.T) {
	f := splitFixture()
	h := New(f)
	delete(f.responses, "tv/42/season/1/episode/13")
	if body := request(t, h, "/3/tv/42/season/2/episode/1", 502); strings.Contains(body, "private upstream") {
		t.Fatal("private error exposed")
	}
	f.responses["tv/42/season/1/episode/13"] = json.RawMessage(`{"season_number":1,"episode_number":13,"id":13}`)
	d := readDetail(t, h, "/3/tv/42/season/2/episode/1")
	if d.Season != 2 || d.Episode != 1 || d.ID != 13 {
		t.Fatal("failed response cached", d)
	}
	f.responses["tv/42/season/1"] = json.RawMessage(`{"season_number":1,"episodes":[]}`)
	request(t, h, "/3/tv/42/season/2", 502)
	f.mappingErr = errors.New("private mapping failure")
	request(t, New(f), "/3/tv/42", 502)
}

func TestConcurrentRequestsKeepMappingImmutable(t *testing.T) {
	f := splitFixture()
	h := New(f)
	var wg sync.WaitGroup
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := readDetail(t, h, "/3/tv/42/season/2")
			if len(d.Episodes) != 12 || d.Episodes[0].ID != 13 {
				t.Error(d)
			}
		}()
	}
	wg.Wait()
	if f.mapping.Episodes[12].SourceEpisode != 13 || f.mapping.Episodes[12].Episode != 1 {
		t.Fatal("mapping mutated")
	}
}
func request(t *testing.T, h http.Handler, path string, status int) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Authorization", "Bearer incoming")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}
	return w.Body.String()
}
func splitFixture() *fixture {
	f := &fixture{mapping: Mapping{SeasonCounts: map[int]int{1: 12, 2: 12}}, responses: map[string]json.RawMessage{
		"tv/42":                     json.RawMessage(`{"id":42,"seasons":[{"name":"特别篇","season_number":0,"episode_count":2},{"season_number":1,"episode_count":24,"poster_path":"/a"}],"last_episode_to_air":{"season_number":1,"episode_number":13},"next_episode_to_air":null}`),
		"tv/42/season/1/episode/13": json.RawMessage(`{"id":9007199254740993,"season_number":1,"episode_number":13,"credits":{"cast":[]}}`),
	}}
	var items []string
	for i := 1; i <= 24; i++ {
		f.mapping.Episodes = append(f.mapping.Episodes, Episode{SourceSeason: 1, SourceEpisode: i, Season: (i-1)/12 + 1, Episode: (i-1)%12 + 1})
		items = append(items, fmt.Sprintf(`{"id":%d,"season_number":1,"episode_number":%d}`, i, i))
	}
	f.responses["tv/42/season/1"] = json.RawMessage(`{"season_number":1,"episodes":[` + strings.Join(items, ",") + `]}`)
	return f
}

type detail struct {
	Season   int `json:"season_number"`
	Episode  int `json:"episode_number"`
	Count    int `json:"episode_count"`
	ID       int64
	Name     string
	Poster   string `json:"poster_path"`
	Episodes []detail
	Seasons  []detail
	Last     *detail `json:"last_episode_to_air"`
	Total    int     `json:"number_of_episodes"`
	Regular  int     `json:"number_of_seasons"`
}

func readDetail(t *testing.T, h http.Handler, path string) detail {
	t.Helper()
	var d detail
	if err := json.Unmarshal([]byte(request(t, h, path, 200)), &d); err != nil {
		t.Fatal(err)
	}
	return d
}
func TestSplitShowAndEpisode(t *testing.T) {
	f := splitFixture()
	h := New(f)
	d := readDetail(t, h, "/3/tv/42?language=zh-CN")
	if d.Regular != 2 || d.Total != 24 || len(d.Seasons) != 3 || d.Seasons[0].Name != "特别篇" || d.Seasons[0].Count != 2 || d.Seasons[1].Count != 12 || d.Seasons[2].Count != 12 || d.Seasons[2].Season != 2 || d.Seasons[2].Poster != "/a" || d.Last == nil || d.Last.Season != 2 || d.Last.Episode != 1 {
		t.Fatalf("show=%+v", d)
	}
	for _, s := range []int{2, 1} {
		season := readDetail(t, h, fmt.Sprintf("/tv/42/season/%d", s))
		if season.Season != s || len(season.Episodes) != 12 {
			t.Fatal(season)
		}
		for i, e := range season.Episodes {
			if e.Season != s || e.Episode != i+1 || e.ID != int64((s-1)*12+i+1) {
				t.Fatal(e)
			}
		}
	}
	ep := readDetail(t, h, "/3/tv/42/season/2/episode/1?append_to_response=credits")
	if ep.Season != 2 || ep.Episode != 1 || ep.ID != 9007199254740993 || f.calls[len(f.calls)-1] != "tv/42/season/1/episode/13?append_to_response=credits" {
		t.Fatal(ep, f.calls)
	}
}
func TestInterleavedSeasons(t *testing.T) {
	f := splitFixture()
	f.mapping = Mapping{Episodes: []Episode{
		{SourceSeason: 1, SourceEpisode: 19, Season: 3, Episode: 7},
		{SourceSeason: 1, SourceEpisode: 3, Season: 3, Episode: 1},
		{SourceSeason: 2, SourceEpisode: 8, Season: 3, Episode: 4},
	}}
	f.responses["tv/42/season/2"] = json.RawMessage(`{"season_number":2,"episodes":[{"episode_number":8,"id":208}]}`)
	d := readDetail(t, New(f), "/tv/42/season/3?language=ja")
	if len(d.Episodes) != 3 || !slices.Equal(f.calls, []string{"tv/42/season/1?language=ja", "tv/42/season/2?language=ja"}) || f.mapping.Episodes[0].Episode != 7 {
		t.Fatal(d, f.calls)
	}
	for i, id := range []int64{3, 208, 19} {
		if e := d.Episodes[i]; e.ID != id || e.Season != 3 || e.Episode != 3*i+1 {
			t.Fatal(e)
		}
	}
}
