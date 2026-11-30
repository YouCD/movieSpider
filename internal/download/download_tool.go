package download

import (
	"context"
	"sort"

	"movieSpider/internal/model"
	"movieSpider/internal/types"

	"github.com/youcd/toolkit/log"
)

// SortByResolution
//
//	@Description: 按分辨率分桶(2160p/1080p), 同档内按抓取时间倒序
//	@Description: 分辨率识别统一走 types.ParseResolution, 与下载历史判定同一套规则
//	@param videos
//	@return videos2160P
//	@return videos1080P
func SortByResolution(videos []*types.FeedVideo) (videos2160P, videos1080P []*types.FeedVideo) {
	if len(videos) < 1 {
		return
	}

	for _, v := range videos {
		switch types.ParseResolution(v.TorrentName) {
		// 如果是2060p 放到 videos2160P 列表
		case 2160:
			videos2160P = append(videos2160P, v)
		// 如果是1080p 放到 videos1080P 列表
		case 1080:
			videos1080P = append(videos1080P, v)
		}
	}
	// 同档内无统一的质量信号(各站点 RowData 结构不同), 按抓取时间倒序, 优先仍在站点活跃的条目
	sortByTimestampDesc(videos2160P)
	sortByTimestampDesc(videos1080P)
	return videos2160P, videos1080P
}

// sortByTimestampDesc 按抓取时间倒序(稳定排序, 同时间保持原顺序)
func sortByTimestampDesc(videos []*types.FeedVideo) {
	sort.SliceStable(videos, func(i, j int) bool {
		return videos[i].Timestamp > videos[j].Timestamp
	})
}

// FilterByResolution
//
//	@Description: 根据清晰度过滤: 先按下载历史去重, 再每档清晰度最多取2个源
//	@param ctx
//	@param movieOrTV
//	@param videos
//	@return needDownload 需要下载的资源
//	@return needRecord 被压掉的资源(同档第3个起/有2160p时的1080p), 只记日志不下载
func FilterByResolution(ctx context.Context, movieOrTV types.VideoType, videos ...*types.FeedVideo) (needDownload, needRecord []*types.FeedVideo) {
	// 1. 在下载历史表中查看是否有此视频的下载记录(含同季全集包抑制)
	inDownloadHistory := FilterByResolutionInDownloadHistory(ctx, videos...)

	// 2. 如果有多个视频 还需要在这一次的视频中过滤出每档清晰度最高的2个
	return FilterVideosByResolution(movieOrTV, inDownloadHistory...)
}

// FilterByResolutionInDownloadHistory
//
//	@Description: 根据清晰度在下载历史表中过滤(批量查询, 无N+1)
//	@param ctx
//	@param videos
//	@return list
func FilterByResolutionInDownloadHistory(ctx context.Context, videos ...*types.FeedVideo) (list []*types.FeedVideo) {
	results := model.NewMovieDB().BatchShouldDownload(videos...)
	for _, video := range videos {
		result := results[int(video.ID)]
		if result.ShouldDownload {
			list = append(list, video)
		} else {
			log.WithCtx(ctx).Debugf("过滤视频: %s, 原因: %s", video.TorrentName, result.Reason)
		}
	}
	return
}

// UpdateFeedVideoAndDownloadHistory
//
//	@Description: 更新 feedVideo 的下载状态为1 记录这一次下载的视频
//	@param video
func UpdateFeedVideoAndDownloadHistory(video *types.FeedVideo) {
	//  更新 feedVideo 的下载状态为1
	err := model.NewMovieDB().UpdateFeedVideoDownloadByID(video.ID, 1)
	if err != nil {
		log.WithCtx(context.Background()).Errorf("更新feedVideo下载状态失败: torrent=%s, name=%s, err: %v", video.TorrentName, video.Name, err)
	}

	//  记录这一次下载的视频
	err = model.NewMovieDB().UpdateOrAddDownloadHistory(video.Convert2DownloadHistory())
	if err != nil {
		log.WithCtx(context.Background()).Errorf("记录下载历史失败: torrent=%s, name=%s, err: %v", video.TorrentName, video.Name, err)
	}
}

