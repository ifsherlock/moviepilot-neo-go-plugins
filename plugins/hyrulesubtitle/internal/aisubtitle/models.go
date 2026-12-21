package aisubtitle

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
)

func (c apiClient) models(ctx context.Context, e Endpoint) ([]string, error) {
	data, err := c.requestMethod(ctx, e, http.MethodGet, "/models", "", nil)
	if err != nil {
		return nil, err
	}
	var result struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("模型列表不是有效JSON")
	}
	ids := make([]string, 0, len(result.Data))
	seen := make(map[string]bool)
	for _, m := range result.Data {
		if m.ID != "" && !seen[m.ID] {
			ids = append(ids, m.ID)
			seen[m.ID] = true
		}
		if len(ids) >= 10000 {
			return nil, fmt.Errorf("模型列表超过10000项")
		}
	}
	sort.Strings(ids)
	return ids, nil
}
func (s *Service) modelEndpoint(profileID, kind string) (Profile, Endpoint, error) {
	p, err := s.config().profile(profileID)
	if err != nil {
		return p, Endpoint{}, err
	}
	switch kind {
	case "", "translation":
		return p, p.Translation, nil
	case "transcription":
		return p, p.Transcription, nil
	default:
		return p, Endpoint{}, fmt.Errorf("kind只能为transcription或translation")
	}
}
func (s *Service) modelsHTTP(w http.ResponseWriter, r *http.Request) {
	_, e, err := s.modelEndpoint(r.URL.Query().Get("profile_id"), r.URL.Query().Get("kind"))
	if err != nil {
		s.httpError(w, err)
		return
	}
	if e.Engine == "whisper_cpp" {
		httpapi.OK(w, append([]string{}, modelNames...))
		return
	}
	cfg := s.config()
	cfg.MaxRetries = 0
	ids, err := (apiClient{http: s.client, cfg: cfg}).models(r.Context(), e)
	if err != nil {
		s.httpError(w, err)
		return
	}
	httpapi.OK(w, ids)
}
func (s *Service) testModelHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProfileID string `json:"profile_id"`
		Kind      string `json:"kind"`
	}
	if err := httpapi.Decode(w, r, &req, 4096); err != nil {
		s.httpError(w, err)
		return
	}
	p, e, err := s.modelEndpoint(req.ProfileID, req.Kind)
	if err != nil {
		s.httpError(w, err)
		return
	}
	cfg := s.config()
	cfg.MaxRetries = 0
	client := apiClient{http: s.client, cfg: cfg}
	if req.Kind == "transcription" {
		f, createErr := os.CreateTemp(s.tempDir, "model-test-*.wav")
		if createErr != nil {
			s.httpError(w, createErr)
			return
		}
		name := f.Name()
		defer os.Remove(name)
		_, writeErr := f.Write(silenceWAV())
		closeErr := f.Close()
		if writeErr != nil {
			s.httpError(w, writeErr)
			return
		}
		if closeErr != nil {
			s.httpError(w, closeErr)
			return
		}
		if e.Engine == "whisper_cpp" {
			_, _, err = s.transcribeCLI(r.Context(), cfg, e, name, "", 1)
		} else {
			_, _, err = client.transcribe(r.Context(), p, name, "", 1)
		}
	} else {
		body, _ := json.Marshal(map[string]any{"model": e.Model, "max_tokens": 16, "temperature": 0, "messages": []map[string]string{{"role": "user", "content": "Reply with OK."}}})
		var data []byte
		data, err = client.request(r.Context(), e, "/chat/completions", "application/json", body)
		if err == nil {
			var result struct {
				Choices []struct {
					Message struct {
						Content string `json:"content"`
					} `json:"message"`
				} `json:"choices"`
			}
			if json.Unmarshal(data, &result) != nil || len(result.Choices) == 0 || strings.TrimSpace(result.Choices[0].Message.Content) == "" {
				err = fmt.Errorf("模型探测缺少有效回复")
			}
		}
	}
	if err != nil {
		s.httpError(w, err)
		return
	}
	httpapi.OK(w, map[string]any{"profile_id": p.ID, "kind": req.Kind, "model": e.Model, "ok": true})
}

// silenceWAV is a one-second PCM probe, generated without an external encoder.
func silenceWAV() []byte {
	data := make([]byte, 44+32000)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 16000)
	binary.LittleEndian.PutUint32(data[28:], 32000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], 32000)
	return data
}
