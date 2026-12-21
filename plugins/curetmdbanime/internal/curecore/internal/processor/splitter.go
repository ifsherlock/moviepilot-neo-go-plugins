package processor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrickmn/go-cache"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/collection"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/logger"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/model"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/net"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/references"
)

// SeasonSplitter is independent per engine. The outer plugin caches full mappings.
type SeasonSplitter struct {
	bangumiAPI   *references.BangumiAPIClient
	tvdbAPI      *references.TVDBClient
	upstreamTMDB *UpstreamTMDB
	priority     []string
	dataDir      string
	logicCache   *cache.Cache
	lastSweep    atomic.Int64
}

func New(transport http.RoundTripper, tmdbKey, tvdbKey, dir string, priority []string) *SeasonSplitter {
	return &SeasonSplitter{
		bangumiAPI:   references.NewBangumiAPIClient(net.NewAPIClient(transport, net.MetadataSourceBangumi)),
		tvdbAPI:      references.NewTVDBClient(net.NewAPIClient(transport, net.MetadataSourceTVDB), tvdbKey),
		upstreamTMDB: &UpstreamTMDB{client: net.NewAPIClient(transport, net.MetadataSourceTMDB), key: tmdbKey},
		priority:     slices.Clone(priority),
		dataDir:      dir,
		logicCache:   cache.New(boundaryTTL, 0),
	}
}

// Resolve uses the caller's deadline and joins all seasonal fetches before returning.
func (ss *SeasonSplitter) Resolve(ctx context.Context, tmdbID int, manual *model.SeriesEntry) (*model.LogicSeries, map[int]int, error) {
	// Lazy cleanup avoids a permanent cache janitor goroutine per engine.
	now := time.Now().Unix()
	if prev := ss.lastSweep.Load(); now-prev >= 3600 && ss.lastSweep.CompareAndSwap(prev, now) {
		ss.logicCache.DeleteExpired()
		ss.tvdbAPI.DeleteExpired()
		ss.bangumiAPI.DeleteExpired()
	}
	ctx = net.WithMetadataBudget(ctx)
	data, err := ss.upstreamTMDB.GetTVDetail(ctx, tmdbID, url.Values{})
	if err != nil {
		return nil, nil, err
	}
	var show model.TVShow
	if err := show.Decode(data); err != nil {
		return nil, nil, fmt.Errorf("decode TMDB series: %w", err)
	}
	if show.ID != tmdbID || show.NumberOfSeasons < 1 || show.NumberOfSeasons > 1000 {
		return nil, nil, fmt.Errorf("TMDB %d: invalid series or season count", tmdbID)
	}
	logic, err := ss.processTV(ctx, tmdbID, show, manual)
	return logic, show.SeasonEpisodeCounts(), err
}

// 结构，去重时追踪剧集信息及其在可修改结构中的引用
type augmentedEpisode struct {
	Episode           map[string]any // 剧集数据（引用原始 map）
	OriginalSeasonIdx int            // 原始 seasons 列表索引
	OriginalEpIdx     int            // 原始 episodes 列表索引
	SeasonNumber      int            // 剧集所属 season_number
}

// 返回剧集在原始 seasons/episodes 中的槽位索引
func (ae augmentedEpisode) slot() struct{ SeasonIdx, EpIdx int } {
	return struct{ SeasonIdx, EpIdx int }{ae.OriginalSeasonIdx, ae.OriginalEpIdx}
}

// 是否比另一个剧集占据更早的原始槽位
// 规则: 先比较 SeasonIdx，再比较 EpIdx
func (ae augmentedEpisode) isEarlierThan(other augmentedEpisode) bool {
	if ae.OriginalSeasonIdx != other.OriginalSeasonIdx {
		return ae.OriginalSeasonIdx < other.OriginalSeasonIdx
	}
	return ae.OriginalEpIdx < other.OriginalEpIdx
}

// 是否拥有更好的内容完整度
// 规则: 完整度分更高者优先；分数相同时，保留更早槽位，确保行为稳定
func (ae augmentedEpisode) isBetterContentThan(other augmentedEpisode) bool {
	score := completenessScore(ae.Episode)
	otherScore := completenessScore(other.Episode)
	if score != otherScore {
		return score > otherScore
	}
	return ae.isEarlierThan(other)
}

