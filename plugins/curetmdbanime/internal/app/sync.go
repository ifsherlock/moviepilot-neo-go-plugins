package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

func (p *Plugin) fetchRules(ctx context.Context, url string) ([]byte, error) {
	if err := validateURL(url); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("规则请求无效")
	}
	req.Header.Set("User-Agent", "CureTMDbAnime-Neo/0.1.0")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法获取订阅规则，请检查地址和网络")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("规则服务器返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取规则响应: %w", err)
	}
	if len(body) > maxJSONBytes {
		return nil, fmt.Errorf("规则订阅超过 8 MiB")
	}
	if err = p.codec.Validate(body); err != nil {
		return nil, fmt.Errorf("订阅规则无效: %w", err)
	}
	return body, nil
}

func (p *Plugin) syncSources(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if p.ctx != nil {
		stop := context.AfterFunc(p.ctx, cancel)
		defer stop()
	}
	p.mutation.Lock()
	defer p.mutation.Unlock()
	p.mu.RLock()
	s := cloneState(p.state)
	p.mu.RUnlock()
	var failures []error
	attempted := false
	for _, src := range s.Config.Sources {
		if !src.Enabled {
			continue
		}
		attempted = true
		old := s.Sources[src.ID]
		old.ID = src.ID
		old.Name = src.Name
		body, err := p.fetchRules(ctx, src.URL)
		if err != nil {
			old.LastError = err.Error()
			failures = append(failures, fmt.Errorf("%s: %w", src.Name, err))
		} else {
			old.Rules = body
			old.LastError = ""
			old.LastSync = time.Now().UTC().Format(time.RFC3339)
			old.RuleCount = p.codec.Count(body)
		}
		s.Sources[src.ID] = old
	}
	if !attempted {
		return nil
	}
	if err := p.commit(s); err != nil {
		return err
	}
	err := errors.Join(failures...)
	if err != nil {
		p.recordError(err)
	}
	return err
}

func (p *Plugin) startRefresh() {
	p.mu.Lock()
	if p.ctx == nil || p.ctx.Err() != nil {
		p.mu.Unlock()
		return
	}
	p.background.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.background.Done()
		ctx, cancel := context.WithTimeout(p.ctx, 3*time.Minute)
		defer cancel()
		if err := p.OnCron(ctx, "refresh_rules"); err != nil {
			p.recordError(err)
		}
	}()
}

// OnCron refreshes subscribed rules then warms the current TV subscriptions, so
// ordinary RSS and search requests usually consume a ready local mapping.
func (p *Plugin) OnCron(ctx context.Context, jobID string) error {
	if jobID != "refresh_rules" {
		return fmt.Errorf("未知定时任务")
	}
	p.mu.RLock()
	enabled := p.state.Config.Enabled
	p.mu.RUnlock()
	if !enabled {
		return nil
	}
	syncErr := p.syncSources(ctx)
	warmErr := p.prewarm(ctx)
	return errors.Join(syncErr, warmErr)
}

func (p *Plugin) prewarm(ctx context.Context) error {
	p.mu.RLock()
	host := p.host
	user := p.superuser
	rt := p.current
	cfg := p.state.Config
	p.mu.RUnlock()
	if host == nil || rt == nil || !cfg.Enabled {
		return nil
	}
	subs, err := host.ListSubscribes(ctx, user)
	if err != nil {
		err = fmt.Errorf("读取订阅以预热分季映射: %w", err)
		p.recordError(err)
		return err
	}
	seen := map[int]bool{}
	for _, sub := range subs {
		if sub.TMDBID > 0 && isTV(sub.Type) && (!cfg.RespectEpisodeGroup || sub.EpisodeGroup == "") && !seen[sub.TMDBID] {
			seen[sub.TMDBID] = true
			rt.start(sub.TMDBID)
		}
	}
	return nil
}
