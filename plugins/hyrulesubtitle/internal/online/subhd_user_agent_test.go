package online

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestSubHDConfiguredUserAgentPriorityAndStableRequests(t *testing.T) {
	const pluginAgent = "MoviePilot-Neo-Subtitle/1.0"
	for _, test := range []struct {
		name, subhdAgent, globalAgent, wantSubHD, wantOther string
	}{
		{"site wins", "  Browser-From-Installation/1.0 \t", "Global/2.0", "Browser-From-Installation/1.0", "Global/2.0"},
		{"site only", "Browser-From-Installation/2.0", "", "Browser-From-Installation/2.0", pluginAgent},
		{"explicit plugin agent", pluginAgent, "Global/2.0", pluginAgent, "Global/2.0"},
		{"global fallback", " \t ", "Global/2.0", "Global/2.0", "Global/2.0"},
		{"default fallback", "", "", subHDWebUserAgent, pluginAgent},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, received, calls := headerTestClient(t, test.globalAgent, http.StatusOK, subtitleBytes, func(cfg *Config) {
				cfg.SubHD.UserAgent = test.subhdAgent
			})
			root := client.cfg.SubHD.BaseURL
			for range 2 {
				for _, method := range []string{http.MethodGet, http.MethodPost} {
					headers := http.Header{"Accept": {"application/json"}, "Content-Type": {"application/json"}}
					_, err := client.request(context.Background(), SubHD, method, root+"/api", root, headers, nil, 1024)
					if err != nil {
						t.Fatal(err)
					}
					if received.Get("User-Agent") != test.wantSubHD {
						t.Fatalf("%s UA=%q want=%q", method, received.Get("User-Agent"), test.wantSubHD)
					}
				}
				_, err := client.file(context.Background(), Candidate{Provider: SubHD, ID: "fixture"}, root+"/fixture.srt", root+"/down/fixture", "fixture.srt", root)
				if err != nil {
					t.Fatal(err)
				}
				if received.Get("User-Agent") != test.wantSubHD {
					t.Fatalf("download UA=%q want=%q", received.Get("User-Agent"), test.wantSubHD)
				}
			}
			for _, provider := range []string{ASSRT, OpenSubtitles, SubtitleCat, SubDL} {
				_, err := client.request(context.Background(), provider, http.MethodGet, root+"/api", root, nil, nil, 1024)
				if err != nil {
					t.Fatal(err)
				}
				if received.Get("User-Agent") != test.wantOther || received.Get("Accept-Language") != "" {
					t.Fatalf("SubHD identity leaked to %s: %v", provider, *received)
				}
			}
			if *calls != 10 {
				t.Fatalf("unexpected request count: %d", *calls)
			}
		})
	}
}

func TestSubHDUserAgentValidation(t *testing.T) {
	for _, test := range []struct {
		name, agent, want string
		invalid           bool
	}{
		{"trim", " \tBrowser/1.0 \t", "Browser/1.0", false},
		{"blank", " \t ", "", false},
		{"max length", strings.Repeat("a", 1024), strings.Repeat("a", 1024), false},
		{"too long", strings.Repeat("a", 1025), "", true},
		{"CRLF injection", "Browser\r\nInjected: value", "", true},
		{"leading newline", "\nBrowser", "", true},
		{"trailing CRLF", "Browser\r\n", "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, err := New(Config{SubHD: SubHDConfig{UserAgent: test.agent}})
			if test.invalid {
				if client != nil || !errors.Is(err, ErrConfiguration) || strings.Contains(err.Error(), test.agent) {
					t.Fatalf("invalid UA accepted or exposed: client=%v err=%v", client != nil, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if client.cfg.SubHD.UserAgent != test.want {
				t.Fatalf("UA=%q want=%q", client.cfg.SubHD.UserAgent, test.want)
			}
		})
	}
}

func TestSubHDUserAgentConfigJSON(t *testing.T) {
	for _, agent := range []string{"", "Browser-From-Installation/1.0"} {
		t.Run(agent, func(t *testing.T) {
			want := SubHDConfig{BaseURL: "https://subhd.invalid", UserAgent: agent}
			raw, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), `"user_agent"`) != (agent != "") {
				t.Fatalf("unexpected user_agent wire field: %s", raw)
			}
			var got SubHDConfig
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Fatalf("roundtrip=%+v want=%+v", got, want)
			}
		})
	}
}
