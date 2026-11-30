package download

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"movieSpider/internal/aria2"
	"movieSpider/internal/bus"
	"movieSpider/internal/config"
	"movieSpider/internal/model"
	"movieSpider/internal/spider/searchspider"
	"movieSpider/internal/types"

	"github.com/robfig/cron/v3"
	"github.com/youcd/toolkit/log"
)

type Download struct {
	scheduling string
	types.Resolution
}

func NewDownloader(scheduling string) *Download {
	return &Download{scheduling: scheduling}
}

func (d *Download) DownloadByName(ctx context.Context, name, resolution string) string {
	var wg sync.WaitGroup
	wg.Go(func() {
		feedBt4g := searchspider.NewFeedBt4g(name, d.ResolutionStr2Int(resolution))
		if feedBt4g == nil {
			log.WithCtx(ctx).Error("创建 BT4g 爬虫失败")
			return
		}
		_, err := feedBt4g.Search(ctx)
		if err != nil {
			log.WithCtx(ctx).Error(err)
		}
	})
	wg.Wait()

	// 获取磁力连接
	videos, err := model.NewMovieDB().GetFeedVideoMovieByNames(ctx, []string{name}...)
	if err != nil {
		log.WithCtx(ctx).Error(err)
	}

	// 过滤掉已下载过（相同或更高分辨率）的资源，避免重复下载(批量查询, 无N+1)
	results := model.NewMovieDB().BatchShouldDownload(videos...)
	var filtered []*types.FeedVideo
	for _, v := range videos {
		if results[int(v.ID)].ShouldDownload {
			filtered = append(filtered, v)
		}
	}

	// 与定时任务一致: 每档清晰度只下载最优的1个源
	filtered, _ = FilterByResolution(ctx, types.VideoTypeMovie, filtered...)

	if len(filtered) == 0 {
		return "所有资源已下载过,或没有可下载资源."
	}

	// 推送磁力连接至 aria2
	newAria2, err := aria2.NewAria2(config.Config().Downloader.Aria2Label)
	if err != nil {
		log.WithCtx(ctx).Error(err)
		return "aria2 初始化失败"
	}

	downloadedCount := 0
	for _, v := range filtered {
		if v.Name == "" {
			log.WithCtx(ctx).Warnf("TorrentName: %v ,name is nil", v.TorrentName)
			continue
		}
		gid, err := newAria2.DownloadByWithVideo(ctx, v, v.Magnet)
		if err != nil {
			log.WithCtx(ctx).Error(err)
			continue
		}
		log.WithCtx(ctx).Infof("Downloader: %s 开始下载. GID: %s", v.Name, gid)
		err = model.NewMovieDB().UpdateFeedVideoDownloadByID(v.ID, 1)
		if err != nil {
			log.WithCtx(ctx).Error(err)
		}
		downloadedCount++
	}

	return fmt.Sprintf("已将 %d 资源加入下载.", downloadedCount)
}

func (d *Download) Run(ctx context.Context) {
	if d.scheduling == "" {
		log.WithCtx(ctx).Error("Downloader: Scheduling is null")
		return
	}
	log.WithCtx(ctx).Infof("Downloader: Scheduling is: [%s]", d.scheduling)
	c := cron.New()
	_, err := c.AddFunc(d.scheduling, func() {
		d.downloadTask(ctx)
	})
	if err != nil {
		log.WithCtx(ctx).Error("Downloader: AddFunc is null")
		return
	}
	c.Start()
	<-ctx.Done()
	c.Stop()
	log.WithCtx(ctx).Info("Downloader: Stopped")
}

func (d *Download) downloadTask(ctx context.Context) {
	err := d.download(ctx, types.VideoTypeTV, model.NewMovieDB().GetFeedVideoTVByNames)
	if err != nil {
		log.WithCtx(ctx).Error(err)
	}
	err = d.download(ctx, types.VideoTypeMovie, model.NewMovieDB().GetFeedVideoMovieByNames)
	if err != nil {
		log.WithCtx(ctx).Error(err)
	}
}

// getVideosFunc 定义获取视频的函数类型
type getVideosFunc func(ctx context.Context, names ...string) ([]*types.FeedVideo, error)

