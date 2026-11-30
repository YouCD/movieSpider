package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"movieSpider/internal/aria2"
	"movieSpider/internal/config"
	"movieSpider/internal/model"
	"movieSpider/internal/spider/tmdb"
	"movieSpider/internal/types"

	"github.com/youcd/toolkit/log"
)

// MovieService 提供电影搜索和下载服务
type MovieService struct {
	aria2Client *aria2.Aria2
	mu          sync.Mutex
	tmdbClient  *tmdb.Client
}

// 错误契约:
//   - 业务"未找到"(搜索无结果/无磁力链接) → 正常返回值: 搜索返回空列表+nil error, 下载返回 Success:false+nil error
//   - 系统故障(DB错误/aria2 RPC失败) → Go error, handler 统一渲染为"搜索失败/下载失败: ..."

type MovieServiceConfig struct {
	AccountID   int
	BearerToken string
}

// NewMovieService 创建新的MovieService实例
func NewMovieService(cfg *MovieServiceConfig) (*MovieService, error) {
	client, err := tmdb.NewClient(cfg.AccountID, cfg.BearerToken)
	if err != nil {
		return nil, fmt.Errorf("初始化 TMDB 客户端失败: %w", err)
	}

	return &MovieService{tmdbClient: client}, nil
}

// SearchMovie 搜索电影
func (s *MovieService) SearchMovie(ctx context.Context, movieName string) ([]MovieResult, error) {
	log.WithCtx(ctx).Infof("开始搜索电影: %s", movieName)

	// 从数据库获取搜索结果
	videos, err := model.NewMovieDB().GetFeedVideoMovieByNames(ctx, movieName)
	if err != nil {
		if errors.Is(err, model.ErrMoviesNotFound) {
			// 未找到属于正常业务结果, 返回空列表而非错误
			return nil, nil
		}
		return nil, fmt.Errorf("查询数据库失败: %w", err)
	}
	// 转换结果
	var results []MovieResult
	for _, v := range videos {
		resolution := parseResolution(v.TorrentName)
		results = append(results, MovieResult{
			ID:          v.ID,
			Name:        v.Name,
			TorrentName: v.TorrentName,
			Resolution:  resolution,
			Type:        v.Type,
			Web:         v.Web,
			Magnet:      v.Magnet,
		})
	}

	log.WithCtx(ctx).Infof("搜索完成，找到 %d 个结果", len(results))
	return results, nil
}

// SearchTV 搜索电视剧
func (s *MovieService) SearchTV(ctx context.Context, tvName string) ([]MovieResult, error) {
	log.WithCtx(ctx).Infof("开始搜索电视剧: %s", tvName)

	// 从数据库获取搜索结果
	videos, err := model.NewMovieDB().GetFeedVideoTVByNames(ctx, tvName)
	if err != nil {
		if errors.Is(err, model.ErrTVNotFound) {
			// 未找到属于正常业务结果, 返回空列表而非错误
			return nil, nil
		}
		return nil, fmt.Errorf("查询数据库失败: %w", err)
	}

	// 转换结果
	var results []MovieResult
	for _, v := range videos {
		resolution := parseResolution(v.TorrentName)
		results = append(results, MovieResult{
			ID:          v.ID,
			Name:        v.Name,
			TorrentName: v.TorrentName,
			Resolution:  resolution,
			Type:        v.Type,
			Web:         v.Web,
			Magnet:      v.Magnet,
		})
	}

	log.WithCtx(ctx).Infof("搜索完成，找到 %d 个结果", len(results))
	return results, nil
}

// DownloadResult 下载结果
type DownloadResult struct {
	Success     bool   `json:"success"`
	Message     string `json:"message"`
	GID         string `json:"gid,omitempty"`
	MovieName   string `json:"movie_name,omitempty"`
	TorrentName string `json:"torrent_name,omitempty"`
}

