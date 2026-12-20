package aisubtitle

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigSecretsAreCopiedAndPreserved(t *testing.T) {
	old := DefaultConfig()
	old.Profiles = []Profile{{ID: "p", Transcription: Endpoint{APIKey: "fixture-asr"}, Translation: Endpoint{APIKey: "fixture-translation"}}}
	view := old.Redacted()
	if view.Profiles[0].Transcription.APIKey != "" || view.Profiles[0].Translation.APIKey != "" || !view.Profiles[0].Transcription.APIKeyConfigured || !view.Profiles[0].Translation.APIKeyConfigured {
		t.Fatal("redaction must remove both keys and mark them configured")
	}
	if old.Profiles[0].Transcription.APIKey == "" || old.Profiles[0].Translation.APIKey == "" {
		t.Fatal("redaction mutated the original profiles")
	}
	for _, mode := range []string{"preserve", "replace", "clear"} {
		t.Run(mode, func(t *testing.T) {
			data, err := json.Marshal(view)
			if err != nil {
				t.Fatal(err)
			}
			var raw map[string]any
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatal(err)
			}
			p := raw["profiles"].([]any)[0].(map[string]any)
			for _, kind := range []string{"transcription", "translation"} {
				e := p[kind].(map[string]any)
				switch mode {
				case "replace":
					e["api_key"] = "replacement"
				case "clear":
					e["clear_api_key"] = true
				}
			}
			PreserveSecrets(raw, old)
			for kind, prior := range map[string]string{"transcription": "fixture-asr", "translation": "fixture-translation"} {
				e := p[kind].(map[string]any)
				want := prior
				if mode == "replace" {
					want = "replacement"
				}
				if mode == "clear" {
					want = ""
				}
				if e["api_key"] != want {
					t.Fatal("key edit was not preserved")
				}
				if _, ok := e["clear_api_key"]; ok {
					t.Fatal("clear marker persisted")
				}
				if _, ok := e["api_key_configured"]; ok {
					t.Fatal("redaction marker persisted")
				}
			}
		})
	}
}

func TestModuleHasNoConfigSaveRoute(t *testing.T) {
	s, _ := openService(t, &fakeHost{files: map[string][]byte{}}, nil, nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", "/config", strings.NewReader(`{"enabled":true}`)))
	if w.Code != 405 || s.Enabled() {
		t.Fatal("AI module must not accept independent configuration saves")
	}
}
