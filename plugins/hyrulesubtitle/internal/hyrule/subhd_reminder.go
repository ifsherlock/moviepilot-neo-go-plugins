package hyrule

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
)

const subhdReminderDay = "subhd_reminder_day"

func (s *Service) remindSubHD(parent context.Context, now time.Time, interval time.Duration) error {
	s.mu.RLock()
	client, lifetime := s.online, s.onlineCtx
	source := s.cfg.Providers[online.SubHD]
	enabled := !s.onlineClosed && s.cfg.Enabled && source["enabled"] == true && source["auto_renew_notification"] == true
	s.mu.RUnlock()
	if !enabled {
		return nil
	}
	expiry := client.SubHDExpiry()
	if !expiry.After(now) || expiry.Sub(now) > 72*time.Hour {
		return nil
	}
	ctx, cancel := onlineLifetime(parent, lifetime)
	defer cancel()
	today := now.Format(time.DateOnly)
	var last string
	if _, err := s.host.KVGet(ctx, subhdReminderDay, &last); err != nil || last == today {
		return err
	}
	view, err := s.startSubHDVerification(ctx, client, lifetime, true)
	if err != nil || view.Challenge.Code == "" {
		return err
	}
	prompt := view.Challenge
	resp, err := s.host.SendMessage(ctx, pluginsdk.NotifyMessageRequest{
		MType: "插件", Title: "SubHD 验证即将到期",
		Text: fmt.Sprintf("当前授权将于 %s 到期。请在 %s 前把六位数字发给微信公众号「火星研究社」：\n%s\n数字约 5 分钟有效，确认后自动续期。", expiry.In(now.Location()).Format("01-02 15:04"), prompt.ExpiresAt.In(now.Location()).Format("15:04:05"), prompt.Code),
	})
	if err != nil || resp == nil || !resp.Success {
		return errors.New("SubHD 续期提醒发送失败，请检查宿主通知渠道和插件消息权限")
	}
	if err := s.host.KVSet(ctx, subhdReminderDay, today); err != nil {
		return err
	}
	// The host runs a single instance of this cron job. Wait only for the
	// lifetime of this prompt, without leaving a background worker behind.
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			result, err := s.resumeChallenge(ctx, prompt.ID, online.Verification{})
			if errors.Is(err, online.ErrChallengeExpired) || errors.Is(err, online.ErrChallengeCancelled) {
				return nil
			}
			if errors.Is(err, online.ErrHTTP) {
				continue
			}
			if err != nil || result.Status == "verified" {
				return err
			}
		}
	}
}
