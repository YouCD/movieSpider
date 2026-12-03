package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"movieSpider/internal/tools"
	"movieSpider/internal/types"

	"github.com/youcd/toolkit/log"
)

// FindLikeTVFromFeedVideo
//
//	@Description: 从feed_video表中查找电视剧
//	@receiver m
//	@param name
//	@return videos
//	@return err
func (m *MovieDB) FindLikeTVFromFeedVideo(name string) (videos []*types.FeedVideo, err error) {
	result := m.db.Model(&types.FeedVideo{}).Select("id,name").Where(" name like ?", fmt.Sprintf("%%%s%%", name)).Find(&videos)
	if result.Error != nil {
		return nil, fmt.Errorf("FindLikeTVFromFeedVideo,err %w", err)
	}
	return
}

func (m *MovieDB) GetFeedVideoByName(name string) (*types.FeedVideo, error) {
	var video *types.FeedVideo
	err := m.db.Model(&types.FeedVideo{}).Where("torrent_name = ?", name).First(&video).Error
	if err != nil {
		return nil, err
	}
	return video, err
}

// GetFeedVideoTVByNames 通过 名称 获取 feedVideo tv
//
//	@Description: 第1轮只查tv未下载候选; 第2/3轮回退到 download !=1 且放宽 type
//	(可跨查到 movie 行), 中文名整轮跳过(LIKE 模糊匹配对中文名命中率低)
//	@receiver m
//	@param names
//	@return videos
//	@return err
func (m *MovieDB) GetFeedVideoTVByNames(ctx context.Context, names ...string) ([]*types.FeedVideo, error) {
	suffix := func(name string) string { return name + "%" }
	return m.searchFeedVideos(
		ctx, ErrTVNotFound, names,
		feedSearchRound{query: `name like ? and magnet!="" and  type="tv" and download=0`, buildArg: func(n string) string { return "%" + n + "%" }, skipChinese: true},
		feedSearchRound{query: `name like ? and magnet!="" and download !=1 and type="movie"`, buildArg: suffix, skipChinese: true},
		feedSearchRound{query: `name like ? and magnet!="" and download !=1`, buildArg: suffix, skipChinese: true},
	)
}

var (
	ErrMoviesNotFound = errors.New("movies not found")
	ErrTVNotFound     = errors.New("TV Not Found")
)

// feedSearchRound 描述一轮 feed 查找: SQL 模板 + 参数构造 + 是否跳过中文名
type feedSearchRound struct {
	query       string // 带 ? 占位符的 SQL
	buildArg    func(name string) string
	skipChinese bool
}

// searchFeedVideos 按轮次顺序查找 feed_video, 任一轮命中即返回该轮结果;
// 全部落空时返回 notFoundErr。每个名字单独查询, 结果累积 (避免后面的查询覆盖前面的结果)。
func (m *MovieDB) searchFeedVideos(ctx context.Context, notFoundErr error, names []string, rounds ...feedSearchRound) ([]*types.FeedVideo, error) {
	for i, r := range rounds {
		log.WithCtx(ctx).Debugf("第%d轮查找, 未找到时错误: %v, sql: %s, names: %v", i+1, notFoundErr, r.query, names)
		var videos []*types.FeedVideo
		for _, n := range names {
			if r.skipChinese && tools.ContainsChinese(n) {
				continue
			}
			log.WithCtx(ctx).Debugf("searchFeedVideos 获取数据: %s.", n)
			var batch []*types.FeedVideo
			result := m.db.Model(&types.FeedVideo{}).WithContext(ctx).Where(r.query, r.buildArg(n)).Find(&batch)
			if result.Error != nil {
				return nil, fmt.Errorf("查找失败, err:%w", result.Error)
			}
			videos = append(videos, batch...)
		}
		if len(videos) > 0 {
			log.WithCtx(ctx).Debugf("第%d轮命中 种子数:%d names: %#v", i+1, len(videos), names)
			return videos, nil
		}
	}
	return nil, notFoundErr
}