// DownloadVideoByID 通过视频ID下载（支持电影和电视剧）
func (s *MovieService) DownloadVideoByID(ctx context.Context, id int32) (*DownloadResult, error) {
	log.WithCtx(ctx).Infof("开始下载视频，ID: %d", id)

	// 获取aria2客户端
	client, err := s.getAria2Client()
	if err != nil {
		return nil, err
	}

	// 从数据库获取视频信息 (DB 失败属于系统错误, 返回 Go error)
	video, err := s.getVideoByID(id)
	if err != nil {
		return nil, fmt.Errorf("获取视频信息失败: %w", err)
	}

	if video.Magnet == "" {
		return &DownloadResult{
			Success: false,
			Message: "该视频没有磁力链接",
		}, nil
	}

	// 开始下载 (aria2 RPC 失败属于系统错误, 返回 Go error)
	gid, err := client.DownloadByWithVideo(ctx, video, video.Magnet)
	if err != nil {
		return nil, fmt.Errorf("添加下载任务失败: %w", err)
	}

	// 更新下载状态
	err = model.NewMovieDB().UpdateFeedVideoDownloadByID(video.ID, 1)
	if err != nil {
		log.WithCtx(ctx).Errorf("更新下载状态失败: %v", err)
	}

	return &DownloadResult{
		Success:     true,
		Message:     "下载任务已添加",
		GID:         gid,
		MovieName:   video.Name,
		TorrentName: video.TorrentName,
	}, nil
}

// DownloadVideoByName 通过视频名称下载（同时搜索电影和电视剧）
func (s *MovieService) DownloadVideoByName(ctx context.Context, name string) (*DownloadResult, error) {
	log.WithCtx(ctx).Infof("开始下载视频，名称: %s", name)

	// 获取aria2客户端
	client, err := s.getAria2Client()
	if err != nil {
		return nil, err
	}

	// 先搜索电影
	videos, err := model.NewMovieDB().GetFeedVideoMovieByNames(ctx, name)
	if err != nil && !errors.Is(err, model.ErrMoviesNotFound) {
		return nil, fmt.Errorf("查询电影数据库失败: %w", err)
	}

	// 如果没有找到电影，搜索电视剧
	if len(videos) == 0 {
		videos, err = model.NewMovieDB().GetFeedVideoTVByNames(ctx, name)
		if err != nil && !errors.Is(err, model.ErrTVNotFound) {
			return nil, fmt.Errorf("查询电视剧数据库失败: %w", err)
		}
	}

	if len(videos) == 0 {
		return &DownloadResult{
			Success: false,
			Message: "未找到视频: " + name,
		}, nil
	}

	// 选择第一个视频进行下载
	video := videos[0]

	if video.Magnet == "" {
		return &DownloadResult{
			Success: false,
			Message: "该视频没有磁力链接",
		}, nil
	}

	// 开始下载 (aria2 RPC 失败属于系统错误, 返回 Go error)
	gid, err := client.DownloadByWithVideo(ctx, video, video.Magnet)
	if err != nil {
		return nil, fmt.Errorf("添加下载任务失败: %w", err)
	}

	// 更新下载状态
	err = model.NewMovieDB().UpdateFeedVideoDownloadByID(video.ID, 1)
	if err != nil {
		log.WithCtx(ctx).Errorf("更新下载状态失败: %v", err)
	}

	return &DownloadResult{
		Success:     true,
		Message:     "下载任务已添加",
		GID:         gid,
		MovieName:   video.Name,
		TorrentName: video.TorrentName,
	}, nil
}

// DownloadByMagnet 通过磁力链接下载
func (s *MovieService) DownloadByMagnet(ctx context.Context, magnet string) (result *DownloadResult, err error) {
	log.WithCtx(ctx).Infof("开始通过链接下载: %s", magnet)

	// 格式校验: 仅支持磁力链接与 .torrent 文件直链 (格式问题属于业务结果, 不是系统错误)
	validateErr := validateDownloadURL(magnet)
	if validateErr != nil {
		// 格式校验失败属于业务结果(Success=false), 不是系统错误, 显式清空 err
		result = &DownloadResult{
			Success: false,
			Message: validateErr.Error(),
		}
		err = nil
		//nolint:nilerr // 格式校验失败属于业务结果(Success=false), 有意不返回错误
		return result, err
	}

	// 获取aria2客户端
	client, err := s.getAria2Client()
	if err != nil {
		return nil, err
	}

	// 去重: 磁链按 infoHash 在活动/等待队列查重, 已有任务则不重复添加
	if infoHash := extractInfoHash(magnet); infoHash != "" {
		existingGid, found, dedupErr := client.FindByInfoHash(infoHash)
		switch {
		case dedupErr != nil:
			log.WithCtx(ctx).Warnf("按 infoHash 查重失败, 继续添加: %v", dedupErr)
		case found:
			return &DownloadResult{
				Success:   true,
				Message:   "该链接已在下载队列中, 未重复添加",
				GID:       existingGid,
				MovieName: "磁力链接下载",
			}, nil
		}
	}

	// 创建一个虚拟的视频对象用于下载
	video := &types.FeedVideo{
		Name: "磁力链接下载",
		FeedVideoBase: types.FeedVideoBase{
			Magnet: magnet,
		},
	}

	// 开始下载 (aria2 RPC 失败属于系统错误, 返回 Go error)
	gid, err := client.DownloadByWithVideo(ctx, video, magnet)
	if err != nil {
		return nil, fmt.Errorf("添加下载任务失败: %w", err)
	}

	return &DownloadResult{
		Success:   true,
		Message:   "下载任务已添加",
		GID:       gid,
		MovieName: "磁力链接下载",
	}, nil
}

