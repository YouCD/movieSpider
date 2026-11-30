package model

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"movieSpider/internal/types"

	mysql "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

var (
	ErrVideoIsNil             = errors.New("video is nil")
	ErrHistoryIsNil           = errors.New("history is nil")
	ErrShouldDownloadRejected = errors.New("should download check rejected")
)

// AddDownloadHistory
//
//	@Description: 添加下载历史
//	@receiver m
//	@param history
//	@return err
func (m *MovieDB) AddDownloadHistory(history *types.DownloadHistory) (err error) {
	if history == nil {
		return ErrHistoryIsNil
	}
	history.Timestamp = time.Now().Unix()

	// 插入数据
	err = m.db.Create(&history).Error
	if err != nil {
		//  如果重复插入，就返回nil
		if isDuplicateEntry(err) {
			return nil
		}
		return err
	}
	return nil
}

// UpdateOrAddDownloadHistory
//
//	@Description: 更新或者添加下载历史
//	@receiver m
//	@param history
//	@return err
func (m *MovieDB) UpdateOrAddDownloadHistory(history *types.DownloadHistory) (err error) {
	if history == nil {
		return ErrHistoryIsNil
	}
	id, exist := m.checkDownloadHistory(history)
	// 如果存在，就更新
	if exist {
		history.Timestamp = time.Now().Unix()

		return m.db.Model(&types.DownloadHistory{}).Where("id=?", id).Updates(history).Error
	}
	// 如果不存在，就插入
	return m.AddDownloadHistory(history)
}

// checkDownloadHistory
//
//	@Description: 检查 是否已存在记录
//	@receiver m
//	@param history
//	@return flag
func (m *MovieDB) checkDownloadHistory(history *types.DownloadHistory) (id int, exist bool) {
	if history == nil {
		return 0, false
	}

	m.db.Model(&types.DownloadHistory{}).Select("id").Where("name=? and type=?  and season=? and episode=?", history.Name, history.Type, history.Season, history.Episode).Scan(&id)
	// 扫描
	if id == 0 {
		return 0, false
	}
	return id, true
}

// ShouldDownloadResult 表示过滤结果
type ShouldDownloadResult struct {
	ShouldDownload bool
	Reason         string // 过滤原因，用于日志记录
}

// historyKey 下载历史唯一键 (name, season, episode)
type historyKey struct {
	name    string
	season  string
	episode string
}

// decideShouldDownload 纯决策: 基于已查到的历史记录判断是否下载, 不访问数据库
// hist 为单集精确匹配的历史, pack 为同季全集包的历史 (仅电视剧单集需要)
func decideShouldDownload(h *types.DownloadHistory, hist, pack *types.DownloadHistory) ShouldDownloadResult {
	if h.Resolution == 0 {
		return ShouldDownloadResult{
			ShouldDownload: false,
			Reason:         "种子名: " + h.TorrentName + ", 分辨率为0, err: " + ErrFeedVideoResolutionTooLow.Error(),
		}
	}

	// 命中单集历史: 已有相同或更高分辨率则跳过, 更高分辨率则升级下载
	if hist != nil {
		if h.Resolution > hist.Resolution {
			return ShouldDownloadResult{
				ShouldDownload: true,
				Reason:         "找到更高分辨率版本: " + strconv.FormatInt(hist.Resolution, 10) + " -> " + strconv.FormatInt(h.Resolution, 10),
			}
		}
		return ShouldDownloadResult{
			ShouldDownload: false,
			Reason:         fmt.Sprintf("已下载过相同或更高分辨率: 当前%d, 历史%d, 种子名: %s", h.Resolution, hist.Resolution, h.TorrentName),
		}
	}

	// 单集未命中: 该季已下载过全集包且分辨率不低于当前 → 跳过, 避免与全集包内容重复下载
	if types.Convert2VideoType(h.Type) == types.VideoTypeTV &&
		h.Episode != types.EpisodeAllSeasons &&
		pack != nil && pack.Resolution >= h.Resolution {
		return ShouldDownloadResult{
			ShouldDownload: false,
			Reason:         fmt.Sprintf("第%s季全集已下载(分辨率%d), 跳过单集: %s", h.Season, pack.Resolution, h.TorrentName),
		}
	}

	return ShouldDownloadResult{ShouldDownload: true, Reason: "新视频，未在下载历史中找到"}
}

