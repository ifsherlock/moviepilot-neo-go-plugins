package hyrule

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

// Existing SDK fixtures have no metadata artwork unless explicitly supplied.
func (b *catalogTestBridge) GetTMDBMetadata(ctx context.Context, kind string, id int, language string) (*pluginsdk.TMDBMetadataResponse, error) {
	return &pluginsdk.TMDBMetadataResponse{MediaType: kind, TMDBID: id}, ctx.Err()
}

type catalogPosterBridge struct {
	*catalogTestBridge
	posters     map[string]string
	lookups     map[string]int
	err         error
	nilResponse bool
	cancel      context.CancelFunc
}

func (b *catalogPosterBridge) GetTMDBMetadata(ctx context.Context, kind string, id int, _ string) (*pluginsdk.TMDBMetadataResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s:%d", kind, id)
	b.lookups[key]++
	if b.cancel != nil {
		b.cancel()
	}
	if b.err != nil {
		return nil, b.err
	}
	if b.nilResponse {
		return nil, nil
	}
	return &pluginsdk.TMDBMetadataResponse{MediaType: kind, TMDBID: id, PosterPath: b.posters[key]}, nil
}

func newCatalogPosterBridge() *catalogPosterBridge {
	return &catalogPosterBridge{catalogTestBridge: newCatalogBridge(), posters: make(map[string]string), lookups: make(map[string]int)}
}

func TestCatalogNFOMissingThumbUsesHostMetadataOncePerMovieOrShow(t *testing.T) {
	b := newCatalogPosterBridge()
	b.add("local", "/media/Matrix/movie.nfo", []byte(`<movie><title>The Matrix</title><year>1999</year><uniqueid type="tmdb">603</uniqueid></movie>`))
	b.add("local", "/media/Matrix/Matrix.1999.1080p.mkv", []byte("video"))
	b.add("local", "/media/Matrix/Matrix.1999.2160p.mkv", []byte("video"))
	b.add("local", "/media/Matrix/poster.jpg", []byte("local artwork"))
	b.add("local", "/media/BreakingBad/tvshow.nfo", []byte(`<tvshow><title>Breaking Bad</title><year>2008</year><uniqueid type="tmdb">1396</uniqueid></tvshow>`))
	for _, episode := range []string{"S01E01", "S01E02"} {
		b.add("local", "/media/BreakingBad/Season 01/BreakingBad."+episode+".mkv", []byte("video"))
	}
	b.add("local", "/media/BreakingBad/poster.jpg", []byte("local artwork"))
	b.posters["movie:603"] = "/matrix.jpg"
	b.posters["tv:1396"] = "https://images.example/breakingbad.jpg"
	snapshot, err := rebuildCatalog(context.Background(), b, filepath.Join(t.TempDir(), "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	groups := groupCatalog(snapshot.Records)
	if len(groups) != 2 {
		t.Fatalf("groups: %+v", groups)
	}
	want := map[string]string{"tmdb:movie:603": "https://image.tmdb.org/t/p/w500/matrix.jpg", "tmdb:tv:1396": "https://images.example/breakingbad.jpg"}
	for _, group := range groups {
		if group.Media.Poster != want[group.Media.ID] || group.Media.TargetCount != 2 {
			t.Fatalf("missing artwork: %+v", group.Media)
		}
	}
	if len(b.lookups) != 2 || b.lookups["movie:603"] != 1 || b.lookups["tv:1396"] != 1 {
		t.Fatalf("lookups per episode/version: %v", b.lookups)
	}
	for _, call := range b.calls {
		if strings.HasSuffix(call, "poster.jpg") {
			t.Fatalf("local artwork was read: %s", call)
		}
	}
}

func TestCatalogNFOPosterSkipsHostLookupAndMissingIDStaysEmpty(t *testing.T) {
	tests := []struct{ name, nfo, want string }{
		{"nfo-poster", `<movie><title>Film</title><tmdbid>603</tmdbid><thumb aspect="poster">https://nfo.example/poster.jpg</thumb></movie>`, "https://nfo.example/poster.jpg"},
		{"no-id", `<movie><title>Film</title></movie>`, ""},
		{"episode-id", `<episodedetails><showtitle>Show</showtitle><tmdbid>999</tmdbid></episodedetails>`, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := newCatalogPosterBridge()
			b.err = errors.New("must not call metadata")
			b.add("local", "/media/Film.mkv", []byte("video"))
			b.add("local", "/media/Film.nfo", []byte(test.nfo))
			snapshot, err := rebuildCatalog(context.Background(), b, filepath.Join(t.TempDir(), "catalog.json"))
			if err != nil {
				t.Fatal(err)
			}
			if len(snapshot.Records) != 1 || snapshot.Records[0].Poster != test.want || len(b.lookups) != 0 {
				t.Fatalf("records=%+v calls=%v", snapshot.Records, b.lookups)
			}
		})
	}
}

func TestCatalogHostPosterCacheSeparatesTypeAndCachesMissingArtwork(t *testing.T) {
	b := newCatalogPosterBridge()
	b.posters["movie:1"] = "https://images.example/movie.jpg"
	builder := &catalogBuilder{host: b, nfos: make(map[string]catalogNFO)}
	for i := 0; i < 2; i++ {
		for _, kind := range []string{"movie", "tv"} {
			got, err := builder.metadataPoster(context.Background(), contract.Media{Type: kind, TMDBID: 1}, "")
			if err != nil {
				t.Fatal(err)
			}
			if kind == "movie" && got != b.posters["movie:1"] || kind == "tv" && got != "" {
				t.Fatalf("%s poster=%q", kind, got)
			}
		}
	}
	if b.lookups["movie:1"] != 1 || b.lookups["tv:1"] != 1 {
		t.Fatal(b.lookups)
	}
}

func TestCatalogHostMetadataFailureKeepsMediaAndLooksUpOnce(t *testing.T) {
	for _, test := range []struct {
		name, reason string
		err          error
		nilResponse  bool
	}{
		{name: "sdk-error", reason: "host metadata unavailable", err: errors.New("host metadata unavailable")},
		{name: "nil-response", reason: "海报元数据响应为空", nilResponse: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			b := newCatalogPosterBridge()
			b.err, b.nilResponse = test.err, test.nilResponse
			b.add("local", "/media/Matrix/movie.nfo", []byte(`<movie><title>The Matrix</title><tmdbid>603</tmdbid></movie>`))
			for _, version := range []string{"1080p", "2160p"} {
				b.add("local", "/media/Matrix/Matrix."+version+".mkv", []byte("video"))
			}
			b.add("local", "/media/BreakingBad/tvshow.nfo", []byte(`<tvshow><title>Breaking Bad</title><tmdbid>1396</tmdbid></tvshow>`))
			for _, episode := range []string{"S01E01", "S01E02"} {
				b.add("local", "/media/BreakingBad/Season 01/BreakingBad."+episode+".mkv", []byte("video"))
			}
			snapshot, err := rebuildCatalog(context.Background(), b, filepath.Join(t.TempDir(), "catalog.json"))
			if err != nil {
				t.Fatalf("optional poster blocked catalog: %v", err)
			}
			groups := groupCatalog(snapshot.Records)
			if len(snapshot.Records) != 4 || len(groups) != 2 {
				t.Fatalf("missing media: records=%+v groups=%+v", snapshot.Records, groups)
			}
			for _, group := range groups {
				if group.Media.Poster != "" || group.Media.TargetCount != 2 || len(group.Targets) != 2 {
					t.Fatalf("missing targets or fabricated poster: %+v", group)
				}
			}
			if len(b.lookups) != 2 || b.lookups["movie:603"] != 1 || b.lookups["tv:1396"] != 1 {
				t.Fatalf("repeated failed lookups: %v", b.lookups)
			}
			log := logs.String()
			for _, want := range []string{test.reason, "media_type=movie", "tmdb_id=603", "media_type=tv", "tmdb_id=1396"} {
				if !strings.Contains(log, want) {
					t.Fatalf("warning missing %q: %s", want, log)
				}
			}
			if strings.Count(log, "level=WARN") != 2 {
				t.Fatalf("expected one warning per media: %s", log)
			}
		})
	}
}

