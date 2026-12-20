package contract

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCompletionRoundTrip(t *testing.T) {
	original := Completion{Version: Version, RequestID: "transfer-42", JobID: "ai-42", Media: Media{Path: "/media/片名.mkv", Storage: "local"}, Subtitles: []Subtitle{{Name: "片名.zh.srt", Language: "zh", Format: "srt", Content: []byte("1\n00:00:01,000 --> 00:00:02,000\n你好\n")}}}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Completion
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, decoded) {
		t.Fatalf("round trip changed callback: %#v", decoded)
	}
}
