package subtitle

import (
	"errors"
	"reflect"
	"testing"
)

func TestRealSeasonEpisodeNames(t *testing.T) {
	for _, tc := range []struct {
		name            string
		season, episode int
		episodes        []int
	}{
		{"Show.S01E02.chs.srt", 1, 2, []int{2}},
		{"Show.S02E03E04.ass", 2, 3, []int{3, 4}},
		{"Show.S02E03-E05.srt", 2, 3, []int{3, 4, 5}},
		{"Show.1x02.srt", 1, 2, []int{2}},
		{"Season 2/Episode 03.srt", 2, 3, []int{3}},
		{"第十二季/第三十一集.srt", 12, 31, []int{31}},
		{"Show.E02.srt", 0, 2, []int{2}},
		{"Movie.2026.1080p.srt", 0, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectEpisode(tc.name)
			if got.Season != tc.season || got.Episode != tc.episode || !reflect.DeepEqual(got.Episodes, tc.episodes) {
				t.Fatalf("got %#v", got)
			}
		})
	}
}

func TestMatchRejectsConflictsAndAmbiguity(t *testing.T) {
	targets := []Target{{Key: "a", Name: "Show.S01E02.mkv"}, {Key: "b", Name: "Show.S02E02.mkv"}}
	a := Asset{Season: 1, Episode: 2}
	got, e := MatchTarget(a, targets)
	if e != nil || got.Key != "a" {
		t.Fatalf("%#v %v", got, e)
	}
	a.Season = 3
	if _, e = MatchTarget(a, targets[:1]); !errors.Is(e, ErrNoMatch) {
		t.Fatal(e)
	}
	a.Season = 0
	if _, e = MatchTarget(a, targets); !errors.Is(e, ErrAmbiguousMatch) {
		t.Fatal(e)
	}
}

func TestBuildNames(t *testing.T) {
	for _, tc := range []struct {
		video, lang string
		format      Format
		def         bool
		want        string
	}{
		{`C:\media\Show.S01E02.strm`, "chs", SRT, true, "Show.S01E02.chs.default.srt"},
		{"Show.chs.default.srt", "zh-tw", ASS, false, "Show.cht.ass"},
		{"Show.chs.default.srt", "chs", SRT, true, "Show.chs.default.srt"},
		{"Show.mkv", "中日", VobSubIndex, true, "Show.chi&jp.default.idx"},
		{"Show.mkv", "中日", VobSub, true, "Show.chi&jp.default.sub"},
	} {
		got, e := BuildName(tc.video, tc.lang, tc.format, tc.def)
		if e != nil || got != tc.want {
			t.Fatalf("%q %v; want %q", got, e, tc.want)
		}
	}
	if _, err := BuildName("movie.mkv", "../../secret", SRT, false); !errors.Is(err, ErrInvalidLanguage) {
		t.Fatal(err)
	}
	if _, err := BuildName("CON.mkv", "chs", SRT, false); !errors.Is(err, ErrUnsafePath) {
		t.Fatal(err)
	}
}

func TestLanguageContract(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"Show.chs.srt", sampleSRT, "chs"},
		{"Show.[chs].srt", sampleSRT, "chs"},
		{"Show.chi&eng.ass", sampleASS, "chi&eng"},
		{"Show.zh-hant.srt", sampleSRT, "cht"},
		{"Show.srt", sampleSRT, "chi&eng"},
		{"Show.srt", "1\n00:00:01,000 --> 00:00:02,000\n繁體字幕\n", "cht"},
		{"Show.txt", "こんにちは世界", "jpn"},
		{"Show.txt", "안녕하세요", "kor"},
		{"Bengal.txt", "12345", "und"},
	} {
		got := DetectLanguage(tc.name, []byte(tc.text))
		if got.Suffix != tc.want {
			t.Fatalf("%s: %#v want %s", tc.name, got, tc.want)
		}
	}
	if got := DetectLanguage("x.sup", []byte{'P', 'G', 0xff}); got.Suffix != "und" {
		t.Fatal(got)
	}
}

func TestSimplificationProtectsMetadataAndInput(t *testing.T) {
	d, err := Parse("x.ass", []byte(sampleASS))
	if err != nil {
		t.Fatal(err)
	}
	s := d.Simplify()
	if s.Cues[0].Text != `{\fn繁體字型\b1}繁体`+"\nHello, world" {
		t.Fatalf("%q", s.Cues[0].Text)
	}
	if d.Cues[0].Text == s.Cues[0].Text {
		t.Fatal("input mutated")
	}
	if SimplifyText("繁體測試學習") != "繁体测试学习" {
		t.Fatal(SimplifyText("繁體測試學習"))
	}
	custom := NewSimplifier(map[string]string{"後": "后"}, map[string]string{"後臺": "后台", "後臺管理": "后台管理"})
	if custom.Text("後臺管理後") != "后台管理后" {
		t.Fatal("longest match lost")
	}
}
