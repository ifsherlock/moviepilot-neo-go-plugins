package hyrule

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
)

func TestAutoOnlineOnlyContinuesPastForeignSubtitle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/subdl":
			json.NewEncoder(w).Encode(map[string]any{"status": true, "subtitles": []map[string]string{
				{"name": "Film.eng.srt", "release_name": "English", "url": "/english.srt", "language": "English"},
				{"name": "Film.chs.srt", "release_name": "Chinese", "url": "/chinese.srt", "language": "Chinese"},
			}})
		case "/english.srt":
			w.Header().Set("Content-Disposition", `attachment; filename="Film.eng.srt"`)
			w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nHello.\n"))
		case "/chinese.srt":
			w.Header().Set("Content-Disposition", `attachment; filename="Film.chs.srt"`)
			w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\n你好。\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	s, b := newPairedService(t, nil)
	client, err := online.New(online.Config{SubDL: online.SubDLConfig{
		APIConfig:       online.APIConfig{APIURL: server.URL + "/subdl", APIKey: "fixture"},
		DownloadBaseURL: server.URL,
	}})
	if err != nil {
		t.Fatal(err)
	}
	s.online = client
	s.onlineCtx = context.Background()
	s.cfg.AI.Enabled = true
	s.cfg.Providers = map[string]map[string]any{online.SubDL: {"enabled": true}}

	result, err := s.autoProcess(context.Background(), jobqueue.Job{ID: "online-only"}, pairedMedia, pairedReport)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Writes []host.WriteRecord `json:"writes"`
	}
	if err = json.Unmarshal(result, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Writes) != 1 || body.Writes[0].Source != "auto:subdl" || body.Writes[0].State != "written" || b.writes != 1 {
		t.Fatalf("online-only did not continue to Chinese candidate: %#v, host writes=%d", body.Writes, b.writes)
	}
}

func TestAutoSkipsExistingBilingualChineseSubtitle(t *testing.T) {
	s, b := newPairedService(t, map[string][]byte{"/media/Film.chi&eng.srt": []byte("subtitle")})
	s.cfg.AI.Enabled = true
	result, err := s.autoProcess(context.Background(), jobqueue.Job{ID: "existing-chinese"}, pairedMedia, pairedReport)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		State  string `json:"state"`
		Reason string `json:"reason"`
	}
	if err = json.Unmarshal(result, &body); err != nil {
		t.Fatal(err)
	}
	if body.State != "skipped" || body.Reason != "已有中文字幕" || b.writes != 0 {
		t.Fatalf("existing bilingual subtitle was not skipped: %#v, writes=%d", body, b.writes)
	}
}