func metadataBuildAborted(err error) bool {
	return net.IsMetadataBusy(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// 从 Bangumi API 获取剧集信息
func (ss *SeasonSplitter) fetchBangumiEntry(ctx context.Context, tvShow model.TVShow) (*model.SeriesEntry, error) {
	// 通用搜索逻辑
	return ss.performGeneralBangumiSearch(ctx, tvShow)
}

// 处理季数为2时的特殊逻辑
// 返回: shouldSkip (是否跳过后续处理), err (错误信息)
func (ss *SeasonSplitter) handleTwoSeasonsCheck(ctx context.Context, tvShow model.TVShow) (bool, error) {
	airDate := tvShow.AirdateByValidOrder(2)
	if airDate == nil {
		airDate = tvShow.FindAirdateBySeasonNumber(2)
	}
	if airDate == nil {
		airDate = tvShow.FirstAirDate
	}
	if airDate == nil {
		return false, nil
	}

	bangumiItems, err := ss.bangumiAPI.Search(ctx, *tvShow.OriginalName, airDate)
	if err != nil {
		if net.IsMetadataBusy(err) {
			logger.Debug("Bangumi API 搜索 seasonCount=2 失败: %v", err)
		} else {
			logger.Error("Bangumi API 搜索 seasonCount=2 失败: %v", err)
		}
		return false, err
	}

	if len(bangumiItems) == 0 {
		return false, nil
	}

	item := bangumiItems[0]
	if item == nil {
		return false, nil
	}

	// 提取季号
	nameCN, okCN := item[references.BangumiNameCN].(string)
	name, okName := item[references.BangumiName].(string)
	if !okCN || !okName {
		return false, nil
	}

	seasonNum := ss.bangumiAPI.ExtractSeasonNumber(nameCN, name)
	if seasonNum != 1 {
		return false, nil
	}

	// 检查 ID 类型并验证序列性
	idVal, ok := item[references.BangumiResponseID].(float64)
	if !ok {
		return false, nil
	}

	isSequential, err := ss.bangumiAPI.IsFirstEpisodeSequential(ctx, int(idVal))
	if err != nil {
		if net.IsMetadataBusy(err) {
			logger.Debug("Bangumi API GetSortAndEp 失败: %v", err)
		} else {
			logger.Error("Bangumi API GetSortAndEp 失败: %v", err)
		}
		return false, err
	}

	return !isSequential, nil
}

// 执行通用的 Bangumi 搜索并获取季信息
func (ss *SeasonSplitter) performGeneralBangumiSearch(ctx context.Context, tvShow model.TVShow) (*model.SeriesEntry, error) {
	var airDateStr *string
	if tvShow.FirstAirDate != nil {
		airDateStr = tvShow.FirstAirDate
	}

	bangumiItems, err := ss.bangumiAPI.Search(ctx, *tvShow.OriginalName, airDateStr)
	if err != nil {
		if net.IsMetadataBusy(err) {
			logger.Debug("Bangumi API 通用搜索季信息 (seasonCount < 3) 失败: %v", err)
		} else {
			logger.Error("Bangumi API 通用搜索季信息 (seasonCount < 3) 失败: %v", err)
		}
		return nil, err
	}

	if len(bangumiItems) == 0 {
		return nil, nil
	}

	seriesEntry, err := ss.bangumiAPI.SeasonInfo(ctx, bangumiItems[0])
	if err != nil {
		return nil, fmt.Errorf("Bangumi API SeasonInfo 通用搜索后失败: %w", err)
	}

	return seriesEntry, nil
}

type seriesReference struct {
	*model.SeriesEntry
	source string
}

// 按固定的 CureTMDb 和用户配置顺序获取剧集信息
func (ss *SeasonSplitter) fetchSeriesEntriesSequentially(ctx context.Context, tvShow model.TVShow, manual *model.SeriesEntry) (*seriesReference, error) {
	if manual != nil {
		return &seriesReference{manual, "curetmdb"}, nil
	}
	var failures []error
	// 仅处理日本动漫且季数较少 (<3) 的情况
	isAnime := slices.Contains(tvShow.GenreIds(), 16)
	if !isAnime || !slices.Contains(tvShow.OriginCountry, "JP") {
		return nil, errors.Join(failures...)
	}

	seasonCount := tvShow.ValidSeasonCount()
	if seasonCount <= 0 || seasonCount >= 3 {
		return nil, errors.Join(failures...)
	}

	for _, referenceName := range ss.priority {

		var entry *model.SeriesEntry
		var err error
		logger.Info("分季依据尝试: tmdbID=%d, 依据=%s", tvShow.ID, referenceName)
		switch referenceName {
		case "bangumi":
			if tvShow.OriginalName == nil {
				continue
			}
			// 当季数为 2 时，检查是否应视为单季连载
			if seasonCount == 2 {
				shouldSkip, checkErr := ss.handleTwoSeasonsCheck(ctx, tvShow)
				if checkErr != nil {
					if metadataBuildAborted(checkErr) {
						return nil, checkErr
					}
					failures = append(failures, checkErr)
					logger.Warn("分季依据 bangumi 2季特殊检查失败，继续通用查询: %v", checkErr)
				} else if shouldSkip {
					return nil, errors.Join(failures...)
				}
			}
			entry, err = ss.fetchBangumiEntry(ctx, tvShow)
		case "tvdb":
			if tvdbID := collection.GetInt(tvShow.ExternalIDs, "tvdb_id"); tvdbID > 0 {
				entry, err = ss.fetchTVDBEntry(ctx, tvdbID)
			}
		}
		if err != nil {
			if metadataBuildAborted(err) {
				return nil, err
			}
			failures = append(failures, err)
			logger.Warn("分季依据 %s 获取信息失败: %v", referenceName, err)
			continue
		}
		if entry != nil {
			logger.Info("分季依据选中: tmdbID=%d, 依据=%s", tvShow.ID, referenceName)
			return &seriesReference{entry, referenceName}, nil
		}
		logger.Info("分季依据返回空结果: tmdbID=%d, 依据=%s", tvShow.ID, referenceName)
	}
	logger.Info("分季依据均未返回结果: tmdbID=%d", tvShow.ID)
	return nil, errors.Join(failures...)
}

func (ss *SeasonSplitter) fetchTVDBEntry(ctx context.Context, tvdbID int) (*model.SeriesEntry, error) {
	return ss.tvdbAPI.GetSeriesEpisodes(ctx, tvdbID)
}

func (ss *SeasonSplitter) processTV(ctx context.Context, tmdbID int, tvShow model.TVShow, manual *model.SeriesEntry) (*model.LogicSeries, error) {
	seriesEntry, err := ss.fetchSeriesEntriesSequentially(ctx, tvShow, manual)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if net.IsMetadataBusy(err) {
			logger.Debug("获取剧集信息失败: %v", err)
		} else {
			logger.Error("获取剧集信息失败: %v", err)
		}
		return nil, err
	}
	if seriesEntry == nil {
		logger.Info("保留原始分季结构: tmdbID=%d, 原因=未找到可用参照", tmdbID)
		return nil, nil
	}
	seasonEpisodeCounts := tvShow.SeasonEpisodeCounts()
	referenceCounts := make(map[int]int, len(seriesEntry.Seasons))
	remaining := model.MaxEpisodes
	for _, season := range seriesEntry.Seasons {
		if season.EpisodeCount < 1 || season.EpisodeCount > remaining {
			return nil, fmt.Errorf("%s: invalid episode count for S%d", seriesEntry.source, season.SeasonNumber)
		}
		remaining -= season.EpisodeCount
		referenceCounts[season.SeasonNumber] = season.EpisodeCount
	}
	logger.Debug("分季集数比较: tmdbID=%d, 原始结构=%v, 参照结构=%v", tmdbID, seasonEpisodeCounts, referenceCounts)
	needsOverride := false
	if seriesEntry.source == "curetmdb" {
		needsOverride = seriesEntry.Name != nil && (tvShow.Name == nil || *seriesEntry.Name != *tvShow.Name)
		for _, season := range seriesEntry.Seasons {
			if len(season.Include) > 0 {
				needsOverride = true
				break
			}
			if season.Name == nil {
				continue
			}
			for _, original := range tvShow.Seasons {
				if original.SeasonNumber == season.SeasonNumber && (original.Name == nil || *original.Name != *season.Name) {
					needsOverride = true
					break
				}
			}
		}
	}
	if !needsOverride && !seriesEntry.HasInconsistent(seasonEpisodeCounts) {
		logger.Info("保留原始分季结构: tmdbID=%d, 原因=集数未超出参照且无显式映射", tmdbID)
		return nil, nil
	}

	return ss.buildLogicSeries(ctx, tmdbID, tvShow, seriesEntry)
}

// 并发从 TMDb 获取指定剧集季详情
func (ss *SeasonSplitter) fetchRawSeasonsConcurrently(ctx context.Context, tmdbID int, maxSeason int) ([]map[string]any, error) {
	var mu sync.Mutex
	rawSeasons := make([]map[string]any, maxSeason)
	var failures []error
	var wg sync.WaitGroup
	for number := 1; number <= maxSeason; number++ {
		wg.Add(1)
		go func(number int) {
			defer wg.Done()
			season, err := ss.upstreamTMDB.GetSeasonDetail(ctx, tmdbID, number)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if net.IsMetadataBusy(err) {
					logger.Debug("分季构建因本地配额繁忙中止: tmdbID=%d, 原始季=%d", tmdbID, number)
				} else {
					logger.Warn("分季构建数据不完整，放弃本次映射: tmdbID=%d, 原始季=%d, 原因=%v", tmdbID, number, err)
				}
				failures = append(failures, fmt.Errorf("season %d: %w", number, err))
			} else {
				rawSeasons[number-1] = season
			}
		}(number)
	}
	wg.Wait()
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	return rawSeasons, nil
}

