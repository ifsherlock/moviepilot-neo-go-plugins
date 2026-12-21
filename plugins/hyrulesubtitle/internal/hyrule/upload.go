package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/archiveio"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 128<<20)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	defer r.MultipartForm.RemoveAll()
	var media []contract.Media
	if raw := r.FormValue("media"); raw != "" {
		if strings.HasPrefix(strings.TrimSpace(raw), "[") {
			if err := json.Unmarshal([]byte(raw), &media); err != nil {
				httpapi.Error(w, 400, err)
				return
			}
		} else {
			var m contract.Media
			if err := json.Unmarshal([]byte(raw), &m); err != nil {
				httpapi.Error(w, 400, err)
				return
			}
			media = []contract.Media{m}
		}
	}
	for _, m := range media {
		if err := contract.ValidateMedia(m); err != nil {
			httpapi.Error(w, 400, err)
			return
		}
	}
	var opts subtitle.Options
	if raw := r.FormValue("options"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &opts); err != nil {
			httpapi.Error(w, 400, err)
			return
		}
	}
	files := append(r.MultipartForm.File["files"], r.MultipartForm.File["file"]...)
	if len(files) == 0 || len(files) > 128 {
		httpapi.Error(w, 400, fmt.Errorf("请上传1至128个字幕或压缩包"))
		return
	}
	var assets []subtitle.Asset
	total := 0
	for _, header := range files {
		f, err := header.Open()
		if err != nil {
			httpapi.Error(w, 400, err)
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(f, (100<<20)+1))
		closeErr := f.Close()
		if readErr != nil {
			httpapi.Error(w, 400, readErr)
			return
		}
		if closeErr != nil {
			httpapi.Error(w, 500, closeErr)
			return
		}
		if len(data) > 100<<20 {
			httpapi.Error(w, 400, fmt.Errorf("单文件不能超过100MiB"))
			return
		}
		prepared, err := prepareFiles(r.Context(), header.Filename, data, opts)
		if err != nil {
			httpapi.Error(w, 400, fmt.Errorf("%s: %w", header.Filename, err))
			return
		}
		assets = append(assets, prepared...)
		for _, asset := range prepared {
			total += len(asset.Content)
		}
		if len(assets) > 100 || total > 80<<20 {
			httpapi.Error(w, 400, fmt.Errorf("一次最多100个字幕、解包后总计80MiB"))
			return
		}
	}
	if _, err := subtitle.PairVobSub(assets); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	session, err := s.newSession(media, assets)
	if err != nil {
		httpapi.Error(w, 500, err)
		return
	}
	httpapi.OK(w, session)
}

func prepareFiles(ctx context.Context, name string, data []byte, opts subtitle.Options) ([]subtitle.Asset, error) {
	switch strings.ToLower(path.Ext(name)) {
	case ".zip", ".rar", ".7z":
		return archiveio.Extract(ctx, name, data, opts)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a, err := subtitle.Prepare(name, data, opts)
	if err != nil {
		return nil, err
	}
	return []subtitle.Asset{a}, nil
}