// validateDownloadURL 校验下载链接格式: 仅支持磁力链接(magnet:?)与 .torrent 文件直链(http/https)
func validateDownloadURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "magnet:?") {
		return nil
	}
	if u, err := url.Parse(trimmed); err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") &&
		strings.HasSuffix(u.Path, ".torrent") {
		return nil
	}
	return ErrUnsupportedLinkFormat
}

// extractInfoHash 从磁力链接提取 BT info hash, 统一转为小写 hex(实现见 types.BTihFromMagnet)
func extractInfoHash(magnet string) string {
	return types.BTihFromMagnet(magnet)
}

// DownloadProgress 下载进度信息
type DownloadProgress struct {
	GID           string `json:"gid"`
	FileName      string `json:"file_name"`
	Status        string `json:"status"`
	TotalSize     string `json:"total_size"`
	Completed     string `json:"completed"`
	Progress      string `json:"progress"`
	DownloadSpeed string `json:"download_speed,omitempty"`
	UploadSpeed   string `json:"upload_speed,omitempty"`
	ErrorMsg      string `json:"error_msg,omitempty"`
}

// GetDownloadProgress 获取下载进度
func (s *MovieService) GetDownloadProgress(ctx context.Context, gid string) ([]DownloadProgress, error) {
	log.WithCtx(ctx).Infof("获取下载进度，GID: %s", gid)

	// 获取aria2客户端
	client, err := s.getAria2Client()
	if err != nil {
		return nil, err
	}

	// 获取所有活动任务
	files := client.CurrentActiveAndStopFiles()
	if len(files) == 0 {
		return []DownloadProgress{}, nil
	}

	var results []DownloadProgress
	for _, f := range files {
		progress := DownloadProgress{
			GID:       f.GID,
			FileName:  f.FileName,
			Status:    f.Status,
			TotalSize: f.Size,
			Completed: f.Completed,
			Progress:  f.Completed,
		}

		// 如果指定了GID，只返回该任务
		if gid != "" && f.GID == gid {
			return []DownloadProgress{progress}, nil
		}

		results = append(results, progress)
	}

	// 如果指定了GID但没找到
	if gid != "" {
		return nil, fmt.Errorf("%w: %s", ErrDownloadTaskNotFound, gid)
	}

	return results, nil
}

// GetAllDownloadProgress 获取所有下载任务进度
func (s *MovieService) GetAllDownloadProgress(ctx context.Context) ([]DownloadProgress, error) {
	log.WithCtx(ctx).Info("获取所有下载任务进度")

	// 获取aria2客户端
	client, err := s.getAria2Client()
	if err != nil {
		return nil, err
	}

	// 获取所有活动和已停止的任务
	files := client.CurrentActiveAndStopFiles()
	if len(files) == 0 {
		return []DownloadProgress{}, nil
	}

	var results []DownloadProgress
	for _, f := range files {
		results = append(results, DownloadProgress{
			GID:       f.GID,
			FileName:  f.FileName,
			Status:    f.Status,
			TotalSize: f.Size,
			Completed: f.Completed,
			Progress:  f.Completed,
			ErrorMsg:  f.ErrorMsg,
		})
	}

	log.WithCtx(ctx).Infof("找到 %d 个下载任务", len(results))
	return results, nil
}