func TestCatalogHostMetadataCancellationAndMissingCapabilityAreExplicit(t *testing.T) {
	media := contract.Media{Type: "movie", TMDBID: 603}
	for _, duringLookup := range []bool{false, true} {
		t.Run(fmt.Sprintf("during-lookup=%t", duringLookup), func(t *testing.T) {
			b := newCatalogPosterBridge()
			b.err = errors.New("interrupted metadata request")
			builder := &catalogBuilder{host: b, nfos: make(map[string]catalogNFO)}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if duringLookup {
				b.cancel = cancel
			} else {
				cancel()
			}
			if _, err := builder.metadataPoster(ctx, media, ""); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel hidden: %v", err)
			}
			if len(builder.nfos) != 0 {
				t.Fatalf("cancellation cached as missing artwork: %+v", builder.nfos)
			}
		})
	}
	builder := &catalogBuilder{host: struct{ catalogBridge }{newCatalogBridge()}, nfos: make(map[string]catalogNFO)}
	if _, err := builder.metadataPoster(context.Background(), media, ""); err == nil {
		t.Fatal("missing SDK capability hidden")
	}
}

func TestCatalogHostPosterRejectsUnsafeMetadataURLs(t *testing.T) {
	for _, raw := range []string{"file:///private/poster.jpg", "/private/poster.jpg", "//evil.example/poster.jpg", "https://user:password@example.com/p.jpg", "javascript:alert(1)"} {
		t.Run(raw, func(t *testing.T) {
			b := newCatalogPosterBridge()
			b.posters["movie:1"] = raw
			builder := &catalogBuilder{host: b, nfos: make(map[string]catalogNFO)}
			got, err := builder.metadataPoster(context.Background(), contract.Media{Type: "movie", TMDBID: 1}, "")
			if err != nil || got != "" {
				t.Fatalf("unsafe poster=%q err=%v", got, err)
			}
		})
	}
}
