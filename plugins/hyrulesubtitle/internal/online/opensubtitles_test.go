package online

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
)

func TestOpenSubtitlesProtocolAndConcurrentToken(t *testing.T) {
	mux := http.NewServeMux()
	var serverURL string
	var logins, downloads atomic.Int32
	mux.HandleFunc("/os/subtitles", func(w http.ResponseWriter, r *http.Request) {
		want := map[string]string{"tmdb_id": "123", "languages": "zh-cn,zh-tw,ze,en,ja,ko", "order_by": "download_count", "order_direction": "desc", "season_number": "2", "episode_number": "3", "type": "tv"}
		for k, v := range want {
			if r.URL.Query().Get(k) != v {
				t.Errorf("query %s=%q", k, r.URL.Query().Get(k))
			}
		}
		if r.URL.Query().Get("query") != "" || r.URL.Query().Get("imdb_id") != "" {
			t.Error("query should use one identity")
		}
		if r.Header.Get("Api-Key") != testKey {
			t.Error("API key")
		}
		jsonReply(t, w, `{"data":[{"attributes":{"release":"Series S02E03","language":"zh-cn","season_number":2,"episode_number":3,"files":[{"file_id":111,"file_name":"Series.srt"},{"file_id":"222","file_name":"Series.ass"}]}}]}`)
	})
	mux.HandleFunc("/os/login", func(w http.ResponseWriter, r *http.Request) {
		logins.Add(1)
		var input map[string]string
		decodeBody(t, r, &input)
		if r.Method != "POST" || input["username"] != "plugin-user" || input["password"] != "plugin-pass" || r.Header.Get("Api-Key") != testKey {
			t.Error("login contract")
		}
		jsonReply(t, w, `{"token":"source-session-token","status":200}`)
	})
	mux.HandleFunc("/os/download", func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		var input map[string]string
		decodeBody(t, r, &input)
		if r.Method != "POST" || input["file_id"] != "111" || r.Header.Get("Authorization") != "Bearer source-session-token" || r.Header.Get("Api-Key") != testKey {
			t.Error("download ticket contract")
		}
		jsonReply(t, w, `{"link":"`+serverURL+`/file","file_name":"test.srt"}`)
	})
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Api-Key") != "" || r.Header.Get("Authorization") != "" {
			t.Error("secrets leaked to file")
		}
		fileReply(t, w)
	})
	client, server := mockClient(t, mux, nil)
	serverURL = server.URL
	items, err := client.Search(context.Background(), OpenSubtitles, Query{Keyword: "ignored", TMDBID: "123", IMDBID: "tt123", MediaType: "tv", Season: 2, Episode: 3})
	if err != nil || len(items) != 2 {
		t.Fatalf("search: %+v %v", items, err)
	}
	if items[0].ID != "111" || items[0].Format != "SRT" || items[0].Language != "zh-cn" || items[1].ID != "222" {
		t.Fatalf("candidates: %+v", items)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() { assertDownload(t, client, items[0]) })
	}
	wg.Wait()
	if logins.Load() != 1 || downloads.Load() != 8 {
		t.Fatalf("logins=%d downloads=%d", logins.Load(), downloads.Load())
	}
}

func TestOpenSubtitlesMissingCredentialsAndProtocolErrors(t *testing.T) {
	for _, test := range []struct {
		name, body string
		noPassword bool
		want       error
	}{
		{"credentials", "", true, ErrConfiguration},
		{"missing token", `{}`, false, ErrAuthentication},
		{"failed status", `{"token":"bad","status":401}`, false, ErrAuthentication},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/os/login", func(w http.ResponseWriter, r *http.Request) { jsonReply(t, w, test.body) })
			client, _ := mockClient(t, mux, func(cfg *Config) {
				if test.noPassword {
					cfg.OpenSubtitles.Password = ""
				}
			})
			if _, err := client.Download(context.Background(), Candidate{Provider: OpenSubtitles, ID: "111"}); !errors.Is(err, test.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
	for _, body := range []string{`{}`, `{"data":null}`, `{"data":[{"attributes":{"files":[]}}]}`, `{"data":[{"attributes":{"files":[{}]}}]}`} {
		t.Run(body, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/os/subtitles", func(w http.ResponseWriter, r *http.Request) { jsonReply(t, w, body) })
			client, _ := mockClient(t, mux, nil)
			if _, err := client.Search(context.Background(), OpenSubtitles, Query{Keyword: "x"}); !errors.Is(err, ErrProtocol) {
				t.Fatal(err)
			}
		})
	}
}
