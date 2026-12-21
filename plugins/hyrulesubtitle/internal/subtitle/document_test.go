package subtitle

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

const sampleSRT = "1\n00:00:01,250 --> 00:00:03,500\n你好世界\nHello world\n\n2\n00:00:04,000 --> 00:00:05,000\n再见\n"
const sampleASS = `[Script Info]
Title: 測試
ScriptType: v4.00+
[V4+ Styles]
Format: Name, Fontname
Style: Default,繁體字型
[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:01.25,0:00:03.50,Default,,0,0,0,,{\fn繁體字型\b1}繁體\NHello, world
`

func TestASSRoundTripAndConversion(t *testing.T) {
	doc, err := Parse("Show.S01E02.ass", []byte(sampleASS))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Cues[0].Text != `{\fn繁體字型\b1}繁體`+"\nHello, world" {
		t.Fatalf("ASS newline lost: %q", doc.Cues[0].Text)
	}
	encoded, err := doc.Encode(ASS)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `繁體\NHello, world`) || !strings.Contains(string(encoded), "Style: Default,繁體字型") {
		t.Fatalf("styles or newline lost: %s", encoded)
	}
	again, err := Parse("x.ass", encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(doc.Cues, again.Cues) {
		t.Fatalf("cue round trip: %#v", again.Cues)
	}
	srt, err := doc.Encode(SRT)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(srt), "fn繁") || !strings.Contains(string(srt), "繁體\nHello, world") || !strings.Contains(string(srt), "00:00:01,250") {
		t.Fatalf("conversion: %s", srt)
	}
}

func TestTimedFormatsRoundTrip(t *testing.T) {
	doc, err := Parse("字幕.srt", []byte(sampleSRT))
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []Format{SRT, VTT, ASS, SSA, SBV, SAMI, TTML} {
		t.Run(string(format), func(t *testing.T) {
			data, e := doc.Encode(format)
			if e != nil {
				t.Fatal(e)
			}
			got, e := Parse("字幕"+format.Extension(), data)
			if e != nil {
				t.Fatalf("%v\n%s", e, data)
			}
			if len(got.Cues) != 2 || got.Cues[0].Start != 1250*time.Millisecond || got.Cues[0].End != 3500*time.Millisecond || plainDialogue(got.Cues[0].Text, format) != "你好世界\nHello world" {
				t.Fatalf("round trip %s: %#v", format, got.Cues)
			}
		})
	}
}

func TestVTTMetadata(t *testing.T) {
	text := "WEBVTT title\nLanguage: zh\n\nSTYLE\n::cue { color: lime; }\n\nNOTE author\ncomment\n\ncue-A\n00:01.250 --> 00:03.500 align:start position:20%\n你好\n"
	doc, err := Parse("x.vtt", []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	b, err := doc.Encode(VTT)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "cue-A\n") || !strings.Contains(string(b), "align:start position:20%") || !strings.Contains(string(b), "::cue") || !strings.Contains(string(b), "NOTE author") {
		t.Fatalf("metadata lost: %s", b)
	}
}

