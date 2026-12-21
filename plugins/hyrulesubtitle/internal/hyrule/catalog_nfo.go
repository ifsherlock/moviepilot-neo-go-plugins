package hyrule

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"path"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

type catalogNFO struct {
	XMLName   xml.Name
	Title     string `xml:"title"`
	Name      string `xml:"name"`
	ShowTitle string `xml:"showtitle"`
	Year      string `xml:"year"`
	Premiered string `xml:"premiered"`
	Season    *int   `xml:"season"`
	Episode   *int   `xml:"episode"`
	TMDBID    int    `xml:"tmdbid"`
	UniqueIDs []struct {
		Type  string `xml:"type,attr"`
		Value string `xml:",chardata"`
	} `xml:"uniqueid"`
	Thumbs []struct {
		Aspect string `xml:"aspect,attr"`
		Value  string `xml:",chardata"`
	} `xml:"thumb"`
	ArtPoster string `xml:"art>poster"`
	Poster    string `xml:"poster"`
}

func catalogPoster(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return ""
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	return u.String()
}

func catalogNFOEntry(entries []pluginsdk.StorageEntry, name string) (pluginsdk.StorageEntry, bool) {
	for _, entry := range entries {
		if !entry.IsDir && strings.EqualFold(entry.Name, name) {
			return entry, true
		}
	}
	return pluginsdk.StorageEntry{}, false
}