// RemoveDownloadTask 删除下载任务
func (s *MovieService) RemoveDownloadTask(ctx context.Context, gid string, force bool) error {
	log.WithCtx(ctx).Infof("删除下载任务，GID: %s, 强制: %v", gid, force)

	// 获取aria2客户端
	client, err := s.getAria2Client()
	if err != nil {
		return err
	}

	// 删除任务
	if force {
		if err := client.ForceRemoveTask(gid); err != nil {
			return fmt.Errorf("ForceRemoveTask: %w", err)
		}
		return nil
	}
	if err := client.RemoveTask(gid); err != nil {
		return fmt.Errorf("RemoveTask: %w", err)
	}
	return nil
}

func (s *MovieService) PlayableTodayMovieTV(ctx context.Context) ([]MovieResult, error) {
	log.WithCtx(ctx).Infof("开始检查")
	// 今日凌晨整点
	start := getTodayStartTimestamp()

	// 从数据库获取搜索结果
	videos, err := model.NewMovieDB().FetchPlayableVideosAndUpdate(ctx, true, time.Unix(start, 0))
	if err != nil {
		return nil, fmt.Errorf("查询数据库失败: %w", err)
	}

	// 转换结果
	var results []MovieResult
	for _, v := range videos {
		results = append(results, MovieResult{
			//nolint:gosec // G115: TMDB id 为官方分配的 32 位安全值, 远小于 int32 上限
			ID:   int32(v.ID),
			Name: v.Names,
			Type: v.Type,
		})
	}

	log.WithCtx(ctx).Infof("搜索完成，找到 %d 个结果", len(results))
	return results, nil
}

// CheckMovieIsPlayable 检查电影是否可播放
func (s *MovieService) CheckMovieIsPlayable(ctx context.Context, movieName string) (bool, error) {
	log.WithCtx(ctx).Infof("开始检查:%s", movieName)
	movies, err := s.tmdbClient.GetSearchMovies(ctx, movieName)
	if err != nil {
		return false, fmt.Errorf("搜索电影失败: %w", err)
	}
	if len(movies) == 0 {
		return false, fmt.Errorf("%w: %s", ErrMovieNotFound, movieName)
	}
	providers, err := s.tmdbClient.GetMovieWatchProviders(ctx, int(movies[0].ID))
	if err != nil {
		return false, fmt.Errorf("获取电影播放提供者失败: %w", err)
	}
	if tmdb.HasWatchProviders(providers) {
		log.WithCtx(ctx).Infof("电影 %s 可播放", movieName)
		return true, nil
	}
	return false, nil
}

// SeasonInfo 季信息
type SeasonInfo struct {
	SeasonNumber int     `json:"season_number"`
	Name         string  `json:"name"`
	AirDate      string  `json:"air_date,omitempty"`
	EpisodeCount int     `json:"episode_count"`
	Overview     string  `json:"overview,omitempty"`
	VoteAverage  float64 `json:"vote_average"`
}

// WatchlistItem 收藏列表条目
type WatchlistItem struct {
	ID           int          `json:"id"`
	Title        string       `json:"title"`
	ReleaseDate  string       `json:"release_date,omitempty"`
	FirstAirDate string       `json:"first_air_date,omitempty"`
	Overview     string       `json:"overview"`
	VoteAverage  float64      `json:"vote_average"`
	Type         string       `json:"type"` // movie 或 tv
	SeasonInfo   []SeasonInfo `json:"seasonInfo,omitempty"`
}

// GetWatchlistMovies 获取TMDB收藏的电影列表
func (s *MovieService) GetWatchlistMovies(ctx context.Context, page int) ([]WatchlistItem, int, int, error) {
	log.WithCtx(ctx).Infof("开始获取TMDB收藏电影列表，页码: %d", page)

	if page <= 0 {
		page = 1
	}

	response, err := s.tmdbClient.GetWatchlistMovies(ctx, page)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("获取收藏电影列表失败: %w", err)
	}

	var results []WatchlistItem
	for _, movie := range response.Results {
		results = append(results, WatchlistItem{
			ID:          movie.ID,
			Title:       movie.Title,
			ReleaseDate: movie.ReleaseDate,
			Overview:    movie.Overview,
			VoteAverage: movie.VoteAverage,
			Type:        "movie",
		})
	}

	log.WithCtx(ctx).Infof("获取收藏电影列表完成，共 %d 个结果，总页数: %d", len(results), response.TotalPages)
	return results, response.TotalPages, response.TotalResults, nil
}

