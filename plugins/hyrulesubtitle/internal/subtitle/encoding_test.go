package subtitle

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

func TestLegacyEncodingDetectionAndOverride(t *testing.T) {
	for _, tc := range []struct {
		label, text string
		encode      func([]byte) ([]byte, error)
	}{
		{"gb18030", "这是简体字幕测试，欢迎学习。", simplifiedchinese.GB18030.NewEncoder().Bytes},
		{"big5", "這是繁體字幕測試，歡迎學習。", traditionalchinese.Big5.NewEncoder().Bytes},
	} {
		t.Run(tc.label, func(t *testing.T) {
			raw, e := tc.encode([]byte(tc.text))
			if e != nil {
				t.Fatal(e)
			}
			explicit, e := Decode(raw, DecodeOptions{Encoding: tc.label})
			if e != nil || explicit.Text != tc.text {
				t.Fatalf("%#v %v", explicit, e)
			}
			auto, e := Decode(raw, DecodeOptions{})
			if e != nil || auto.Text != tc.text {
				t.Fatalf("auto %#v %v", auto, e)
			}
		})
	}
}

func TestUTFBOMAndFailures(t *testing.T) {
	text := "你好 subtitle"
	units := utf16.Encode([]rune(text))
	raw := []byte{0xff, 0xfe}
	for _, v := range units {
		raw = binary.LittleEndian.AppendUint16(raw, v)
	}
	got, err := Decode(raw, DecodeOptions{})
	if err != nil || got.Text != text || got.Encoding != "utf-16le" {
		t.Fatalf("%#v %v", got, err)
	}
	if _, err = Decode(raw, DecodeOptions{Encoding: "utf-8"}); !errors.Is(err, ErrInvalidContent) {
		t.Fatal(err)
	}
	if _, err = Decode([]byte{0xff, 0xfe, 0x00, 0xd8}, DecodeOptions{}); !errors.Is(err, ErrInvalidContent) {
		t.Fatal(err)
	}
	if _, err = Decode([]byte("text"), DecodeOptions{Encoding: "unknown-encoding"}); !errors.Is(err, ErrUnknownEncoding) {
		t.Fatal(err)
	}
	if _, err = Decode([]byte("text"), DecodeOptions{MaxBytes: 2}); !errors.Is(err, ErrResourceLimit) {
		t.Fatal(err)
	}
	if _, err = Decode([]byte{0, 1, 2}, DecodeOptions{Encoding: "utf8"}); !errors.Is(err, ErrInvalidContent) {
		t.Fatal(err)
	}
	raw = []byte{0, 0, 0xfe, 0xff, 0, 0, 0x4f, 0x60}
	got, err = Decode(raw, DecodeOptions{})
	if err != nil || got.Text != "你" {
		t.Fatalf("%#v %v", got, err)
	}
}

func TestPreparedAssetAndBinaryPreservation(t *testing.T) {
	a, e := Prepare("Show.S01E02.cht.srt", []byte("1\n00:00:01,000 --> 00:00:02,000\n繁體字幕\n"), Options{Simplify: true, TargetFormat: VTT})
	if e != nil {
		t.Fatal(e)
	}
	if a.Season != 1 || a.Episode != 2 || a.Format != VTT || a.Language.Suffix != "chs" || a.ArchiveIndex != -1 {
		t.Fatalf("%#v", a)
	}
	raw := []byte{'P', 'G', 0, 255, 0, 129}
	picture, e := Prepare("字幕.cht.sup", raw, Options{Encoding: "nonsense", Simplify: true})
	if e != nil {
		t.Fatal(e)
	}
	if !picture.Bitmap || string(picture.Content) != string(raw) || picture.Language.Suffix != "cht" {
		t.Fatal(picture)
	}
	picture.Content[0] = 0
	if raw[0] != 'P' {
		t.Fatal("bitmap aliases caller bytes")
	}
	if _, e = NormalizeUTF8("x.sup", raw, DecodeOptions{}); !errors.Is(e, ErrBitmapSubtitle) {
		t.Fatal(e)
	}
}

func TestPGTextIsNotMistakenForBitmap(t *testing.T) {
	a, err := Prepare("x.txt", []byte("PG rating text"), Options{})
	if err != nil || a.Bitmap || a.Format != PlainText {
		t.Fatalf("%#v %v", a, err)
	}
	sup := []byte{'P', 'G', 0, 0, 0, 0, 0, 0, 0, 0, 0x80, 0, 0}
	got, err := Classify("wrong.srt", sup)
	if err != nil || got.Format != SUP || !got.Bitmap {
		t.Fatalf("%#v %v", got, err)
	}
}

func TestFrontendOptionsJSONPreparesUpload(t *testing.T) {
	var opts Options
	request := []byte(`{"language":"chs","encoding":"auto","simplify":true,"target_format":"vtt","fps":25}`)
	if err := json.Unmarshal(request, &opts); err != nil {
		t.Fatal(err)
	}
	raw, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("1\n00:00:01,000 --> 00:00:02,000\n繁體字幕測試\n"))
	if err != nil {
		t.Fatal(err)
	}
	asset, err := Prepare("Show.S01E02.srt", raw, opts)
	if err != nil {
		t.Fatal(err)
	}
	if asset.Format != VTT || asset.Language.Suffix != "chs" || asset.Language.Evidence != "explicit" || asset.Encoding != "gb18030" || !bytes.Contains(asset.Content, []byte("繁体字幕测试")) {
		t.Fatalf("frontend options not applied: %#v", asset)
	}
	response, err := json.Marshal(opts)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(response, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["target_format"]) != `"vtt"` || string(fields["simplify"]) != "true" || string(fields["fps"]) != "25" {
		t.Fatalf("frontend options response: %s", response)
	}
}

func TestAutoEncodingUsesAutomaticDetection(t *testing.T) {
	for _, label := range []string{"auto", "AUTO", " Auto "} {
		for _, raw := range [][]byte{[]byte("字幕 text"), append([]byte{0xef, 0xbb, 0xbf}, []byte("字幕 text")...)} {
			got, err := Decode(raw, DecodeOptions{Encoding: label})
			if err != nil || got.Text != "字幕 text" || got.Encoding != "utf-8" || got.Evidence == "explicit" {
				t.Fatalf("auto %q: %#v %v", label, got, err)
			}
		}
	}
}
