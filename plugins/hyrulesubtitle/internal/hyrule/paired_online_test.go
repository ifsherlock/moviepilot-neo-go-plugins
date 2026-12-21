package hyrule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func TestPairedOnlineAndAutoWriteBothFiles(t *testing.T) {
	for _, flow := range []string{"online", "auto"} {
		t.Run(flow, func(t *testing.T) {
			s, b := newPairedService(t, nil)
			candidate := pairedProvider(t, s, pairedZIP(t))
			raw, err := json.Marshal(OnlineRequest{Candidate: candidate, Media: pairedMedia, Language: "chs"})
			if err != nil {
				t.Fatal(err)
			}
			job := jobqueue.Job{ID: "paired-" + flow, Payload: raw}
			var result json.RawMessage
			if flow == "online" {
				result, err = s.writeOnline(context.Background(), job, pairedReport)
			} else {
				result, err = s.autoProcess(context.Background(), job, pairedMedia, pairedReport)
			}
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Writes []host.WriteRecord `json:"writes"`
			}
			if err = json.Unmarshal(result, &body); err != nil {
				t.Fatal(err)
			}
			if len(body.Writes) != 2 || b.writes != 2 {
				t.Fatalf("only one VobSub half written: %s, calls=%d", result, b.writes)
			}
			if !bytes.Equal(b.files["/media/Film.chs.default.idx"], pairedIDX) || !bytes.Equal(b.files["/media/Film.chs.default.sub"], pairedSUB) {
				t.Fatalf("pair naming/content mismatch: %#v", b.files)
			}
			for _, rec := range body.Writes {
				if rec.State != "written" || rec.Backup != "" {
					t.Fatalf("bad write result: %#v", rec)
				}
			}
		})
	}
}

func TestPairedGroupSelectionMatchesWholeSeasonEpisode(t *testing.T) {
	assets := pairedAssets(t, "Show.S01E02.chs")
	assets = append(assets, pairedAssets(t, "Show.S02E02.chs")...)
	assets[2].Language = subtitle.Language{Suffix: "und"}
	group, err := chooseAssetGroup(assets, contract.Media{Path: "/media/Show.S02E02.mkv", Season: 2, Episode: 2}, "chs")
	if err != nil {
		t.Fatal(err)
	}
	if len(group) != 2 || group[0].Format != subtitle.VobSubIndex || group[1].Format != subtitle.VobSub || group[0].Season != 2 || group[1].Season != 2 {
		t.Fatalf("wrong group: %#v", group)
	}
	if group[0].Language.Suffix != "chs" || assets[2].Language.Suffix != "und" {
		t.Fatal("group language differs or source mutated")
	}
	if _, err = chooseAssetGroup(assets[:1], pairedMedia, ""); !errors.Is(err, subtitle.ErrMissingCompanion) {
		t.Fatal(err)
	}
	assets[3].Episode = 9
	assets[3].Episodes = []int{9}
	if _, err = chooseAssetGroup(assets, contract.Media{Path: "/media/Show.S02E02.mkv", Season: 2, Episode: 2}, "chs"); err == nil {
		t.Fatal("selected a conflicting half")
	}
}

func TestPairedWritePoliciesPreflightEntireGroup(t *testing.T) {
	for _, tc := range []struct {
		name, policy, existing string
		writes                 int
	}{
		{"skip idx exists", host.Skip, "/media/Film.chs.default.idx", 0},
		{"skip sub exists", host.Skip, "/media/Film.chs.default.sub", 0},
		{"variant sub exists", host.NewVariant, "/media/Film.chs.default.hyrule.sub", 0},
		{"new variant", host.NewVariant, "/media/Film.chs.default.idx", 2},
		{"backup replace", host.BackupReplace, "/media/Film.chs.default.idx", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, b := newPairedService(t, map[string][]byte{tc.existing: []byte("original")})
			s.cfg.OverwritePolicy = tc.policy
			records, err := s.writeAssetGroup(context.Background(), "policy", pairedMedia, pairedAssets(t, "Film.chs"), "", s.cfg, "test")
			if err != nil {
				t.Fatal(err)
			}
			if len(records) != 2 || b.writes != tc.writes {
				t.Fatalf("partial pair: %#v, writes=%d", records, b.writes)
			}
			if tc.writes == 0 {
				for _, rec := range records {
					if rec.State != "skipped" {
						t.Fatal(rec)
					}
				}
				if string(b.files[tc.existing]) != "original" || len(b.files) != 1 {
					t.Fatal("skip changed a half")
				}
			}
			if tc.policy == host.NewVariant {
				for _, rec := range records {
					if !strings.Contains(rec.Path, ".hyrule.") {
						t.Fatal(rec.Path)
					}
				}
			}
		})
	}
}

func TestPairedOnlineRejectsBitmapTranslationAndAlignment(t *testing.T) {
	for _, translate := range []bool{true, false} {
		s, b := newPairedService(t, nil)
		candidate := pairedProvider(t, s, pairedZIP(t))
		payload, err := json.Marshal(OnlineRequest{Candidate: candidate, Media: pairedMedia, Translate: translate, Align: !translate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.writeOnline(context.Background(), jobqueue.Job{ID: "bitmap", Payload: payload}, pairedReport); !errors.Is(err, subtitle.ErrBitmapSubtitle) {
			t.Fatal(err)
		}
		if b.writes != 0 {
			t.Fatal("wrote only a half before failing")
		}
	}
}

func TestPairedWriteRejectsIncompleteAndReportsHostFailure(t *testing.T) {
	s, b := newPairedService(t, nil)
	assets := pairedAssets(t, "Film.chs")
	if _, err := s.writeAssetGroup(context.Background(), "missing", pairedMedia, assets[:1], "", s.cfg, "test"); !errors.Is(err, subtitle.ErrMissingCompanion) || b.writes != 0 {
		t.Fatalf("missing companion wrote a file: %v", err)
	}
	b.writeFailure = "/media/Film.chs.default.sub"
	records, err := s.writeAssetGroup(context.Background(), "failure", pairedMedia, assets, "", s.cfg, "test")
	if err == nil || !strings.Contains(err.Error(), "已完成1/2") || len(records) != 1 {
		t.Fatalf("host failure hidden: %#v %v", records, err)
	}
}

func TestPairedWriteUsesOneLanguageForBothDestinations(t *testing.T) {
	s, b := newPairedService(t, nil)
	assets := pairedAssets(t, "Film.chs")
	assets[1].Language = subtitle.Language{Suffix: "eng"}
	records, err := s.writeAssetGroup(context.Background(), "language", pairedMedia, assets, "", s.cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || !bytes.Equal(b.files["/media/Film.chs.default.idx"], pairedIDX) || !bytes.Equal(b.files["/media/Film.chs.default.sub"], pairedSUB) {
		t.Fatalf("mixed pair destinations: %#v", records)
	}
}
