package curecore

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

const counts = `{"123":{"seasons":[{"season_number":1,"episode_count":12},{"season_number":2,"episode_count":12}]}}`
const partial = `{"123":{"seasons":[{"season_number":1,"episode_count":12},{"season_number":2,"episode_count":12,"include":[{"order":1,"season_number":1,"episode_number":13,"count":2}]}]}}`

func TestOfflineDoesNotInventSourceSeasons(t *testing.T) {
	e, err := newEngine(Options{Rules: json.RawMessage(counts)}, roundTrip(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected network call")
		return nil, errors.New("offline")
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	for _, id := range []int{123, 456} {
		if _, err := e.Resolve(t.Context(), id); !errors.Is(err, ErrTMDBKeyRequired) {
			t.Fatalf("id=%d: %v", id, err)
		}
	}
	if err := e.UpdateRules(json.RawMessage(partial)); err != nil {
		t.Fatal(err)
	}
	if err := e.UpdateRules(json.RawMessage(`{"123":{"seasons":[null]}}`)); err == nil {
		t.Fatal("accepted nil season")
	}
	m, err := e.Resolve(t.Context(), 123)
	if err != nil || m.Source != "curetmdb" || len(m.Episodes) != 2 || m.SeasonCounts[1] != 12 || m.SeasonCounts[2] != 12 {
		t.Fatalf("%+v %v", m, err)
	}
	for i, ep := range m.Episodes {
		want := Episode{SourceTMDBID: 123, SourceType: "tv", SourceSeason: 1, SourceEpisode: 13 + i, Season: 2, Episode: 1 + i}
		if ep != want {
			t.Fatalf("unexpected mapping: %+v", ep)
		}
	}
}

func TestMergeAndSeparateReferences(t *testing.T) {
	raw, err := MergeRules([]json.RawMessage{nil, []byte("[ ]"), []byte("{}"), []byte(counts), []byte(`{
 "123":{"seasons":[{"season_number":0,"episode_count":3,"include":[
 {"order":3,"tmdbid":999},{"order":2,"season_number":0,"episode_number":4,"tmdbid":456},
 {"order":1,"season_number":0,"episode_number":4}]}]},"456":{"seasons":[{"season_number":1,"episode_count":1}]}}`)})
	if err != nil || CountRules(raw) != 2 {
		t.Fatalf("%s %v", raw, err)
	}
	e, err := New(Options{Rules: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	m, err := e.Resolve(t.Context(), 123)
	if err != nil || len(m.SeasonCounts) != 1 || len(m.Episodes) != 1 || m.Episodes[0].SourceSeason != 0 || m.Episodes[0].SourceEpisode != 4 || len(m.References) != 2 || m.References[0].SourceTMDBID != 456 || m.References[1].SourceType != "movie" || m.References[1].SourceEpisode != 999 || m.References[1].SourceSeason != -1 {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestInvalidRules(t *testing.T) {
	for _, value := range []string{"null", "[1]", `{"abc":{}}`, `{"123":{"seasons":[{"episode_count":1}]}}`, `{"123":{"seasons":[{"season_number":null,"episode_count":1}]}}`, `{"123":{"seasons":[{"season_number":1,"episode_count":999999999}]}}`} {
		if ValidateRules([]byte(value)) == nil {
			t.Errorf("accepted %s", value)
		}
	}
	for _, item := range []string{"null", `{"order":1,"season_number":1}`, `{"order":1,"tmdbid":42,"count":2}`, `{"order":1,"tmdbid":42},{"order":1,"tmdbid":43}`, `{"order":1,"season_number":1,"episode_number":2,"count":2},{"order":3,"season_number":1,"episode_number":3}`} {
		if ValidateRules([]byte(`{"123":{"seasons":[{"season_number":1,"episode_count":3,"include":[`+item+`]}]}}`)) == nil {
			t.Errorf("accepted %s", item)
		}
	}
}
