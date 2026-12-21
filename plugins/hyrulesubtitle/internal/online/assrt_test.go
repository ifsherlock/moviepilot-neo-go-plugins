package online

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

func TestASSRTSearchDetailAndDownload(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sub/search", func(w http.ResponseWriter, r *http.Request) {
		want := map[string]string{"q": "剧集 S02E03", "cnt": "15", "pos": "0", "is_file": "1", "no_muxer": "1", "filelist": "1"}
		for k, v := range want {
			if r.URL.Query().Get(k) != v {
				t.Errorf("query %s=%q", k, r.URL.Query().Get(k))
			}
		}
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Error("missing plugin bearer key")
		}
		jsonReply(t, w, `{"status":0,"sub":{"subs":[{"id":42,"native_name":"剧集 S02E03 简英双语.ass","lang":{"desc":"中英"}}]}}`)
	})
	var serverURL string
	mux.HandleFunc("/v1/sub/detail", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("id") != "42" {
			t.Error("detail ID")
		}
		if r.Header.Get("Authorization") != "Bearer "+testKey {
			t.Error("detail auth")
		}
		jsonReply(t, w, `{"status":"0","sub":{"subs":{"id":"42","filename":"test.srt","filelist":{"f":"file.srt","url":"`+serverURL+`/files/42"}}}}`)
	})
	mux.HandleFunc("/files/42", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("credential leaked to file request")
		}
		fileReply(t, w)
	})
	client, server := mockClient(t, mux, nil)
	serverURL = server.URL
	item := searchOne(t, client, ASSRT, Query{Keyword: "剧集 S02E03"})
	if item.ID != "42" || item.Language != "中英双语" || item.Format != "ASS" || item.Season != 2 || item.Episode != 3 || item.DownloadURL != "assrt-api:42" {
		t.Fatalf("candidate: %+v", item)
	}
	assertDownload(t, client, item)
}

func TestASSRTRejectsInvalidResponses(t *testing.T) {
	for _, body := range []string{`{}`, `{"status":100,"message":"invalid token"}`, `{"status":0,"sub":{}}`, `{"status":0,"subs":[{}]}`, `not json`} {
		t.Run(body, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/v1/sub/search", func(w http.ResponseWriter, r *http.Request) { jsonReply(t, w, body) })
			client, _ := mockClient(t, mux, nil)
			if _, err := client.Search(context.Background(), ASSRT, Query{Keyword: "test"}); !errors.Is(err, ErrProtocol) {
				t.Fatalf("expected protocol error, got %v", err)
			}
		})
	}
}

func TestASSRTMissingDetailLink(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sub/detail", func(w http.ResponseWriter, r *http.Request) { jsonReply(t, w, `{"status":0,"subs":[]}`) })
	client, _ := mockClient(t, mux, nil)
	if _, err := client.Download(context.Background(), Candidate{Provider: ASSRT, ID: "42"}); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
}
