package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"movieSpider/internal/tools"
	"movieSpider/internal/types"

	"github.com/youcd/toolkit/log"
	"gorm.io/gorm"
)

// CreatTMDBVideo 创建TMDB视频
//
//	@Description: 创建TMDB视频
//	@receiver m
//	@param video
//	@return err
func (m *MovieDB) CreatTMDBVideo(ctx context.Context, video *types.TMDBVideo) (err error) {
	if video == nil {
		return ErrVideoIsNil
	}
	v, err := m.FetchOneTMDBVideoByImdbID(ctx, video.ImdbID)
	if err != nil {
		// 忽略 错误信息： sql: no rows in result set
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.WithCtx(ctx).Errorf("video.ImdbID : %s,err: %s", video.ImdbID, err)
		}
	}

	if v != nil {
		log.WithCtx(ctx).Debugf("CreatTMDBVideo已存在 %#v", v)
		// 将该记录变更为 可播放
		// if err = m.UpdateTMDBVideo(video); err != nil {
		//	log.WithCtx(ctx).Error(err)
		//}
		return ErrDataExist
	}

	if video.Names == "null" {
		log.WithCtx(ctx).Errorf("CreatTMDBVideo 数据错误. video: %#v", video)
		//nolint:nakedret // err 已由上面赋值, 命名返回值直接复用
		return
	}

	err = m.db.Model(&types.TMDBVideo{}).WithContext(ctx).Create(video).Error
	if err != nil {
		return fmt.Errorf("CreatTMDBVideo 数据已添加. video: %#v, err: %w", video, err)
	}
	log.WithCtx(ctx).Debugf("CreatTMDBVideo 数据已添加. video: %#v", video)
	//nolint:nakedret // 成功路径, err 为零值命名返回值
	return
}

// FetchOneTMDBVideoByImdbID 根据ImdbID获取TMDB视频
//
//	@Description: 根据ImdbID获取TMDB视频
//	@receiver m
//	@param ImdbID
//	@return video
//	@return err
func (m *MovieDB) FetchOneTMDBVideoByImdbID(ctx context.Context, imdbID string) (video *types.TMDBVideo, err error) {
	err = m.db.Model(&types.TMDBVideo{}).WithContext(ctx).Where("imdb_id=?", imdbID).Scan(&video).Error
	if err != nil {
		return nil, err
	}
	log.WithCtx(ctx).Debugf("FetchOneTMDBVideoByImdbID video: %#v", video)
	return
}

// UpdateTMDBVideo 更新TMDB视频
//
//	@Description: 更新TMDB视频
//	@receiver m
//	@param video
//	@return err
func (m *MovieDB) UpdateTMDBVideo(ctx context.Context, video *types.TMDBVideo) (err error) {
	if video == nil {
		return ErrVideoIsNil
	}
	video.Timestamp = time.Now().Unix()

	err = m.db.Model(&types.TMDBVideo{}).WithContext(ctx).Where("imdb_id = ?", video.ImdbID).Updates(video).Error
	if err != nil {
		return fmt.Errorf("更新失败, video: %#v, err: %w", video, err)
	}
	return
}

// FetchTMDBVideoByType 通过类型获取TMDB视频
//
//	@Description:
//	@receiver m
//	@param typ
//	@return nameList
//	@return err
func (m *MovieDB) FetchTMDBVideoByType(ctx context.Context, typ types.VideoType) (nameList map[*types.TMDBVideo][]string, err error) {
	nameList = make(map[*types.TMDBVideo][]string)

	var videos []*types.TMDBVideo
	// 时间范围限制在近一年
	end := time.Now().Unix()
	start := time.Now().AddDate(-1, 0, 0).Unix()
	result := m.db.Model(&types.TMDBVideo{}).WithContext(ctx).Where("type = ? and timestamp >= ? and timestamp <= ?", typ.String(), start, end).Find(&videos)
	if result.Error != nil {
		return nil, result.Error
	}
	for _, video := range videos {
		var names []string
		err = json.Unmarshal([]byte(video.Names), &names)
		if err != nil {
			log.WithCtx(ctx).Error(err)
			continue
		}
		var n []string
		for _, name := range names {
			if !tools.ContainsChinese(name) {
				n = append(n, name)
			}
		}
		if len(n) != 0 {
			nameList[video] = n
		}
	}
	return
}

// FetchThisYearVideo 获取今年的视频
//
//	@Description: 获取今年的视频
//	@receiver m
//	@return []types.TMDBVideo
//	@return error
func (m *MovieDB) FetchThisYearVideo(ctx context.Context) ([]*types.TMDBVideo, error) {
	thisYear := time.Now().Format("2006")
	var videos []*types.TMDBVideo
	//nolint:perfsprint // 单次查询, Sprintf 比手拼 "%%" 可读性更好
	err := m.db.Model(&types.TMDBVideo{}).WithContext(ctx).Where("date_published like  ?", fmt.Sprintf("%s%%", thisYear)).Find(&videos).Error
	if err != nil {
		return nil, err
	}
	return videos, nil
}

// FetchPlayableVideos 通过播放状态查找视频
//
//	@Description: 获取 playable=false 的视频列表
//	@receiver m
//	@return []*types.TMDBVideo
//	@return error
func (m *MovieDB) FetchPlayableVideos(ctx context.Context, p bool) ([]*types.TMDBVideo, error) {
	var flag string
	if p {
		flag = "true"
	} else {
		flag = "false"
	}
	var videos []*types.TMDBVideo

	err := m.db.Model(&types.TMDBVideo{}).WithContext(ctx).Where("playable = ?", flag).Find(&videos).Error
	if err != nil {
		return nil, fmt.Errorf("获取不可播放视频失败: %w", err)
	}
	return videos, nil
}

func (m *MovieDB) FetchPlayableVideosAndUpdate(ctx context.Context, p bool, since time.Time) ([]*types.TMDBVideo, error) {
	var flag string
	if p {
		flag = "true"
	} else {
		flag = "false"
	}
	var videos []*types.TMDBVideo

	err := m.db.Model(&types.TMDBVideo{}).WithContext(ctx).Where("playable = ? and update_time >= ?", flag, since).Find(&videos).Error
	if err != nil {
		return nil, fmt.Errorf("获取不可播放视频失败: %w", err)
	}
	return videos, nil
}

// UpdatePlayableStatus 更新视频的播放状态
//
//	@Description: 更新 playable 和 update 字段
//	@receiver m
//	@param imdbID
//	@return error
func (m *MovieDB) UpdatePlayableStatus(ctx context.Context, imdbID string) error {
	err := m.db.Model(&types.TMDBVideo{}).WithContext(ctx).Where("imdb_id = ?", imdbID).Updates(map[string]any{
		"playable": "true",
	}).Error
	if err != nil {
		return fmt.Errorf("更新播放状态失败, imdbID: %s, err: %w", imdbID, err)
	}
	log.WithCtx(ctx).Infof("更新播放状态成功, imdbID: %s", imdbID)
	return nil
}
