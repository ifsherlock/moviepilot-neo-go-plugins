package hyrule

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/state"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

type Session struct {
	ID        string           `json:"session_id"`
	Media     []contract.Media `json:"media"`
	Assets    []SessionAsset   `json:"assets"`
	CreatedAt time.Time        `json:"created_at"`
}
type SessionAsset struct {
	ID            string          `json:"asset_id"`
	Name          string          `json:"name"`
	Format        subtitle.Format `json:"format"`
	Language      string          `json:"language"`
	LanguageLabel string          `json:"language_label"`
	Bitmap        bool            `json:"bitmap"`
	Size          int             `json:"size"`
	Season        int             `json:"season"`
	Episode       int             `json:"episode"`
	Episodes      []int           `json:"episodes,omitempty"`
	Media         *contract.Media `json:"media,omitempty"`
	CompanionID   string          `json:"companion_id,omitempty"`
	Preview       string          `json:"preview,omitempty"`
}

func (s *Service) loadSessions() error {
	files, err := filepath.Glob(filepath.Join(s.dir, "sessions", "*", "session.json"))
	if err != nil {
		return err
	}
	for _, file := range files {
		var session Session
		if _, err := state.Read(file, &session); err != nil {
			return err
		}
		if !safeID(session.ID) {
			return fmt.Errorf("上传会话ID无效")
		}
		s.sessions[session.ID] = session
	}
	return nil
}

func (s *Service) newSession(media []contract.Media, assets []subtitle.Asset) (Session, error) {
	if len(assets) == 0 {
		return Session{}, fmt.Errorf("没有可使用的字幕文件")
	}
	session := Session{ID: rand.Text(), Media: media, CreatedAt: time.Now().UTC()}
	dir := filepath.Join(s.dir, "sessions", session.ID)
	if err := os.Mkdir(dir, 0700); err != nil {
		return session, err
	}
	for _, a := range assets {
		id := rand.Text()
		if err := os.WriteFile(filepath.Join(dir, id+".bin"), a.Content, 0600); err != nil {
			return session, err
		}
		session.Assets = append(session.Assets, SessionAsset{ID: id, Name: a.Name, Format: a.Format, Language: a.Language.Suffix, LanguageLabel: a.Language.Label, Bitmap: a.Bitmap, Size: len(a.Content), Season: a.Season, Episode: a.Episode, Episodes: a.Episodes})
	}
	pairs, err := subtitle.PairVobSub(assets)
	if err != nil {
		return session, err
	}
	for _, pair := range pairs {
		session.Assets[pair.Index].CompanionID = session.Assets[pair.Data].ID
		session.Assets[pair.Data].CompanionID = session.Assets[pair.Index].ID
	}
	targets := make([]subtitle.Target, 0, len(media))
	for _, m := range media {
		targets = append(targets, subtitle.Target{Key: m.Storage + ":" + m.Path, Name: m.Path, Season: m.Season, Episode: m.Episode})
	}
	for i, a := range assets {
		if match, err := subtitle.MatchTarget(a, targets); err == nil {
			for _, m := range media {
				if m.Storage+":"+m.Path == match.Key {
					copy := m
					session.Assets[i].Media = &copy
					break
				}
			}
		}
		if !a.Bitmap {
			preview := []rune(string(a.Content))
			if len(preview) > 800 {
				preview = preview[:800]
			}
			session.Assets[i].Preview = string(preview)
		}
	}
	if err := state.Write(filepath.Join(dir, "session.json"), session); err != nil {
		return session, err
	}
	s.mu.Lock()
	s.sessions[session.ID] = session
	s.mu.Unlock()
	return session, nil
}

func (s *Service) session(id string) (Session, error) {
	s.mu.RLock()
	session, ok := s.sessions[id]
	s.mu.RUnlock()
	if !ok {
		return session, fmt.Errorf("上传会话不存在或已过期，请重新上传")
	}
	if time.Since(session.CreatedAt) > 24*time.Hour {
		return session, fmt.Errorf("上传会话已过24小时，请重新上传")
	}
	return session, nil
}

func (s *Service) cleanSessions() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, session := range s.sessions {
		if time.Since(session.CreatedAt) <= 24*time.Hour {
			continue
		}
		// An accepted write must retain its assets until it reaches a terminal state.
		active := false
		for _, job := range s.queue.List() {
			if job.Key == "session:"+id && (job.State == "queued" || job.State == "running") {
				active = true
				break
			}
		}
		if active {
			continue
		}
		dir := filepath.Join(s.dir, "sessions", id)
		if !safeID(id) || filepath.Dir(dir) != filepath.Join(s.dir, "sessions") {
			return fmt.Errorf("会话目录越界")
		}
		if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		delete(s.sessions, id)
	}
	return nil
}
