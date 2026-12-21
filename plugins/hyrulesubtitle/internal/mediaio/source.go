// Package mediaio makes host-authorized media seekable by external media tools.
package mediaio

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

// StorageReader is implemented by the official host client.
type StorageReader interface {
	ReadStorageStream(context.Context, string, string, string, string) (*http.Response, error)
}

// Source exposes one authorized file on loopback for ffmpeg and ffprobe.
type Source struct {
	URL      string
	server   *http.Server
	done     chan error
	once     sync.Once
	stop     func() bool
	closeErr error
}

// OpenURL forwards Range requests without buffering the video or exposing credentials.
func OpenURL(ctx context.Context, reader StorageReader, media contract.Media) (*Source, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("创建媒体流入口: %w", err)
	}
	token := rand.Text()
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+token {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		response, err := reader.ReadStorageStream(r.Context(), media.Storage, media.Path, media.PickCode, r.Header.Get("Range"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer response.Body.Close()
		for _, key := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
			if value := response.Header.Get(key); value != "" {
				w.Header().Set(key, value)
			}
		}
		w.WriteHeader(response.StatusCode)
		if r.Method == http.MethodHead {
			return
		}
		if _, err := io.Copy(w, response.Body); err != nil && r.Context().Err() == nil {
			slog.Warn("媒体流传输失败", "error", err)
		}
	})
	source := &Source{URL: "http://" + listener.Addr().String() + "/" + token, server: server, done: make(chan error, 1)}
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		source.done <- err
	}()
	source.stop = context.AfterFunc(ctx, func() {
		if err := server.Close(); err != nil {
			slog.Error("关闭媒体流入口失败", "error", err)
		}
	})
	return source, nil
}

// Close releases the listener and every active upstream request.
func (s *Source) Close() error {
	s.once.Do(func() {
		s.stop()
		if err := s.server.Close(); err != nil {
			s.closeErr = err
		}
		if err := <-s.done; err != nil {
			s.closeErr = errors.Join(s.closeErr, err)
		}
	})
	return s.closeErr
}
