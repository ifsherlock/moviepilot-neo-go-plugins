package online

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestSubtitleCatOriginalAndExistingTranslations(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/index.php", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("search") != "Series & Friends" {
			t.Error("search escaping")
		}
		htmlReply(t, w, `<html><table class='table sub-table'><tr><th>Name</th><th>Language</th></tr><tr><td><a href='/subs/123/Series.S01E02.html'>Series &amp; Friends S01E02</a> (translated from English)</td><td>Chinese translations: 30</td></tr></table></html>`)
	})
	mux.HandleFunc("/subs/123/Series.S01E02.html", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("must not request a new translation")
		}
		htmlReply(t, w, `<html><a onclick="translate_from_server_folder('en', 'Series.S01E02-orig.srt', '/subs/123/');">Original</a><a id='download_zh-CN' href='Series.S01E02-zh-CN.srt'>简体</a><a id='download_zh-TW'>No file</a></html>`)
	})
	for _, name := range []string{"orig", "zh-CN"} {
		mux.HandleFunc("/subs/123/Series.S01E02-"+name+".srt", func(w http.ResponseWriter, r *http.Request) { fileReply(t, w) })
	}
	client, _ := mockClient(t, mux, func(cfg *Config) { cfg.SubtitleCat.IncludeTranslations = true })
	items, err := client.Search(context.Background(), SubtitleCat, Query{Keyword: "Series & Friends", MediaType: "tv", Season: 1, Episode: 2})
	if err != nil || len(items) != 2 {
		t.Fatalf("search: %+v %v", items, err)
	}
	if items[0].Language != "English" || items[0].TranslationSource != "original_upload" || items[1].Language != "zh-CN" || items[1].TranslationSource != "site_translation" {
		t.Fatalf("language evidence: %+v", items)
	}
	for _, item := range items {
		assertDownload(t, client, item)
	}
}

func TestSubtitleCatDoesNotInferLanguageFromOtherCells(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/index.php", func(w http.ResponseWriter, r *http.Request) {
		htmlReply(t, w, `<table class=sub-table><tr><td><a href=/subs/3/Movie.html>Movie</a></td><td>Translated from Chinese; 100 languages</td></tr></table>`)
	})
	client, _ := mockClient(t, mux, nil)
	item := searchOne(t, client, SubtitleCat, Query{Keyword: "Movie"})
	if item.Language != "Unknown" || item.Format != "SRT" {
		t.Fatalf("invented language: %+v", item)
	}
}

func TestSubtitleCatStructureAndURLValidation(t *testing.T) {
	for _, page := range []string{
		`<html>Site changed</html>`,
		`<table class='sub-table'><tr><td>Unexpected layout</td></tr></table>`,
		`<table class='sub-table'><tr><td><a href='https://foreign.invalid/subs/1/a.html'>Movie</a></td></tr></table>`,
		`<table class='sub-table'><tr><td><a href='/subs/1/%2e%2e.html?token=1'>Movie</a></td></tr></table>`,
	} {
		t.Run(page, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/index.php", func(w http.ResponseWriter, r *http.Request) { htmlReply(t, w, page) })
			client, _ := mockClient(t, mux, nil)
			if _, err := client.Search(context.Background(), SubtitleCat, Query{Keyword: "Movie"}); !errors.Is(err, ErrProtocol) {
				t.Fatal(err)
			}
		})
	}
}

func TestSubtitleCatOriginalNeedsActualPageEvidence(t *testing.T) {
	for _, detail := range []string{
		`<a href='wrong-orig.srt'>wrong original</a>`,
		`<a id='download_zh-CN' href='Movie-zh-CN.srt'>Chinese only</a>`,
		`<html>download links removed</html>`,
	} {
		t.Run(detail, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/subs/1/Movie.html", func(w http.ResponseWriter, r *http.Request) { htmlReply(t, w, detail) })
			client, server := mockClient(t, mux, nil)
			page := server.URL + "/subs/1/Movie.html"
			item := Candidate{Provider: SubtitleCat, ID: "id", PageURL: page, DownloadURL: "subtitlecat-original:" + page}
			if _, err := client.Download(context.Background(), item); !errors.Is(err, ErrProtocol) {
				t.Fatal(err)
			}
		})
	}
}

func TestSubtitleCatRejectsTranslationSubstitution(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/subs/1/Movie.html", func(w http.ResponseWriter, r *http.Request) {
		htmlReply(t, w, `<a id='download_zh-CN' href='Other-zh-CN.srt'>Wrong movie</a>`)
	})
	client, server := mockClient(t, mux, func(cfg *Config) { cfg.SubtitleCat.IncludeTranslations = true })
	page := server.URL + "/subs/1/Movie.html"
	_, err := client.Download(context.Background(), Candidate{Provider: SubtitleCat, ID: "id", PageURL: page, DownloadURL: "subtitlecat-zh-CN:" + page})
	if !errors.Is(err, ErrProtocol) || strings.Contains(err.Error(), "Other") {
		t.Fatal(err)
	}
}
