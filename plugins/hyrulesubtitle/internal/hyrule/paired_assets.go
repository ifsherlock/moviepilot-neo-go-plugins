package hyrule

import (
	"context"
	"fmt"
	"path"
	"strings"
	"sync"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// A preflight and its mutations must not interleave with another paired operation.
var pairedOperations sync.Mutex

func chooseAssetGroup(assets []subtitle.Asset, media contract.Media, language string) ([]subtitle.Asset, error) {
	pairs, err := subtitle.PairVobSub(assets)
	if err != nil {
		return nil, err
	}
	companions := map[int]int{}
	for _, p := range pairs {
		companions[p.Index] = p.Data
		companions[p.Data] = p.Index
	}
	wanted := ""
	if language != "" {
		wanted, err = subtitle.NormalizeLanguage(language)
		if err != nil {
			return nil, err
		}
	}
	seen := map[int]bool{}
	var best []subtitle.Asset
	bestScore := -1
	for i, a := range assets {
		if seen[i] {
			continue
		}
		seen[i] = true
		group := []subtitle.Asset{a}
		if other, ok := companions[i]; ok {
			seen[other] = true
			group = append(group, assets[other])
			if group[0].Format != subtitle.VobSubIndex {
				group[0], group[1] = group[1], group[0]
			}
		}
		score := 0
		compatible := true
		known := group[0].Language
		for _, asset := range group {
			if _, e := subtitle.MatchTarget(asset, []subtitle.Target{{Name: media.Path, Season: media.Season, Episode: media.Episode}}); e != nil {
				compatible = false
				break
			}
			rank := 0
			if asset.Language.Chinese {
				rank += 4
			}
			if wanted != "" && asset.Language.Suffix == wanted {
				rank += 8
			}
			if asset.Format == subtitle.SRT {
				rank++
			}
			if rank > score {
				score = rank
			}
			if known.Suffix == "" || known.Suffix == "und" || asset.Language.Chinese && !known.Chinese {
				known = asset.Language
			}
		}
		if !compatible {
			continue
		}
		for j := range group {
			group[j].Language = known
		}
		if score > bestScore {
			best, bestScore = group, score
		}
	}
	if len(best) == 0 {
		return nil, fmt.Errorf("下载结果中没有与目标季集匹配的字幕")
	}
	return best, nil
}

func (s *Service) writeAssetGroup(ctx context.Context, key string, media contract.Media, assets []subtitle.Asset, language string, cfg Config, source string) ([]host.WriteRecord, error) {
	pairs, err := subtitle.PairVobSub(assets)
	if err != nil {
		return nil, err
	}
	if len(assets) == 0 || len(assets) > 2 || len(assets) == 2 && len(pairs) != 1 {
		return nil, fmt.Errorf("一次只能写入一组完整字幕")
	}
	if language == "" {
		language = assets[0].Language.Suffix
	}
	destinations := make([]string, len(assets))
	seen := map[string]bool{}
	for i, a := range assets {
		if len(a.Content) == 0 || int64(len(a.Content)) > host.MaxSubtitleBytes {
			return nil, fmt.Errorf("字幕为空或超过50MiB")
		}
		dest, err := destination(SessionAsset{Format: a.Format, Language: a.Language.Suffix}, Assignment{Media: media, Language: language, Default: cfg.DefaultSubtitle}, cfg.OverwritePolicy)
		if err != nil {
			return nil, err
		}
		normalized := strings.ToLower(dest)
		if seen[normalized] {
			return nil, fmt.Errorf("字幕组输出路径重名: %s", path.Base(dest))
		}
		seen[normalized] = true
		destinations[i] = dest
	}
	pairedOperations.Lock()
	defer pairedOperations.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Decide a skip for the entire pair before Writer can create either half.
	if len(assets) > 1 && (cfg.OverwritePolicy == host.Skip || cfg.OverwritePolicy == host.NewVariant) {
		entries, err := s.host.ListStorageFiles(ctx, media.Storage, path.Dir(media.Path))
		if err != nil {
			return nil, err
		}
		occupied := false
		for _, entry := range entries {
			for _, dest := range destinations {
				if strings.EqualFold(path.Clean(entry.Path), dest) {
					occupied = true
				}
			}
		}
		if occupied {
			records := make([]host.WriteRecord, len(assets))
			for i, dest := range destinations {
				records[i] = host.WriteRecord{Media: media, Path: dest, Source: source, State: "skipped"}
			}
			return records, nil
		}
	}
	records := make([]host.WriteRecord, 0, len(assets))
	for i, a := range assets {
		if err := ctx.Err(); err != nil {
			return records, err
		}
		rec, err := s.writeSubtitle(ctx, key, media, destinations[i], a.Content, cfg.OverwritePolicy, source)
		if err != nil {
			return records, fmt.Errorf("字幕组写入 %s 失败（已完成%d/%d）: %w", path.Base(destinations[i]), len(records), len(assets), err)
		}
		rec.Backup = ""
		records = append(records, rec)
		if len(assets) > 1 && rec.State != "written" {
			return records, fmt.Errorf("字幕组写入状态发生变化，请重新检查完整配对: %s", rec.State)
		}
	}
	return records, nil
}