func (b *catalogBuilder) readNFO(ctx context.Context, root catalogRoot, entry pluginsdk.StorageEntry) (catalogNFO, error) {
	key := catalogPathKey(root.Storage, entry.Path)
	if nfo, ok := b.nfos[key]; ok {
		return nfo, nil
	}
	if entry.Size > catalogMaxNFOBytes {
		return catalogNFO{}, fmt.Errorf("NFO 超过 1MiB: %s", entry.Path)
	}
	response, err := b.host.ReadStorageStream(ctx, root.Storage, entry.Path, entry.PickCode, "")
	if err != nil {
		return catalogNFO{}, fmt.Errorf("读取 NFO %s: %w", entry.Path, err)
	}
	if response == nil || response.Body == nil {
		return catalogNFO{}, fmt.Errorf("NFO 流响应为空: %s", entry.Path)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return catalogNFO{}, errors.Join(fmt.Errorf("读取 NFO HTTP %d: %s", response.StatusCode, entry.Path), response.Body.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(response.Body, catalogMaxNFOBytes+1))
	if err := errors.Join(readErr, response.Body.Close(), ctx.Err()); err != nil {
		return catalogNFO{}, err
	}
	if len(data) > catalogMaxNFOBytes {
		return catalogNFO{}, fmt.Errorf("NFO 超过 1MiB: %s", entry.Path)
	}
	var nfo catalogNFO
	if err := xml.NewDecoder(bytes.NewReader(data)).Decode(&nfo); err != nil {
		return catalogNFO{}, fmt.Errorf("NFO XML 损坏 %s: %w", entry.Path, err)
	}
	nfo.Title, nfo.ShowTitle, nfo.Year = strings.TrimSpace(nfo.Title), strings.TrimSpace(nfo.ShowTitle), strings.TrimSpace(nfo.Year)
	if nfo.Title == "" {
		nfo.Title = strings.TrimSpace(nfo.Name)
	}
	if nfo.Year == "" && len(nfo.Premiered) >= 4 {
		nfo.Year = nfo.Premiered[:4]
	}
	if nfo.TMDBID == 0 {
		for _, id := range nfo.UniqueIDs {
			if strings.EqualFold(id.Type, "tmdb") || strings.EqualFold(id.Type, "themoviedb") {
				nfo.TMDBID = catalogNumber(id.Value)
				break
			}
		}
	}
	poster := catalogPoster(nfo.ArtPoster)
	if poster == "" {
		poster = catalogPoster(nfo.Poster)
	}
	for _, thumb := range nfo.Thumbs {
		if strings.EqualFold(thumb.Aspect, "poster") && catalogPoster(thumb.Value) != "" {
			poster = catalogPoster(thumb.Value)
			break
		}
		if poster == "" && thumb.Aspect == "" {
			poster = catalogPoster(thumb.Value)
		}
	}
	nfo.Poster = poster
	b.nfos[key] = nfo
	return nfo, nil
}

func (b *catalogBuilder) showMetadata(ctx context.Context, root catalogRoot, dir string) (catalogNFO, error) {
	var chain []string
	var show catalogNFO
	for current := dir; ; current = path.Dir(current) {
		key := catalogPathKey(root.Storage, root.Path+"\x00"+current)
		if cached, ok := b.shows[key]; ok {
			show = cached
			break
		}
		chain = append(chain, current)
		if current == root.Path {
			break
		}
		if len(chain) > catalogMaxDepth || !catalogWithin(path.Dir(current), root.Path) {
			return catalogNFO{}, fmt.Errorf("NFO 查找超出媒体根目录或深度限制")
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		current := chain[i]
		entries, err := b.readDir(ctx, root, current)
		if err != nil {
			return catalogNFO{}, err
		}
		if entry, ok := catalogNFOEntry(entries, "tvshow.nfo"); ok {
			show, err = b.readNFO(ctx, root, entry)
			if err != nil {
				return catalogNFO{}, err
			}
			show.XMLName.Local = "tvshow"
		}
		if entry, ok := catalogNFOEntry(entries, "season.nfo"); ok {
			season, err := b.readNFO(ctx, root, entry)
			if err != nil {
				return catalogNFO{}, err
			}
			if season.Season != nil {
				show.Season = season.Season
			}
		}
		b.shows[catalogPathKey(root.Storage, root.Path+"\x00"+current)] = show
	}
	return show, nil
}

func applyCatalogNFO(media *contract.Media, nfo catalogNFO, rename bool) {
	kind := strings.ToLower(nfo.XMLName.Local)
	if kind == "tvshow" || kind == "episodedetails" {
		media.Type = "tv"
	}
	title := nfo.Title
	if kind == "episodedetails" {
		title = nfo.ShowTitle
	}
	if rename && title != "" {
		media.Title = title
	}
	if media.Year == "" {
		media.Year = nfo.Year
	}
	// Episode IDs identify an episode, never the series card.
	if media.TMDBID == 0 && kind != "episodedetails" {
		media.TMDBID = nfo.TMDBID
	}
	if nfo.Season != nil {
		media.Season = *nfo.Season
	}
	if nfo.Episode != nil {
		media.Episode = *nfo.Episode
	}
}

func (b *catalogBuilder) enrich(ctx context.Context, root catalogRoot, entries []pluginsdk.StorageEntry, media *contract.Media, show catalogNFO, rename bool) (string, error) {
	applyCatalogNFO(media, show, rename)
	stem := strings.TrimSuffix(path.Base(media.Path), path.Ext(media.Path))
	entry, ok := catalogNFOEntry(entries, stem+".nfo")
	if !ok && media.Type != "tv" {
		entry, ok = catalogNFOEntry(entries, "movie.nfo")
	}
	if !ok {
		return b.metadataPoster(ctx, *media, show.Poster)
	}
	direct, err := b.readNFO(ctx, root, entry)
	if err != nil {
		return "", err
	}
	applyCatalogNFO(media, direct, rename && show.Title == "")
	if show.Poster != "" {
		return show.Poster, nil
	}
	return b.metadataPoster(ctx, *media, direct.Poster)
}

type catalogMetadataBridge interface {
	GetTMDBMetadata(context.Context, string, int, string) (*pluginsdk.TMDBMetadataResponse, error)
}

func (b *catalogBuilder) metadataPoster(ctx context.Context, media contract.Media, poster string) (string, error) {
	if poster = catalogPoster(poster); poster != "" || media.TMDBID <= 0 {
		return poster, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	kind := catalogMediaType(media.Type)
	if kind == "" {
		return "", nil
	}
	// Storage NFO keys contain a NUL separator; this namespace cannot collide.
	// Keeping empty results also prevents one lookup for every episode/version.
	key := fmt.Sprintf("tmdb-poster:%s:%d", kind, media.TMDBID)
	if cached, ok := b.nfos[key]; ok {
		return cached.Poster, nil
	}
	bridge, ok := b.host.(catalogMetadataBridge)
	if !ok {
		return "", fmt.Errorf("宿主未提供 GetTMDBMetadata 元数据能力")
	}
	metadata, err := bridge.GetTMDBMetadata(ctx, kind, media.TMDBID, "")
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if err != nil || metadata == nil {
		if err == nil {
			err = errors.New("海报元数据响应为空")
		}
		slog.WarnContext(ctx, "读取宿主海报元数据失败", "media_type", kind, "tmdb_id", media.TMDBID, "error", err)
		b.nfos[key] = catalogNFO{}
		return "", nil
	}
	poster = catalogPoster(metadata.PosterPath)
	if poster == "" {
		// TMDB's official poster_path is a single leading-slash image name.
		// Construct the public URL without downloading the image in the plugin.
		raw := strings.TrimSpace(metadata.PosterPath)
		if strings.HasPrefix(raw, "/") && path.Base(raw) == strings.TrimPrefix(raw, "/") {
			poster = catalogPoster("https://image.tmdb.org/t/p/w500" + raw)
		}
	}
	b.nfos[key] = catalogNFO{Poster: poster}
	return poster, nil
}
