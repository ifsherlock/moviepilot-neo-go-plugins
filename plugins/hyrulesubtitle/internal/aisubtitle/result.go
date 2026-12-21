package aisubtitle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/state"
)

func (s *Service) finish(ctx context.Context, req contract.GenerateRequest, completion contract.Completion) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req.Callback || s.completionSink != nil {
		if _, err := s.callbacks.Submit(contract.ActionCompleted, "completed:"+completion.JobID, callbackPayload{Completion: completion}); err != nil {
			return nil, fmt.Errorf("保存完成回调: %w", err)
		}
	} else {
		for i, sub := range completion.Subtitles {
			dest := path.Join(path.Dir(req.Media.Path), sub.Name)
			record, err := s.writer.Write(ctx, req.RequestID, req.Media, dest, sub.Content, s.config().WritePolicy, contract.AIPlugin)
			if err != nil {
				return nil, fmt.Errorf("写入生成字幕: %w", err)
			}
			completion.Subtitles[i].Path = record.Path
		}
	}
	return json.Marshal(completion)
}

func (s *Service) resultPath(id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(s.resultDir, hex.EncodeToString(sum[:])+".json")
}
func (s *Service) loadResult(id string) (contract.Completion, bool, error) {
	data, err := os.ReadFile(s.resultPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return contract.Completion{}, false, nil
	}
	if err != nil {
		return contract.Completion{}, false, err
	}
	var result contract.Completion
	if err = json.Unmarshal(data, &result); err != nil {
		return result, false, err
	}
	if result.JobID != id || len(result.Subtitles) == 0 {
		return result, false, fmt.Errorf("字幕结果缓存无效")
	}
	return result, true, nil
}
func (s *Service) saveResult(id string, result contract.Completion) error {
	return state.Write(s.resultPath(id), result)
}
