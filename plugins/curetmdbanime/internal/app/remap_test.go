package app

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func intp(v int) *int { return &v }
func fixtureMapping() Mapping {
	m := Mapping{Source: "CureTMDb"}
	for e := 1; e <= 24; e++ {
		s, n := 1, e
		if e > 12 {
			s, n = 2, e-12
		}
		m.Episodes = append(m.Episodes, Episode{1, e, s, n, fmt.Sprintf("2025-01-%02d", e)})
	}
	return m
}

func TestRemapCoordinates(t *testing.T) {
	cfg := defaultState().Config
	tests := []struct {
		name    string
		item    pluginsdk.EpisodeRemapItem
		want    []pluginsdk.EpisodeRemapSegment
		updated bool
	}{
		{"single", pluginsdk.EpisodeRemapItem{BeginSeason: intp(1), BeginEpisode: intp(13)}, []pluginsdk.EpisodeRemapSegment{{Season: 2, Episodes: []int{1}}}, true},
		{"range", pluginsdk.EpisodeRemapItem{BeginSeason: intp(1), BeginEpisode: intp(13), EndEpisode: intp(15)}, []pluginsdk.EpisodeRemapSegment{{Season: 2, Episodes: []int{1, 2, 3}}}, true},
		{"sparse cross season", pluginsdk.EpisodeRemapItem{BeginSeason: intp(1), EpisodeList: []int{11, 13, 15}}, []pluginsdk.EpisodeRemapSegment{{Season: 1, Episodes: []int{11}}, {Season: 2, Episodes: []int{1, 3}}}, true},
		{"cross season pack", pluginsdk.EpisodeRemapItem{BeginSeason: intp(1), BeginEpisode: intp(11), EndEpisode: intp(14)}, []pluginsdk.EpisodeRemapSegment{{Season: 1, Episodes: []int{11, 12}}, {Season: 2, Episodes: []int{1, 2}}}, true},
		{"already remapped same raw title", pluginsdk.EpisodeRemapItem{Title: "Show S01E13", BeginSeason: intp(2), BeginEpisode: intp(1)}, []pluginsdk.EpisodeRemapSegment{{Season: 2, Episodes: []int{1}}}, true},
		{"already logical", pluginsdk.EpisodeRemapItem{Title: "Show S02E01", BeginSeason: intp(2), BeginEpisode: intp(1)}, []pluginsdk.EpisodeRemapSegment{}, false},
		{"identity", pluginsdk.EpisodeRemapItem{BeginSeason: intp(1), BeginEpisode: intp(3)}, []pluginsdk.EpisodeRemapSegment{{Season: 1, Episodes: []int{3}}}, false},
		{"unknown complete pack must not invent episodes", pluginsdk.EpisodeRemapItem{BeginSeason: intp(1), TotalEpisode: 24}, []pluginsdk.EpisodeRemapSegment{}, false},
		{"partial mapping cannot silently drop episodes", pluginsdk.EpisodeRemapItem{BeginSeason: intp(1), EpisodeList: []int{13, 99}}, []pluginsdk.EpisodeRemapSegment{}, false},
		{"respect user group", pluginsdk.EpisodeRemapItem{EpisodeGroup: "user-group", BeginSeason: intp(1), BeginEpisode: intp(13)}, []pluginsdk.EpisodeRemapSegment{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := decide(tt.item, fixtureMapping(), cfg)
			if got.Updated != tt.updated || !reflect.DeepEqual(got.Segments, tt.want) {
				t.Fatalf("got %+v, want updated=%v segments=%+v", got, tt.updated, tt.want)
			}
		})
	}
}

func TestAmbiguousSourceAndLogicalNumbering(t *testing.T) {
	m := fixtureMapping()
	m.Episodes = append(m.Episodes, Episode{2, 1, 3, 1, "2026-01-01"})
	item := pluginsdk.EpisodeRemapItem{BeginSeason: intp(2), BeginEpisode: intp(1), Title: "Show S02E01"}
	cfg := defaultState().Config
	if d := decide(item, m, cfg); d.Updated || len(d.Warnings) == 0 {
		t.Fatalf("ambiguous must be explicit: %+v", d)
	}
	item.PublishTime = "2026-01-02T12:00:00Z"
	if d := decide(item, m, cfg); !d.Updated || d.Segments[0].Season != 3 {
		t.Fatalf("publication evidence should select source: %+v", d)
	}
	item.PublishTime = ""
	cfg.NumberingMode = "source"
	if d := decide(item, m, cfg); !d.Updated || d.Segments[0].Season != 3 {
		t.Fatalf("explicit source choice: %+v", d)
	}
	cfg.NumberingMode = "logical"
	if d := decide(item, m, cfg); d.Updated {
		t.Fatal("logical must preserve input")
	}
}
