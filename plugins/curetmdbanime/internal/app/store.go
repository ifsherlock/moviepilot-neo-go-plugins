package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func defaultState() diskState {
	return diskState{Config: Config{AutoEnabled: true, RespectEpisodeGroup: true, NumberingMode: "auto", MetadataProxyPort: 19091,
		ReferencePriority: []string{"tvdb", "bangumi"}, Sources: []Source{{ID: "curetmdb", Name: "CureTMDb", URL: "https://raw.githubusercontent.com/wikrin/CureTMDb/main/tv.json", Enabled: true}}},
		Rules: json.RawMessage(`{}`), Sources: map[string]sourceState{}}
}

func loadState(path string) (diskState, error) {
	s := defaultState()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("读取插件配置: %w", err)
	}
	if err = json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("插件配置损坏: %w", err)
	}
	if s.Sources == nil {
		s.Sources = map[string]sourceState{}
	}
	return s, nil
}

func saveState(path string, s diskState) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("保存插件配置: %w", err)
	}
	return nil
}

func cloneState(s diskState) diskState {
	s.Config.ReferencePriority = append([]string(nil), s.Config.ReferencePriority...)
	s.Config.Sources = append([]Source(nil), s.Config.Sources...)
	s.Rules = append(json.RawMessage(nil), s.Rules...)
	sources := make(map[string]sourceState, len(s.Sources))
	for k, v := range s.Sources {
		v.Rules = append(json.RawMessage(nil), v.Rules...)
		sources[k] = v
	}
	s.Sources = sources
	return s
}
