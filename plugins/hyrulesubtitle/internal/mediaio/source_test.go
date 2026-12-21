package mediaio

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

type fakeReader struct{}

func (fakeReader) ReadStorageStream(_ context.Context, storage, path, pickCode, requestedRange string) (*http.Response, error) {
	if storage != "local" || path != "/media/movie.mkv" {
		panic("file scope changed")
	}
	status := http.StatusOK
	data := "abcdef"
	headers := make(http.Header)
	headers.Set("Accept-Ranges", "bytes")
	if requestedRange == "bytes=2-3" {
		status = http.StatusPartialContent
		data = "cd"
		headers.Set("Content-Range", "bytes 2-3/6")
	}
	return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func TestMediaRangeAndScope(t *testing.T) {
	source, err := OpenURL(context.Background(), fakeReader{}, contract.Media{Path: "/media/movie.mkv", Storage: "local"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := source.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, tc := range []struct {
		name, method, path, rangeHeader, wantBody string
		wantStatus                                int
	}{
		{name: "whole", method: "GET", wantBody: "abcdef", wantStatus: 200},
		{name: "range", method: "GET", rangeHeader: "bytes=2-3", wantBody: "cd", wantStatus: 206},
		{name: "head", method: "HEAD", wantStatus: 200},
		{name: "wrong file", method: "GET", path: "/other", wantBody: "404 page not found\n", wantStatus: 404},
		{name: "write refused", method: "POST", wantStatus: 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := source.URL
			if tc.path != "" {
				parsed, err := url.Parse(target)
				if err != nil {
					t.Fatal(err)
				}
				parsed.Path = tc.path
				target = parsed.String()
			}
			req, err := http.NewRequest(tc.method, target, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Range", tc.rangeHeader)
			response, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != tc.wantStatus || string(body) != tc.wantBody {
				t.Fatalf("got status=%d body=%q", response.StatusCode, body)
			}
			if tc.rangeHeader != "" && response.Header.Get("Content-Range") != "bytes 2-3/6" {
				t.Fatal("range metadata lost")
			}
		})
	}
}

func TestCloseStopsSource(t *testing.T) {
	source, err := OpenURL(context.Background(), fakeReader{}, contract.Media{Path: "/media/movie.mkv", Storage: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	response, err := http.Get(source.URL)
	if err == nil {
		response.Body.Close()
		t.Fatal("listener survived Close")
	}
}