// GetWatchlistTV 获取TMDB收藏的电视剧列表
func (s *MovieService) GetWatchlistTV(ctx context.Context, page int) ([]WatchlistItem, int, int, error) {
	log.WithCtx(ctx).Infof("开始获取TMDB收藏电视剧列表，页码: %d", page)

	if page <= 0 {
		page = 1
	}

	response, err := s.tmdbClient.GetWatchlistTV(ctx, page)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("获取收藏电视剧列表失败: %w", err)
	}

	// 批量查本地 tmdb_video 表补季信息, 替代逐条实时调 GetTVDetails (N+1)
	localSeasons, err := s.fetchLocalTVSeasons(ctx, response.Results)
	if err != nil {
		log.WithCtx(ctx).Warnf("查询本地季信息失败, 季信息将为空: %v", err)
		localSeasons = nil
	}

	var results []WatchlistItem
	for _, tv := range response.Results {
		results = append(results, WatchlistItem{
			ID:           tv.ID,
			Title:        tv.Name,
			FirstAirDate: tv.FirstAirDate,
			Overview:     tv.Overview,
			VoteAverage:  tv.VoteAverage,
			Type:         "tv",
			SeasonInfo:   localSeasons[tv.ID],
		})
	}

	log.WithCtx(ctx).Infof("获取收藏电视剧列表完成，共 %d 个结果，总页数: %d", len(results), response.TotalPages)
	return results, response.TotalPages, response.TotalResults, nil
}

// CheckTVEpisodeIsPlayable 检查电视剧某季某集是否可播放
func (s *MovieService) CheckTVEpisodeIsPlayable(ctx context.Context, tvName string, season int, episode int) (*EpisodeWatchInfo, error) {
	log.WithCtx(ctx).Infof("开始检查: %s S%02dE%02d", tvName, season, episode)

	// 搜索电视剧
	shows, err := s.tmdbClient.GetSearchTVShow(ctx, tvName)
	if err != nil {
		return nil, fmt.Errorf("搜索电视剧失败: %w", err)
	}
	if len(shows) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrTVShowNotFound, tvName)
	}

	tvID := int(shows[0].ID)

	// 获取该集的观看提供商
	providers, err := s.tmdbClient.GetTVEpisodeWatchProviders(ctx, tvID, season, episode)
	if err != nil {
		return nil, fmt.Errorf("获取电视剧集观看提供商失败: %w", err)
	}

	info := &EpisodeWatchInfo{
		TVName:        shows[0].Name,
		SeasonNumber:  season,
		EpisodeNumber: episode,
		IsPlayable:    tmdb.HasWatchProviders(providers),
	}

	// 提取提供商名称
	if info.IsPlayable {
		var providerNames []string
		for country, result := range providers.Results {
			if result.Flatrate != nil {
				for _, p := range *result.Flatrate {
					providerNames = append(providerNames, fmt.Sprintf("%s(%s)", p.ProviderName, country))
				}
			}
		}
		if len(providerNames) > 0 {
			info.Providers = strings.Join(providerNames, ", ")
		}
	}

	log.WithCtx(ctx).Infof("检查完成: %s S%02dE%02d 可播放: %v", tvName, season, episode, info.IsPlayable)
	return info, nil
}

// getAria2Client 获取aria2客户端（懒加载）
// 初始化失败时不缓存, 允许下次调用重试
func (s *MovieService) getAria2Client() (*aria2.Aria2, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aria2Client == nil {
		client, err := aria2.NewAria2(config.Config().Downloader.Aria2Label)
		if err != nil {
			return nil, fmt.Errorf("aria2客户端初始化失败: %w", err)
		}
		s.aria2Client = client
	}
	return s.aria2Client, nil
}