// UpdateFeedVideoDownloadByID
//
//	@Description: 根据id 更新下载状态
//	@receiver m
//	@param id
//	@param isDownload
//	@return err
func (m *MovieDB) UpdateFeedVideoDownloadByID(id int32, isDownload int) (err error) {
	// 定义sql
	err = m.db.Model(&types.FeedVideo{}).Where("id=?", id).Updates(types.FeedVideo{Download: isDownload}).Error
	if err != nil {
		return err
	}
	return
}

// CountFeedVideo
//
//	@Description: 统计feed_video表中的数据
//	@receiver m
//	@return counts
//	@return err
func (m *MovieDB) CountFeedVideo() (counts []*types.ReportCount, err error) {
	err = m.db.Model(&types.FeedVideo{}).Select("count(*)  as count ,web ").Group("web").Order("count").Find(&counts).Error
	if err != nil {
		return nil, fmt.Errorf("查找失败, err:%w", err)
	}
	return
}

// FindFeedVideoByMagnet 按磁力链接精确查找 feed 任务。
// 用于进程重启后从 aria2 任务 URIs 反查 feed 表, 恢复下载完成通知追踪。
//
//	@receiver m
//	@param ctx
//	@param magnet
//	@return *types.FeedVideo
//	@return error (未命中时为 gorm.ErrRecordNotFound)
func (m *MovieDB) FindFeedVideoByMagnet(ctx context.Context, magnet string) (*types.FeedVideo, error) {
	var v types.FeedVideo
	err := m.db.WithContext(ctx).Model(&types.FeedVideo{}).Where("magnet = ?", magnet).First(&v).Error
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// FindFeedVideosByBTihs 按 info hash 批量查 feed 任务(磁力链接的 btih 可能是 hex 或 base32 写法, 两种都匹配)
// 单条 OR LIKE 查询扫全表, 仅在进程启动重建下载追踪时调用一次
//
//	@Description: 按 info hash 批量查 feed 任务
//	@receiver m
//	@param ctx
//	@param hexHashes 小写 hex 形式的 info hash 列表
//	@return []*types.FeedVideo
//	@return error
func (m *MovieDB) FindFeedVideosByBTihs(ctx context.Context, hexHashes []string) ([]*types.FeedVideo, error) {
	var videos []*types.FeedVideo
	matched := make(map[string]bool)
	if len(hexHashes) > 0 {
		// 主路径: btih 列有索引, 等值查询毫秒级
		err := m.db.WithContext(ctx).Model(&types.FeedVideo{}).
			Where("btih IN ?", hexHashes).
			// download=0 的待下载行排前, 同一 hash 多条记录时优先取流水线实际入队的那条
			Order("download").
			Limit(5000).
			Find(&videos).Error
		if err != nil {
			return nil, err
		}
		for _, v := range videos {
			matched[v.BTih] = true
		}
	}
	// 回退路径: btih 列为空的历史行(base32 写法或老数据)走磁力前缀 LIKE 全表扫, 只查未命中的 hash
	var missing []string
	for _, h := range hexHashes {
		if !matched[h] {
			missing = append(missing, h)
		}
	}
	if len(missing) > 0 {
		conds := make([]string, 0, len(missing)*2)
		args := make([]any, 0, len(missing)*2)
		for _, h := range missing {
			// 前缀 LIKE: feed 表的磁力全部是 magnet:?xt=urn:btih:<hash>&... 标准格式,
			// 前缀匹配比中缀 LIKE '%...%' 快几十个量级(每行 memcmp vs 子串搜索)
			conds = append(conds, "LOWER(magnet) LIKE ?")
			args = append(args, "magnet:?xt=urn:btih:"+h+"%")
			if b32 := types.BTihToBase32(h); b32 != "" {
				conds = append(conds, "LOWER(magnet) LIKE ?")
				args = append(args, "magnet:?xt=urn:btih:"+strings.ToLower(b32)+"%")
			}
		}
		var fallback []*types.FeedVideo
		err := m.db.WithContext(ctx).Model(&types.FeedVideo{}).
			Where(strings.Join(conds, " OR "), args...).
			Order("download").
			Limit(5000).
			Find(&fallback).Error
		if err != nil {
			return nil, err
		}
		videos = append(videos, fallback...)
	}
	return videos, nil
}

// GetFeedVideoMovieByNames 通过 名称 精确匹配获取 movie 的 feedVideo
//
//	@Description: download = 0 只查未下载候选: =3(已评估压掉) 与 =1(已下载) 不再被重新查到。
//	原实现第1/2轮是同一SQL(仅子句顺序不同), 合并后去掉了这轮死代码
//	@receiver m
//	@param names
//	@return videos
//	@return err
func (m *MovieDB) GetFeedVideoMovieByNames(ctx context.Context, names ...string) ([]*types.FeedVideo, error) {
	eq := func(name string) string { return name }
	return m.searchFeedVideos(
		ctx, ErrMoviesNotFound, names,
		feedSearchRound{query: `name = ? and magnet!="" and type="movie" and download = 0`, buildArg: eq},
		feedSearchRound{query: `name = ? and magnet!="" and download=0`, buildArg: eq},
	)
}

// CreatFeedVideo
//
//	@Description: 创建feed视频
//	@receiver m
//	@param video
//	@return err
func (m *MovieDB) CreatFeedVideo(ctx context.Context, video *types.FeedVideo) (err error) {
	if video.Magnet == "" {
		//nolint:err113 // 错误消息含视频结构, 便于排查上游数据问题
		return fmt.Errorf("CreatFeedVideo Magnet is nill : %#v", video)
	}
	video.Timestamp = time.Now().Unix()
	video.RowData.Valid = true
	// 入库时提取 info hash(小写 hex)存入 btih 列, 供下载追踪恢复走索引查询
	video.BTih = types.BTihFromMagnet(video.Magnet)

	err = m.db.Model(types.FeedVideo{}).WithContext(ctx).Create(video).Error
	if err != nil {
		if isDuplicateEntry(err) {
			log.WithCtx(ctx).Debugf("CreatFeedVideo 数据已存在 video: %#v", video)
			return fmt.Errorf("name: %s type: %s. err:%w", video.Name, video.Type, ErrDataExist)
		}
		return fmt.Errorf("%s err:%w", video.Name, err)
	}
	log.WithCtx(ctx).Debugf("CreatFeedVideo 数据已添加 video.TorrentName: %s", video.TorrentName)
	return
}

// UpdateFeedVideo
//
//	@Description: 更新feed视频 所有字段
//	@receiver m
//	@param video
//	@return err
func (m *MovieDB) UpdateFeedVideo(video *types.FeedVideo) (err error) {
	err = m.db.Model(&types.FeedVideo{}).Where("id=?", video.ID).Updates(video).Error
	if err != nil {
		return err
	}
	return
}

// UpdateFeedVideos
//
//	@Description: 批量更新feed视频 所有字段
//	@receiver m
//	@param videos
//	@return err
func (m *MovieDB) UpdateFeedVideos(ctx context.Context, videos ...*types.FeedVideo) (err error) {
	if len(videos) == 0 {
		return nil
	}
	log.WithCtx(ctx).Debugw("MovieDB", "数据量", len(videos))

	// 使用事务确保数据一致性
	tx := m.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	if tx.Error != nil {
		return tx.Error
	}

	for _, video := range videos {
		result := tx.Model(&types.FeedVideo{}).Where("id=?", video.ID).Updates(video)
		if result.Error != nil {
			tx.Rollback()
			return result.Error
		}
	}
	return tx.Commit().Error
}

func (m *MovieDB) CountFeedVideoByToday() (counts []*types.ReportCount, err error) {
	// select count(*) as cnt, web from feed_video  where timestamp>=1767801600 group by web  ;
	// 获取当前时间
	now := time.Now()
	// 获取今天的年月日
	year, month, day := now.Date()
	// 创建今天00:00:00的时间对象
	todayStart := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	// 获取Unix时间戳
	timestamp := todayStart.Unix()
	err = m.db.Model(&types.FeedVideo{}).Select("count(*) as count, web").Where("timestamp>=?", timestamp).Group("web").Find(&counts).Error
	if err != nil {
		return nil, fmt.Errorf("查找失败, err:%w", err)
	}
	return
}