func (d *Download) download(ctx context.Context, tvOrMovie types.VideoType, f getVideosFunc) error {
	log.WithCtx(ctx).Infof("%s Downloader working...", tvOrMovie.String())
	videos, err := model.NewMovieDB().FetchTMDBVideoByType(ctx, tvOrMovie)
	if err != nil {
		return fmt.Errorf("FetchTMDBVideoByType,err: %w", err)
	}

	// FilterMap 暂存电视剧名相同的视频
	filterMap := make(map[string][]*types.FeedVideo)

	// 用于收集所有需要更新的 video
	var allVideoList []*types.FeedVideo
	// 归类同一个电视剧名的 feedVideo
	for tmdbVideo, name := range videos {
		log.WithCtx(ctx).Infow(tvOrMovie.String(), "tmdbVideo", tmdbVideo.Names)
		// 在循环内声明 videoList，避免复用导致的脏数据问题
		videoList, err := f(ctx, name...)
		if err != nil {
			log.WithCtx(ctx).Warn(err)
			continue
		}
		if len(videoList) == 0 {
			continue
		}
		log.WithCtx(ctx).Infof("tmdbVideo:%v   种子数: %#v", tmdbVideo.Names, len(videoList))
		// 归类同一个电视剧名的视频
		for _, video := range videoList {
			// 添加imdbID
			video.ImdbID = tmdbVideo.ImdbID
			// 将此次所有feedVideo的下载状态更新为3
			video.Download = 3
			// 如果 feedVideo 不能转化为 downloadHistory 则跳过
			downloadHistory := video.Convert2DownloadHistory()
			if downloadHistory == nil {
				log.WithCtx(ctx).Debugf("TorrentName: %#v 不能转化为 downloadHistory ", video.TorrentName)
				continue
			}
			// 使用 imdbID 作为 key，避免 Names 是 JSON 字符串的问题
			filterMap[tmdbVideo.ImdbID] = append(filterMap[tmdbVideo.ImdbID], video)
			// 收集所有需要更新的 video
			allVideoList = append(allVideoList, video)
		}
	}
	// 批量更新
	if len(allVideoList) > 0 {
		err = model.NewMovieDB().UpdateFeedVideos(ctx, allVideoList...)
		if err != nil {
			log.WithCtx(ctx).Error(err)
		}
	}

	// 根据清晰度、季数和集数过滤
	needDownloadFeedVideo := make([]*types.FeedVideo, 0)
	var needRecordFeedVideo []*types.FeedVideo
	for _, v := range filterMap {
		// 使用参数 tvOrMovie，而不是硬编码 types.VideoTypeTV
		download, record := FilterByResolution(ctx, tvOrMovie, v...)
		needDownloadFeedVideo = append(needDownloadFeedVideo, download...)
		needRecordFeedVideo = append(needRecordFeedVideo, record...)
	}
	// 被压掉的片源只记日志不入库: 下载历史表语义是"已下载",
	// 写入未下载的种子会错误阻塞同清晰度的后续升级
	for _, video := range needRecordFeedVideo {
		log.WithCtx(ctx).Infof("%s 片源被过滤(同档已有更优先片源), 不下载: %s", tvOrMovie.String(), video.TorrentName)
	}

	// 如果没有需要下载的视频则返回
	if len(needDownloadFeedVideo) == 0 {
		log.WithCtx(ctx).Warn("此次没有要下载的tv.")
		return nil
	}

	// 推送磁力连接至 aria2, 只返回成功入队的视频
	added, err := d.aria2Download(ctx, needDownloadFeedVideo...)
	if err != nil {
		log.WithCtx(ctx).Error(err)
	}

	// 更新feedVideo的下载状态，记录这一次下载的视频
	// 只有真正入队成功的才标 download=1 并写历史;
	// 添加失败的重置为 download=0, 下轮 cron 会重新查到并选中重试, 避免幽灵记录把真种子永久拦死
	addedSet := make(map[int32]struct{}, len(added))
	for _, v := range added {
		addedSet[v.ID] = struct{}{}
	}
	for _, v := range needDownloadFeedVideo {
		if _, ok := addedSet[v.ID]; !ok {
			err := model.NewMovieDB().UpdateFeedVideoDownloadByID(v.ID, 0)
			if err != nil {
				log.WithCtx(ctx).Errorf("添加失败行重置 download=0 失败: torrent=%s, err: %v", v.TorrentName, err)
			}
		}
	}
	for _, video := range added {
		log.WithCtx(ctx).Infow(tvOrMovie.String(), "更新", video.TorrentName)
		UpdateFeedVideoAndDownloadHistory(video)
	}
	return nil
}

var ErrVideoIsNil = errors.New("video is nil")

// aria2Download 通过aria2下载, 返回成功入队的视频列表
// 单个视频添加失败(磁力无效/aria2拒绝)只记日志跳过, 不进入返回列表, 由调用方决定其状态处理
func (d *Download) aria2Download(ctx context.Context, videos ...*types.FeedVideo) (added []*types.FeedVideo, err error) {
	if len(videos) < 1 {
		return nil, ErrVideoIsNil
	}
	newAria2, err := aria2.NewAria2(config.Config().Downloader.Aria2Label)
	if err != nil {
		return nil, fmt.Errorf("aria2 初始化失败,err: %w", err)
	}
	for _, v := range videos {
		if v.Name == "" {
			log.WithCtx(ctx).Warnf("TorrentName: %v ,name is nil", v.TorrentName)
			continue
		}
		gid, err := newAria2.DownloadByWithVideo(ctx, v, v.Magnet)
		if err != nil {
			log.WithCtx(ctx).Errorf("aria2 添加失败, 不标记下载状态不写历史: %s, err: %v", v.TorrentName, err)
			continue
		}
		added = append(added, v)

		// 如果开启了tg推送则推送
		if config.Config().TG != nil {
			go func(video *types.FeedVideo, gid string) {
				select {
				case bus.DownloadNotifyChan <- &types.DownloadNotifyVideo{
					FeedVideo: video,
					File:      video.TorrentName,
					Gid:       gid,
				}:
				case <-ctx.Done():
				}
			}(v, gid)
		}

		log.WithCtx(ctx).Infof(" 开始下载: %s. videoType: %s.  GID: %s.", v.TorrentName, v.Type, gid)
	}
	return added, nil
}