// MovieResult 电影搜索结果
type MovieResult struct {
	ID          int32  `json:"id"`
	Name        string `json:"name"`
	TorrentName string `json:"torrent_name,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
	Type        string `json:"type"`
	Web         string `json:"web,omitempty"`
	Magnet      string `json:"magnet,omitempty"`
}

var (
	// ErrUnsupportedLinkFormat 下载链接既不是磁力也不是 .torrent 直链
	ErrUnsupportedLinkFormat = errors.New("不支持的链接格式: 仅支持磁力链接(magnet:?)或 .torrent 文件直链")
	// ErrDownloadTaskNotFound aria2 队列中无对应 GID 的任务
	ErrDownloadTaskNotFound = errors.New("未找到对应 GID 的下载任务")
	// ErrMovieNotFound TMDB 搜索无电影结果
	ErrMovieNotFound = errors.New("未找到电影")
	// ErrTVShowNotFound TMDB 搜索无电视剧结果
	ErrTVShowNotFound = errors.New("未找到电视剧")
)

// getVideoByID 通过ID获取视频信息
func (s *MovieService) getVideoByID(id int32) (*types.FeedVideo, error) {
	db := model.NewMovieDB()
	var video types.FeedVideo
	result := db.GetDB().Where("id = ?", id).First(&video)
	if result.Error != nil {
		return nil, fmt.Errorf("未找到ID为 %d 的视频: %w", id, result.Error)
	}
	return &video, nil
}

// 获取今日凌晨时间戳
func getTodayStartTimestamp() int64 {
	now := time.Now()
	year, month, day := now.Date()
	todayStart := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	return todayStart.Unix()
}

// PlayableTodayMovieTV 获取最近24小时内更新为可播放状态的电影或电视剧

// fetchLocalTVSeasons 从本地 tmdb_video 表批量取电视剧季信息
// row_data 列存 TMDB 详情完整 JSON, 用 JSON_EXTRACT(row_data,'$.id') 精确匹配 TMDB id,
// 单次查询替代 N 次实时 API 调用; 未入库的新收藏季信息为空
func (s *MovieService) fetchLocalTVSeasons(ctx context.Context, items []types.WatchlistTVItem) (map[int][]SeasonInfo, error) {
	if len(items) == 0 {
		return map[int][]SeasonInfo{}, nil
	}
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}

	var rows []types.TMDBVideo
	result := model.NewMovieDB().GetDB().
		Where("type = ? AND JSON_EXTRACT(row_data, '$.id') IN ?", "tv", ids).
		Find(&rows)
	if result.Error != nil {
		return nil, fmt.Errorf("查询本地tmdb_video失败: %w", result.Error)
	}

	seasonsMap := make(map[int][]SeasonInfo, len(rows))
	for i := range rows {
		var detail types.TmDBTVDetailData
		if err := json.Unmarshal([]byte(rows[i].RowData), &detail); err != nil {
			log.WithCtx(ctx).Warnf("解析row_data失败, imdbID: %s, err: %v", rows[i].ImdbID, err)
			continue
		}
		var seasons []SeasonInfo
		for _, season := range detail.Seasons {
			seasons = append(seasons, SeasonInfo{
				SeasonNumber: season.SeasonNumber,
				Name:         season.Name,
				AirDate:      season.AirDate,
				EpisodeCount: season.EpisodeCount,
				Overview:     season.Overview,
				VoteAverage:  season.VoteAverage,
			})
		}
		seasonsMap[detail.ID] = seasons
	}
	return seasonsMap, nil
}

// EpisodeWatchInfo 单集观看信息
type EpisodeWatchInfo struct {
	TVName        string `json:"tv_name"`
	SeasonNumber  int    `json:"season_number"`
	EpisodeNumber int    `json:"episode_number"`
	IsPlayable    bool   `json:"is_playable"`
	Providers     string `json:"providers,omitempty"`
}

// resolutionReg 分辨率正则表达式
var resolutionReg = regexp.MustCompile(`(2160p|2160P|1080p|1080P|720p|720P|4K)`)

// parseResolution 解析分辨率
func parseResolution(torrentName string) string {
	matches := resolutionReg.FindStringSubmatch(torrentName)
	if len(matches) > 1 {
		return matches[1]
	}
	return "未知"
}

func tokenAuth(next http.Handler, apiKey string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("token")
		log.WithCtx(r.Context()).Debug("token:", token)
		if token != apiKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