func TestPlainTextRequiresExplicitTiming(t *testing.T) {
	d, err := Parse("x.txt", []byte("第一行\n第二行"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Encode(SRT); !errors.Is(err, ErrInvalidTiming) {
		t.Fatal(err)
	}
	timed, err := d.AssignTiming(time.Second, 2*time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = timed.Encode(SRT); err != nil {
		t.Fatal(err)
	}
	if d.Cues[0].Start != 0 || timed.Cues[1].Start != 4*time.Second {
		t.Fatal("input mutated or timing wrong")
	}
}

func TestRejectBrokenTimingAndBitmap(t *testing.T) {
	for _, text := range []string{"1\n00:00:02,000 --> 00:00:01,000\ntext", "1\n00:61:02,000 --> 00:62:01,000\ntext"} {
		if _, err := Parse("x.srt", []byte(text)); !errors.Is(err, ErrInvalidTiming) {
			t.Fatalf("accepted invalid time: %v", err)
		}
	}
	if _, err := Parse("x.sup", []byte{'P', 'G', 0, 255}); !errors.Is(err, ErrBitmapSubtitle) {
		t.Fatal(err)
	}
}

func TestMicroDVDFrameRate(t *testing.T) {
	d, err := Parse("x.sub", []byte("{1}{1}25\n{25}{50}你好|再见"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Cues[0].Start != time.Second || d.Cues[0].End != 2*time.Second || d.Cues[0].Text != "你好\n再见" {
		t.Fatal(d)
	}
	if _, err = Parse("x.sub", []byte("{25}{50}hello")); !errors.Is(err, ErrInvalidTiming) {
		t.Fatal(err)
	}
	encoded, err := d.Encode(MicroDVD)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse("x.sub", encoded)
	if err != nil || !reflect.DeepEqual(d.Cues, again.Cues) {
		t.Fatalf("MicroDVD round trip: %#v %v", again, err)
	}
	a, err := Prepare("x.sub", []byte("{1}{1}25\n{25}{50}繁體|字幕"), Options{Simplify: true})
	if err != nil || !strings.Contains(string(a.Content), "繁体|字幕") {
		t.Fatalf("%s %v", a.Content, err)
	}
}

func TestSAMIAndTTMLRealInput(t *testing.T) {
	sami := `<SAMI><BODY><SYNC Start=1000><P Class=CHS>繁體<br>字幕<SYNC Start='2500'><P>&nbsp;</BODY></SAMI>`
	d, e := Parse("x.smi", []byte(sami))
	if e != nil {
		t.Fatal(e)
	}
	if d.Cues[0].Text != "繁體\n字幕" || d.Cues[0].End != 2500*time.Millisecond {
		t.Fatal(d)
	}
	ttml := `<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttp="http://www.w3.org/ns/ttml#parameter" ttp:frameRate="25"><body begin="1s"><div><p begin="00:00:00:05" dur="1500ms">你<span>好</span><br/>世界 &amp; hello</p></div></body></tt>`
	d, e = Parse("x.ttml", []byte(ttml))
	if e != nil {
		t.Fatal(e)
	}
	if d.Cues[0].Start != 1200*time.Millisecond || d.Cues[0].End != 2700*time.Millisecond || d.Cues[0].Text != "你好\n世界 & hello" {
		t.Fatal(d)
	}
	for _, name := range []string{"x.smi", "x.ttml"} {
		source := sami
		if name == "x.ttml" {
			source = ttml
		}
		a, err := Prepare(name, []byte(source), Options{TargetFormat: SRT, Simplify: true})
		if err != nil {
			t.Fatal(err)
		}
		if a.Format != SRT || len(a.Content) == 0 {
			t.Fatal(a)
		}
	}
}

func TestSSAUsesNativeEventFormat(t *testing.T) {
	d, err := Parse("x.srt", []byte(sampleSRT))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := d.Encode(SSA)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "[V4 Styles]") || !strings.Contains(string(raw), "Dialogue: Marked=0,") {
		t.Fatalf("not SSA event syntax: %s", raw)
	}
}

func TestRejectXMLDirectivesAndMissingEnd(t *testing.T) {
	for _, raw := range []string{`<!DOCTYPE tt [<!ENTITY x SYSTEM "file:///private">]><tt><body><p begin="1s" end="2s">&x;</p></body></tt>`, `<tt><body><p begin="1s">text</p></body></tt>`, `<tt/><tt/>`} {
		if _, err := Parse("x.ttml", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err := Parse("x.smi", []byte(`<SAMI><BODY><SYNC Start=1000><P>text</BODY></SAMI>`)); !errors.Is(err, ErrInvalidTiming) {
		t.Fatal(err)
	}
}

func TestOutputPrecisionAndUnsupportedSpan(t *testing.T) {
	d := Document{Format: SRT, Cues: []Cue{{Start: time.Microsecond, End: 2 * time.Microsecond, Text: "text"}}}
	if _, err := d.Encode(SRT); !errors.Is(err, ErrInvalidTiming) {
		t.Fatal(err)
	}
	if _, err := (Document{}).AssignTiming(0, time.Second, 0); !errors.Is(err, ErrInvalidContent) {
		t.Fatal(err)
	}
	raw := `<tt><body><p begin="1s" end="3s"><span begin="1s">text</span></p></body></tt>`
	if _, err := Parse("x.ttml", []byte(raw)); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatal(err)
	}
}