// FilterVideosByResolution
//
//	@Description: 根据分辨率过滤, 每档清晰度最多取2个源
//	@param movieOrTV
//	@param videos
//	@return needDownloadFeedVideo  需要下载的资源
//	@return needRecordFeedVideo 被压掉只记录的资源
//
//nolint:nakedret
func FilterVideosByResolution(movieOrTV types.VideoType, videos ...*types.FeedVideo) (needDownloadFeedVideo []*types.FeedVideo, needRecordFeedVideo []*types.FeedVideo) {
	// 如果类型是电影
	if movieOrTV == types.VideoTypeMovie {
		return HandlerMovie(videos...)
	}

	// 如果是电视剧
	if movieOrTV == types.VideoTypeTV {
		// 1. 先根据分辨归类
		Videos2160P, Videos1080P := SortByResolution(videos)
		// 2. 创建一个 map 用来存放需要下载的 feedVideo  key的格式：Name + Season + Episode
		needDownloadFeedVideoMap := make(map[string][]*types.FeedVideo)
		// 3. 一个用来存放 2160P 的桶
		needDownloadFeedVideo2160PMap := make(map[string][]*types.FeedVideo)
		// 4. 一个用来存放 1080P 的桶
		needDownloadFeedVideo1080PMap := make(map[string][]*types.FeedVideo)
		// 5. 把 2160P 的视频放到 needDownloadFeedVideo2160PMap 中
		if len(Videos2160P) > 0 {
			needDownloadFeedVideo2160PMap = HandlerTv(Videos2160P...)
		}
		//  6. 把 1080P 的视频放到 needDownloadFeedVideo1080PMap 中
		if len(Videos1080P) > 0 {
			needDownloadFeedVideo1080PMap = HandlerTv(Videos1080P...)
		}
		// 7. 把 2160P 和 1080P 的视频放到相同的桶中(key 保持 片名|季|集)
		for s, feedVideos := range needDownloadFeedVideo2160PMap {
			needDownloadFeedVideoMap[s] = append(needDownloadFeedVideoMap[s], feedVideos...)
		}
		for s, feedVideos := range needDownloadFeedVideo1080PMap {
			needDownloadFeedVideoMap[s] = append(needDownloadFeedVideoMap[s], feedVideos...)
		}

		// 8. 遍历 needDownloadFeedVideoMap
		for _, feedVideos := range needDownloadFeedVideoMap {
			// 9. 如果这一集tv 有多个视频
			if len(feedVideos) >= 2 {
				// 10. 利用 HandlerMovie 处理这一集tv
				need, Record := HandlerMovie(feedVideos...)
				needDownloadFeedVideo = append(needDownloadFeedVideo, need...)
				needRecordFeedVideo = append(needRecordFeedVideo, Record...)
			} else {
				needDownloadFeedVideo = append(needDownloadFeedVideo, feedVideos...)
			}
		}
	}

	return
}

// HandlerMovie
//
//	@Description: 处理电影类型的视频(也可用于单集电视剧)
//	@param videos
//	@return needDownloadFeedVideo
//	@return needRecordFeedVideo
func HandlerMovie(videos ...*types.FeedVideo) (needDownloadFeedVideo []*types.FeedVideo, needRecordFeedVideo []*types.FeedVideo) {
	Videos2160P, Videos1080P := SortByResolution(videos)
	// 如果 Videos2160P 有 数据
	if len(Videos2160P) > 0 {
		// 如果 Videos2160P 有大于2个片源
		if len(Videos2160P) >= 2 {
			// 前两个放到 needDownloadFeedVideo 列表
			needDownloadFeedVideo = append(needDownloadFeedVideo, Videos2160P[0:2]...)
			// 第3个往后放到 needRecordFeedVideo 列表
			needRecordFeedVideo = append(needRecordFeedVideo, Videos2160P[2:]...)
			// Videos1080P 放到 needRecordFeedVideo 列表
			needRecordFeedVideo = append(needRecordFeedVideo, Videos1080P...)
		} else {
			// 如果 Videos2160P 少于2个片源
			needDownloadFeedVideo = append(needDownloadFeedVideo, Videos2160P...)
			needRecordFeedVideo = append(needRecordFeedVideo, Videos1080P...)
		}
	}
	// 只有没有 2160P 资源时, 才下载 1080P (else if 避免与 2160P 重复下载)
	if len(Videos2160P) == 0 {
		if len(Videos1080P) >= 2 {
			needDownloadFeedVideo = append(needDownloadFeedVideo, Videos1080P[0:2]...)
			needRecordFeedVideo = append(needRecordFeedVideo, Videos1080P[2:]...)
		} else {
			needDownloadFeedVideo = append(needDownloadFeedVideo, Videos1080P...)
		}
	}
	return
}

// HandlerTv
//
//	@Description: 处理电视剧类型的视频, 按 片名+季+集 分桶
//	@param videos
//	@return map[string][]*types.FeedVideo
func HandlerTv(videos ...*types.FeedVideo) map[string][]*types.FeedVideo {
	if len(videos) < 1 {
		return nil
	}
	needDownloadFeedVideoMap := make(map[string][]*types.FeedVideo)
	for _, video := range videos {
		historyObj := video.Convert2DownloadHistory()
		if historyObj == nil {
			continue
		}

		// key 字段间用 | 分隔, 避免 Name/Season/Episode 拼接歧义
		key := historyObj.Name + "|" + historyObj.Season + "|" + historyObj.Episode
		needDownloadFeedVideoMap[key] = append(needDownloadFeedVideoMap[key], video)
	}
	return needDownloadFeedVideoMap
}
