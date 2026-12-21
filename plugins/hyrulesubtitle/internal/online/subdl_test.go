package online

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSubDLUnpackedEpisodeProtocol(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/subdl", func(w http.ResponseWriter, r *http.Request) {
		want := map[string]string{"api_key": testKey, "type": "tv", "imdb_id": "tt1234", "languages": "ZH,EN", "subs_per_page": "30", "releases": "1", "season_number": "2", "episode_number": "3"}
		for k, v := range want {
			if r.URL.Query().Get(k) != v {
				t.Errorf("%s=%s", k, r.URL.Query().Get(k))
			}
		}
		if r.URL.Query().Get("film_name") != "" {
			t.Error("should select one identity")
		}
		jsonReply(t, w, `{"status":true,"results":[{"type":"tv","imdb_id":"tt1234","tmdb_id":123}],"subtitles":[{"name":"Series season pack","url":"/pack.zip","lang":"English","season":2,"full_season":true,"unpack_files":[{"name":"Series.S02E03.srt","release_name":"Series","season":"2","episode":"3","url":"/file.srt"},{"name":"Series.S02E04.srt","season":2,"episode":4,"url":"/wrong.srt"},{"name":"Series.S02E03.srt","season":1,"episode":3,"url":"/conflict.srt"}]},{"name":"Pack","url":"/pack2.zip","full_season":true}]}`)
	})
	mux.HandleFunc("/file.srt", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") != "" || r.Header.Get("Authorization") != "" {
			t.Error("file should not carry API key")
		}
		fileReply(t, w)
	})
	client, _ := mockClient(t, mux, nil)
	item := searchOne(t, client, SubDL, Query{IMDBID: "1234", MediaType: "tv", Season: 2, Episode: 3})
	if item.Season != 2 || item.Episode != 3 || item.Language != "English" {
		t.Fatalf("candidate: %+v", item)
	}
	again := searchOne(t, client, SubDL, Query{IMDBID: "1234", MediaType: "tv", Season: 2, Episode: 3})
	if again.ID != item.ID {
		t.Fatal("ID should be stable")
	}
	assertDownload(t, client, item)
}

func TestSubDLQuotaStopsSubsequentRequestsAndRedacts(t *testing.T) {
	for _, status := range []int{200, 429} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			mux := http.NewServeMux()
			var calls atomic.Int32
			mux.HandleFunc("/subdl", func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(status)
				jsonReply(t, w, `{"status":false,"error":"quota exhausted `+testKey+`","retryAfterSeconds":3600}`)
			})
			client, _ := mockClient(t, mux, nil)
			for i := 0; i < 2; i++ {
				_, err := client.Search(context.Background(), SubDL, Query{Keyword: "x"})
				if !errors.Is(err, ErrRateLimited) {
					t.Fatal(err)
				}
				if strings.Contains(err.Error(), testKey) {
					t.Fatal("key appeared in error")
				}
				var source *Error
				if !errors.As(err, &source) || source.RetryAfter <= 0 {
					t.Fatal("missing retry metadata")
				}
			}
			if _, err := client.Download(context.Background(), Candidate{Provider: SubDL, ID: "id", DownloadURL: "/file.srt"}); !errors.Is(err, ErrRateLimited) {
				t.Fatal(err)
			}
			if calls.Load() != 1 {
				t.Fatalf("quota did not stop calls: %d", calls.Load())
			}
		})
	}
}

func TestSubDLRejectsFailuresAndForeignDownloads(t *testing.T) {
	for _, test := range []struct {
		body string
		want error
	}{
		{`{"status":false,"message":"invalid api_key"}`, ErrAuthentication},
		{`{"status":false,"message":"some server error"}`, ErrProtocol},
		{`{"status":true}`, ErrProtocol},
		{`{"status":true,"subtitles":[{"name":"Movie","url":"https://foreign.invalid/movie.srt"}]}`, ErrProtocol},
		{`{"status":true,"subtitles":[{"name":"Movie","url":"/file.srt","unpack_files":{}}]}`, ErrProtocol},
	} {
		t.Run(test.body, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/subdl", func(w http.ResponseWriter, r *http.Request) { jsonReply(t, w, test.body) })
			client, _ := mockClient(t, mux, nil)
			if _, err := client.Search(context.Background(), SubDL, Query{Keyword: "Movie"}); !errors.Is(err, test.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestSubDLMetadataConflictReturnsEmptyResults(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/subdl", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("film_name") != "Series" {
			t.Errorf("film_name=%q", r.URL.Query().Get("film_name"))
		}
		jsonReply(t, w, `{"status":true,"results":[{"type":"movie"}],"subtitles":[]}`)
	})
	client, _ := mockClient(t, mux, nil)
	items, err := client.Search(context.Background(), SubDL, Query{Keyword: "Series S02E03", MediaType: "tv"})
	if err != nil || len(items) != 0 {
		t.Fatalf("metadata conflict: %+v %v", items, err)
	}
}