// 从原始信息和 SeriesEntry 构建 LogicSeries
func (ss *SeasonSplitter) buildLogicSeries(ctx context.Context, tmdbID int, tvShow model.TVShow, series *seriesReference) (*model.LogicSeries, error) {
	logicSeries := &model.LogicSeries{Source: series.source}

	maxSeason := max(0, tvShow.NumberOfSeasons)
	// 索引 (含第 0 季)
	rawEpLookup := make(map[model.IntPair]map[string]any)
	// 获取季详情 (不含第 0 季)
	rawSeasons, err := ss.fetchRawSeasonsConcurrently(ctx, tmdbID, maxSeason)
	if err != nil {
		return nil, err
	}

	if series.HasAnySpecialSeason() {
		seasonDetail, err := ss.upstreamTMDB.GetSeasonDetail(ctx, tmdbID, 0)
		if err != nil {
			return nil, fmt.Errorf("special season: %w", err)
		}
		for _, ep := range getEpisodesAsMapSlice(seasonDetail["episodes"]) {
			rawEpLookup[originalKey(ep)] = ep
		}
	}

	if maxSeason > 1 {
		rawSeasons = RemoveDuplicateEpisodes(rawSeasons)
	}

	rawEps, err := ss.flattenAndSortEpisodes(rawSeasons)
	if err != nil {
		return nil, err
	}
	// 显式引用先占位，包括完全没有自动填充位置的季。
	mapping := series.EpisodeMapping()
	missingEps := series.MissingEpisodesBySeason()
	seasonNumbers := make([]int, 0, len(missingEps))
	for number := range missingEps {
		seasonNumbers = append(seasonNumbers, number)
		if mapping[number] == nil {
			mapping[number] = make(map[int]*model.EpisodeMap)
		}
	}
	sort.Ints(seasonNumbers)
	if len(seasonNumbers) == 0 {
		return nil, fmt.Errorf("reference has no seasons")
	}
	included := make(map[model.IntPair]bool)
	for _, episodes := range mapping {
		for _, ep := range episodes {
			if ep.Type == "tv" && (ep.TMDBID == nil || *ep.TMDBID == tmdbID) {
				included[ep.MappingKey()] = true
			}
		}
	}
	last := seasonNumbers[len(seasonNumbers)-1]
	timeline := seasonTimeline{episodes: rawEps, excluded: included, lastSeason: last}
	var cuts []seasonCut
	var supplement supplementResult
	seasonIdx, overflowCount, tailOrder := 0, 0, 0
	for i, ep := range rawEps {
		key := originalKey(ep)
		rawEpLookup[key] = ep
		if included[key] {
			continue
		}
		for seasonIdx < len(seasonNumbers)-1 && len(missingEps[seasonNumbers[seasonIdx]]) == 0 {
			seasonIdx++
			if len(missingEps[seasonNumbers[seasonIdx]]) > 0 {
				timeline.priorStarts = append(timeline.priorStarts, i)
			}
		}
		number := seasonNumbers[seasonIdx]
		var order int
		if missing := missingEps[number]; len(missing) > 0 {
			order = missing[0]
			missingEps[number] = missing[1:]
		} else {
			if overflowCount == 0 {
				timeline.start = i
				timeline.cadence = analyzeEpisodeCadence(rawEps)
				c := timeline.cadence
				logger.Debug("溢出播出周期: tmdbID=%d, 依据=%s, 有效日期=%d, 缺失日期=%d, 间隔中位数=%.1f天, 连续比例=%.0f%%, 长休播=%d, 异常间隔=%d, 同日间隔=%d", tmdbID, series.source, c.dated, c.missing, c.medianDays, c.continuity*100, c.hiatus, c.irregular, c.sameDay)
				supplement = ss.supplement(ctx, tvShow, series, &timeline)
				cuts = supplement.cuts
				tailOrder = series.Season(last).EpisodeCount
				for existing := range mapping[last] {
					tailOrder = max(tailOrder, existing)
				}
			}
			overflowCount++
			if len(cuts) > 0 && cuts[0].index == i {
				number++
				seasonIdx++
				seasonNumbers = append(seasonNumbers, number)
				mapping[number] = make(map[int]*model.EpisodeMap)
				tailOrder = 0
				logger.Info("补充分季: tmdbID=%d, 依据=%s, 新增季=%d, 首集=S%dE%d, 间隔=%d天, 预期集数=%d", tmdbID, cuts[0].source, number, key.Season, key.Episode, timeline.cadence.gaps[i], cuts[0].expected)
				cuts = cuts[1:]
			}
			tailOrder++
			order = tailOrder
		}
		mapping[number][order] = &model.EpisodeMap{Order: order, EpisodeNumber: &key.Episode, SeasonNumber: &key.Season, Type: "tv", TMDBID: &tmdbID}
	}
	if overflowCount > 0 {
		logger.Info("溢出分配完成: tmdbID=%d, 主依据=%s, 溢出集数=%d, 原末季=%d, 最终末季=%d", tmdbID, series.source, overflowCount, last, seasonNumbers[seasonIdx])
	}
	for _, number := range seasonNumbers {
		if len(mapping[number]) == 0 {
			continue
		}
		for _, e := range mapping[number] {
			if e.Type == "tv" && (e.TMDBID == nil || *e.TMDBID == tmdbID) {
				key := e.MappingKey()
				e.AirDate = validEpisodeDate(rawEpLookup[key])
			}
		}
		logicSeries.Seasons = append(logicSeries.Seasons, &model.LogicSeason{SeasonNumber: number, EpisodesMap: mapping[number]})
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if supplement.history != nil {
		ss.saveBoundaries(tmdbID, *supplement.history)
	}
	return logicSeries, nil
}

// 计算集完整性评分
func completenessScore(episode map[string]any) int {
	score := 0
	if val, ok := episode["name"]; ok && val != nil && val != "" {
		score += 10
	}
	if val, ok := episode["overview"]; ok && val != nil && val != "" {
		score += 8
	}
	if val, ok := episode["still_path"]; ok && val != nil && val != "" {
		score += 5
	}
	// vote_average (float64), 非零表示存在
	if val, ok := episode["vote_average"].(float64); ok && val != 0 {
		score += 3
	} else if val, ok := episode["vote_average"].(int); ok && val != 0 { // 检查 int 类型
		score += 3
	}

	for k, v := range episode {
		// 排除已评分或不计入通用完整度的键
		// season_number, episode_number, id 是合并时特殊处理字段，不参与通用完整度评分
		if k == "name" || k == "overview" || k == "still_path" || k == "vote_average" || k == "air_date" || k == "season_number" || k == "episode_number" || k == "id" {
			continue
		}

		if v != nil {
			if s, isString := v.(string); isString && s == "" {
				// 空字符串不计分
			} else if _, isBool := v.(bool); isBool {
				// 布尔值不计分 (除非特殊需求)
			} else {
				score++
			}
		}
	}
	return score
}

// 跨季按播出日期去重。同季一天播出多集时，按各季当天的原始顺序逐一配对。
func RemoveDuplicateEpisodes(seasons []map[string]any) []map[string]any {
	type airSlot struct {
		date  string
		order int
	}
	groups := make(map[airSlot][]augmentedEpisode)
	orders := make(map[string]int)
	for seasonIdx, season := range seasons {
		clear(orders)
		seasonNum := collection.GetInt(season, "season_number")
		for epIdx, episode := range getEpisodesAsMapSlice(season["episodes"]) {
			date := validEpisodeDate(episode)
			if date == "" {
				continue
			}
			key := airSlot{date, orders[date]}
			orders[date]++
			groups[key] = append(groups[key], augmentedEpisode{
				Episode:           episode,
				OriginalSeasonIdx: seasonIdx,
				OriginalEpIdx:     epIdx,
				SeasonNumber:      seasonNum,
			})
		}
	}

	// 存储需移除的原始槽位索引
	slotsToRemove := make(map[struct{ SeasonIdx, EpIdx int }]bool)

	for _, group := range groups {
		if len(group) <= 1 {
			continue // 单个剧集，无需去重
		}

		keeper := group[0]      // 最早原始槽位，负责保留顺序
		bestContent := group[0] // 内容最完整的剧集，负责提供合并内容
		hasCrossSeasonDuplicate := false

		for _, candidate := range group[1:] {
			if candidate.SeasonNumber != keeper.SeasonNumber {
				hasCrossSeasonDuplicate = true
			}
			if candidate.isEarlierThan(keeper) {
				keeper = candidate
			}
			if candidate.isBetterContentThan(bestContent) {
				bestContent = candidate
			}
		}
		if !hasCrossSeasonDuplicate {
			continue // 同一 season_number 内的同日剧集不做去重
		}

		// 原始映射和 ID 始终属于最早的槽位，其他字段取更完整的记录。
		if bestContent.slot() != keeper.slot() {
			for field, value := range bestContent.Episode {
				if field != "season_number" && field != "episode_number" && field != "id" {
					keeper.Episode[field] = value
				}
			}
		}

		// 标记除 keeper 外所有剧集为移除
		for _, candidate := range group {
			if candidate.slot() == keeper.slot() {
				continue
			}
			logger.Debug("标记剧集S%dE%d为移除: %v", candidate.OriginalSeasonIdx, candidate.OriginalEpIdx, candidate)
			slotsToRemove[candidate.slot()] = true
		}
	}

	// 根据 slotsToRemove 过滤剧集，并原地压缩 seasons
	writeIdx := 0
	for seasonIdx, season := range seasons {
		filteredEpisodes := make([]map[string]any, 0)
		for epIdx, episode := range getEpisodesAsMapSlice(season["episodes"]) {
			if slotsToRemove[struct{ SeasonIdx, EpIdx int }{seasonIdx, epIdx}] {
				continue
			}
			filteredEpisodes = append(filteredEpisodes, episode)
		}
		if len(filteredEpisodes) == 0 {
			continue // 空季直接跳过
		}

		season["episodes"] = filteredEpisodes
		seasons[writeIdx] = season
		writeIdx++
	}

	return seasons[:writeIdx]
}

func getEpisodesAsMapSlice(episodesField any) []map[string]any {
	// 优先尝试直接断言为 []map[string]any，这是最理想的情况
	if episodesMapSlice, ok := episodesField.([]map[string]any); ok {
		return episodesMapSlice
	}

	// 如果不是，尝试断言为 []any，然后逐个元素转换为 map[string]any
	if episodesAny, ok := episodesField.([]any); ok {
		result := make([]map[string]any, 0, len(episodesAny))
		for _, ep := range episodesAny {
			if epMap, ok := ep.(map[string]any); ok {
				result = append(result, epMap)
			}
			// 如果 []any 中有非 map[string]any 的元素，这里会跳过
			// 根据实际需求，也可以在此处记录日志或返回错误
		}
		return result
	}

	// 如果都不是期望的切片类型，返回 nil
	return nil
}

// 展平并按播出日期排序所有季剧集
func (ss *SeasonSplitter) flattenAndSortEpisodes(rawSeasons []map[string]any) ([]map[string]any, error) {
	var allEpisodes []map[string]any

	for _, season := range rawSeasons {
		allEpisodes = append(allEpisodes, getEpisodesAsMapSlice(season["episodes"])...)
	}

	// 并发抓取的完成顺序不能决定同日剧集或无日期剧集的排序。
	// 位置完全相同时，稳定排序保留原始来源顺序。
	sort.SliceStable(allEpisodes, func(i, j int) bool {
		left, right := allEpisodes[i], allEpisodes[j]
		dateI, dateJ := validEpisodeDate(left), validEpisodeDate(right)
		if dateI != dateJ {
			if dateI == "" {
				return false
			}
			if dateJ == "" {
				return true
			}
			return dateI < dateJ
		}
		for _, key := range []string{"season_number", "episode_number", "id"} {
			if a, b := collection.GetInt(left, key), collection.GetInt(right, key); a != b {
				return a < b
			}
		}
		return false
	})

	return allEpisodes, nil
}