// isDuplicateEntry 按 MySQL 错误码 1062 判断唯一键冲突 (部分服务端返回的 1062 错误消息体为空, 不能依赖文本匹配)
func isDuplicateEntry(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// isRecordNotFound 兼容 gorm 未找到记录与 mysql "no rows in result set"
func isRecordNotFound(err error) bool {
	return errors.Is(err, gorm.ErrRecordNotFound) || strings.Contains(err.Error(), "no rows in result set")
}

// FindFeedVideoInDownloadHistory
//
//	@Description: 查找已经下载过的视频（保留原有函数以兼容现有调用）
//	@receiver m
//	@param v
//	@return *types.FeedVideo
//	@return error
func (m *MovieDB) FindFeedVideoInDownloadHistory(v *types.FeedVideo) (*types.FeedVideo, error) {
	result := m.ShouldDownload(v)
	if result.ShouldDownload {
		return v, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrShouldDownloadRejected, result.Reason)
}

// ShouldDownload
//
//	@Description: 判断视频是否应该下载（纯查询，无副作用）
//	@receiver m
//	@param v
//	@return ShouldDownloadResult
func (m *MovieDB) ShouldDownload(v *types.FeedVideo) ShouldDownloadResult {
	if v == nil {
		return ShouldDownloadResult{ShouldDownload: false, Reason: "video is nil"}
	}

	// 将 FeedVideo 转换为 download_history
	downloadHistory := v.Convert2DownloadHistory()
	if downloadHistory == nil {
		return ShouldDownloadResult{
			ShouldDownload: false,
			Reason:         "不能将种子转换为 downloadHistory: " + v.TorrentName,
		}
	}

	// 查询单集历史
	var d types.DownloadHistory
	err := m.db.Model(&types.DownloadHistory{}).
		Where("name=? and season=? and episode=?", downloadHistory.Name, downloadHistory.Season, downloadHistory.Episode).
		First(&d).Error
	if err != nil {
		if !isRecordNotFound(err) {
			return ShouldDownloadResult{ShouldDownload: false, Reason: fmt.Sprintf("查询数据库失败: %v", err)}
		}
		// 单集未命中: 再查同季全集包, 用于抑制单集重复下载
		var pack types.DownloadHistory
		packErr := m.db.Model(&types.DownloadHistory{}).
			Where("name=? and season=? and episode=?", downloadHistory.Name, downloadHistory.Season, types.EpisodeAllSeasons).
			First(&pack).Error
		if packErr != nil && !isRecordNotFound(packErr) {
			return ShouldDownloadResult{ShouldDownload: false, Reason: fmt.Sprintf("查询数据库失败: %v", packErr)}
		}
		packRow := (*types.DownloadHistory)(nil)
		if packErr == nil {
			packRow = &pack
		}
		return decideShouldDownload(downloadHistory, nil, packRow)
	}
	return decideShouldDownload(downloadHistory, &d, nil)
}

// BatchShouldDownload
//
//	@Description: 批量判断是否应该下载, 单次查询下载历史, 替代逐条 ShouldDownload 的 N+1 查询
//	@receiver m
//	@param videos
//	@return 以 FeedVideo.ID 为键的过滤结果
func (m *MovieDB) BatchShouldDownload(videos ...*types.FeedVideo) map[int]ShouldDownloadResult {
	results := make(map[int]ShouldDownloadResult, len(videos))
	type conv struct {
		video *types.FeedVideo
		hist  *types.DownloadHistory
	}
	var convs []conv
	nameSet := make(map[string]struct{}, len(videos))
	var names []string
	for _, v := range videos {
		if v == nil {
			continue
		}
		h := v.Convert2DownloadHistory()
		if h == nil {
			results[int(v.ID)] = ShouldDownloadResult{
				ShouldDownload: false,
				Reason:         "不能将种子转换为 downloadHistory: " + v.TorrentName,
			}
			continue
		}
		convs = append(convs, conv{v, h})
		if _, ok := nameSet[h.Name]; !ok {
			nameSet[h.Name] = struct{}{}
			names = append(names, h.Name)
		}
	}
	if len(convs) == 0 {
		return results
	}

	// 一次查出所有相关片名的下载历史
	var rows []types.DownloadHistory
	err := m.db.Model(&types.DownloadHistory{}).Where("name IN ?", names).Find(&rows).Error
	if err != nil {
		for _, c := range convs {
			results[int(c.video.ID)] = ShouldDownloadResult{ShouldDownload: false, Reason: fmt.Sprintf("查询数据库失败: %v", err)}
		}
		return results
	}
	histMap := make(map[historyKey]*types.DownloadHistory, len(rows))
	for i := range rows {
		histMap[historyKey{rows[i].Name, rows[i].Season, rows[i].Episode}] = &rows[i]
	}
	for _, c := range convs {
		key := historyKey{c.hist.Name, c.hist.Season, c.hist.Episode}
		var packRow *types.DownloadHistory
		if types.Convert2VideoType(c.hist.Type) == types.VideoTypeTV && c.hist.Episode != types.EpisodeAllSeasons {
			packRow = histMap[historyKey{c.hist.Name, c.hist.Season, types.EpisodeAllSeasons}]
		}
		results[int(c.video.ID)] = decideShouldDownload(c.hist, histMap[key], packRow)
	}
	return results
}
