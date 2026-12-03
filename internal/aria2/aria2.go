package aria2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"movieSpider/internal/config"
	"movieSpider/internal/model"
	"movieSpider/internal/tools"
	"movieSpider/internal/types"

	"github.com/spf13/cast"
	"github.com/youcd/toolkit/log"
	"github.com/zyxar/argo/rpc"
)

var (
	aria2Mtx     sync.Mutex
	aria2Clients = map[string]*Aria2{} // 按 label 缓存, 避免单例绑死第一个 label
)

type Aria2 struct {
	aria2Client  rpc.Client
	downloadTask map[string]*types.FeedVideo
	// deadSeeds 记录每个任务的死种扫描状态, 由 ScanDeadSeeds 维护
	deadSeeds map[string]*deadSeedRecord
	mtx       sync.Mutex
}

// ErrAria2LabelNotFound 未找到对应 label 的 aria2 配置
var ErrAria2LabelNotFound = errors.New("未找到对应 label 的 aria2 配置")

// deadSeedRecord 单个任务的死种判定状态
type deadSeedRecord struct {
	consecutiveDead int   // 连续判定为死种的扫描次数
	lastCompleted   int64 // 上次扫描的 completedLength, 用于进度趋势判断
	paused          bool  // 是否已被死种扫描暂停
}

// NewAria2
//
//	@Description: 初始化aria2
//	@param label
//	@return *Aria2
//	@return error
func NewAria2(label string) (*Aria2, error) {
	aria2Mtx.Lock()
	defer aria2Mtx.Unlock()
	if c, ok := aria2Clients[label]; ok {
		return c, nil
	}
	for _, v := range config.Config().Aria2cList {
		if v.Label != label {
			continue
		}
		URL := v.URL + "/jsonrpc"
		if strings.HasSuffix(v.URL, "jsonrpc") {
			URL = v.URL
		}
		client, err := rpc.New(context.Background(), URL, v.Token, 0, nil)
		if err != nil {
			log.WithCtx(context.Background()).Error(err)
			return nil, fmt.Errorf("创建 aria2 客户端: %w", err)
		}
		marshal, err := json.Marshal(config.Config().Aria2cList)
		if err != nil {
			log.WithCtx(context.Background()).Errorf("序列化 aria2 配置失败: %v", err)
		} else {
			log.WithCtx(context.Background()).Debug(string(marshal))
		}
		c := &Aria2{aria2Client: client, downloadTask: make(map[string]*types.FeedVideo), deadSeeds: make(map[string]*deadSeedRecord)}
		aria2Clients[label] = c
		return c, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrAria2LabelNotFound, label)
}

// DownloadByURL
//
//	@Description: 通过url下载
//	@receiver a
//	@param url
//	@return gid
//	@return err
func (a *Aria2) DownloadByURL(url string) (gid string, err error) {
	//nolint:wrapcheck // aria2 RPC 层错误已含上下文, DownloadByURL 为透传
	return a.aria2Client.AddURI([]string{url})
}

var ErrTellStatus = errors.New("TellStatus 超时")

// DownloadByMagnet 添加磁力链接并等待元数据下载完成
// 注意: 轮询期间不能持有 a.mtx, 否则会阻塞 Subscribe 等其他操作
func (a *Aria2) DownloadByMagnet(magnet string) (gid string, err error) {
	// 添加磁链
	MateGid, err := a.aria2Client.AddURI([]string{magnet})
	if err != nil {
		return "", fmt.Errorf("AddURI err:%w", err)
	}

	// 超时时间
	timeout := time.After(5 * time.Minute) // 设置超时时间为10秒
	//  要等种子下载完毕后 再获取活动的下载任务
	for {
		select {
		case <-timeout:
			// 达到超时时间，执行相应的逻辑
			return "", ErrTellStatus
		default:
			time.Sleep(1 * time.Second)
			info, err := a.aria2Client.TellStatus(MateGid, "files", "gid", "status", "errorMessage", "errorCode", "followedBy")
			if err != nil {
				log.WithCtx(context.Background()).Error(err)
				return "", fmt.Errorf("TellStatus err:%w", err)
			}
			// active  waiting   paused   error   complete   removed
			if info.Status == "complete" {
				// 如果有 followedBy 说明是磁链下载的种子
				if len(info.FollowedBy) > 0 {
					return info.FollowedBy[0], nil
				}
				return info.Gid, nil
			}
			if info.Status == "error" {
				if info.ErrorCode == "12" {
					return info.Gid, nil
				}
				msg := fmt.Sprintf("code: %s, msg: %s", info.ErrorCode, info.ErrorMessage)
				log.WithCtx(context.Background()).Error(msg)
				//nolint:err113 // 动态消息含 aria2 RPC 错误码与原文, 是诊断信息
				return "", errors.New(msg)
			}
		}
	}
}

func (a *Aria2) DownloadByWithVideo(ctx context.Context, v *types.FeedVideo, url string) (gid string, err error) {
	gid, err = a.DownloadByMagnet(url)
	if err != nil {
		return "", err
	}
	if v == nil {
		return gid, nil
	}
	a.AddDownloadTask(v, gid)
	//  将下载信息存储到数据库中
	//  updateSeasonInfo 是尽力而为的附属操作(更新季状态), 它的失败不代表磁力添加失败;
	//  若把它的错带出去, 调用方会误判为"aria2 添加失败"而跳过 download=1 标记, 破坏 B1 契约。
	//  因此这里只记日志, 显式返回 gid + nil, 保住"添加成功即标记"的语义。
	err = a.updateSeasonInfo(ctx, v)
	if err != nil {
		log.WithCtx(ctx).Error(err)
	}
	return gid, nil
}

// List
//
//	@Description: 获取当前正在下载的文件列表
//	@receiver a
//	@param url
//	@return gid
//	@return err
func (a *Aria2) List() (infos []rpc.StatusInfo, err error) {
	//nolint:wrapcheck // aria2 RPC 层错误已含上下文, List 为透传
	return a.aria2Client.TellActive()
}

// FindByInfoHash 在活动/等待队列中按 BT info hash 查找已有下载任务
// 命中时返回该任务的 gid; 未命中时 found=false
func (a *Aria2) FindByInfoHash(infoHash string) (gid string, found bool, err error) {
	target := strings.ToLower(strings.TrimSpace(infoHash))
	if target == "" {
		return "", false, nil
	}
	active, err := a.aria2Client.TellActive("gid", "status", "infoHash")
	if err != nil {
		return "", false, fmt.Errorf("TellActive err:%w", err)
	}
	for _, info := range active {
		if strings.EqualFold(info.InfoHash, target) {
			return info.Gid, true, nil
		}
	}
	waiting, err := a.aria2Client.TellWaiting(0, 100, "gid", "status", "infoHash")
	if err != nil {
		return "", false, fmt.Errorf("TellWaiting err:%w", err)
	}
	for _, info := range waiting {
		if strings.EqualFold(info.InfoHash, target) {
			return info.Gid, true, nil
		}
	}
	return "", false, nil
}

// RemoveTask 删除下载任务（支持活动和已完成的任务）
func (a *Aria2) RemoveTask(gid string) error {
	// 先尝试删除活动任务
	_, err := a.aria2Client.Remove(gid)
	if err != nil {
		// 如果删除活动任务失败，尝试删除已完成任务的记录
		_, err = a.aria2Client.RemoveDownloadResult(gid)
		return fmt.Errorf("RemoveDownloadResult: %w", err)
	}
	return nil
}

// ForceRemoveTask 强制删除下载任务（支持活动和已完成的任务）
func (a *Aria2) ForceRemoveTask(gid string) error {
	// 先尝试强制删除活动任务
	_, err := a.aria2Client.ForceRemove(gid)
	if err != nil {
		// 如果删除活动任务失败，尝试删除已完成任务的记录
		_, err = a.aria2Client.RemoveDownloadResult(gid)
		return fmt.Errorf("RemoveDownloadResult: %w", err)
	}
	return nil
}

// CurrentActiveAndStopFiles
//
//	@Description: 获取当前正在下载以及停止下载的文件
//	@receiver a
//	@return completedFiles
func (a *Aria2) CurrentActiveAndStopFiles() []*types.ReportCompletedFiles {
	// 用于去重
	seenGIDs := make(map[string]bool)
	var completedFiles []*types.ReportCompletedFiles

	// 获取已停止下载的文件
	sessionInfo, err := a.aria2Client.TellStopped(0, 100)
	if err != nil && !errors.Is(err, io.EOF) {
		log.WithCtx(context.Background()).Error(err)
		return nil
	}

	completedFiles = a.completedHandler(sessionInfo)
	for _, f := range completedFiles {
		seenGIDs[f.GID] = true
	}

	// 获取正在下载的文件
	ActiveSession, err := a.aria2Client.TellActive()
	if err != nil && !errors.Is(err, io.EOF) {
		log.WithCtx(context.Background()).Error(err)
		return nil
	}
	activeFiles := a.completedHandler(ActiveSession)

	// 添加活动文件，跳过已存在的GID
	for _, f := range activeFiles {
		if !seenGIDs[f.GID] {
			completedFiles = append(completedFiles, f)
		}
	}
	return completedFiles
}

func getFile(info rpc.StatusInfo) string {
	var filename string
	for _, f := range info.Files {
		// 处理 METADATA 类型的文件（磁力链接下载的种子）
		if path, ok := strings.CutPrefix(f.Path, "[METADATA]"); ok {
			// 提取 METADATA 后面的内容作为文件名
			filename = path
			continue
		}
		s := strings.Split(f.Path, "/")

		if len(s) >= 3 {
			filename = s[2]
		}
	}
	return filename
}

// AddDownloadTask
//
//	@Description: 添加下载任务
//	@receiver a
//	@param feedVideo
//	@param gid
func (a *Aria2) AddDownloadTask(feedVideo *types.FeedVideo, gid string) {
	a.mtx.Lock()
	defer a.mtx.Unlock()
	a.downloadTask[gid] = feedVideo
}

// GetDownloadTask 返回下载任务的快照副本（调用方可安全迭代）
func (a *Aria2) GetDownloadTask() map[string]*types.FeedVideo {
	a.mtx.Lock()
	defer a.mtx.Unlock()
	tasks := make(map[string]*types.FeedVideo, len(a.downloadTask))
	maps.Copy(tasks, a.downloadTask)
	return tasks
}

// Subscribe
//
//	@Description: 检查下载任务中已完成的任务，返回完成的任务列表
//	@receiver a
//	@return []*types.DownloadNotifyVideo 已完成的下载通知列表
//	注意: TellStatus 是网络调用, 不能持有 a.mtx 执行, 否则会阻塞 AddDownloadTask
func (a *Aria2) Subscribe() []*types.DownloadNotifyVideo {
	type taskPair struct {
		gid   string
		video *types.FeedVideo
	}

	// 锁内只做快照, 锁外做网络查询
	a.mtx.Lock()
	pairs := make([]taskPair, 0, len(a.downloadTask))
	for gid, feedVideo := range a.downloadTask {
		pairs = append(pairs, taskPair{gid: gid, video: feedVideo})
	}
	a.mtx.Unlock()

	var completedVideos []*types.DownloadNotifyVideo
	var finishedGIDs []string
	for _, p := range pairs {
		info, err := a.aria2Client.TellStatus(p.gid, "files", "status", "followedBy", "errorMessage", "errorCode")
		if err != nil {
			if strings.Contains(err.Error(), "is not found") {
				// 任务已被外部删除(手动在 aria2 上移除/清理), aria2 不再认识这个 gid。
				// 从追踪表摘除, 只打一条 WARN, 避免每秒刷 ERROR
				log.WithCtx(context.Background()).Warnf("aria2 任务已被外部删除, 停止追踪: gid=%s video=%s 原始错误: %v", p.gid, p.video.Name, err)
				finishedGIDs = append(finishedGIDs, p.gid)
			} else {
				// 连接拒绝/超时等瞬时故障, 任务可能还在, 不能摘除追踪
				log.WithCtx(context.Background()).Errorf("aria2 TellStatus 失败(任务仍保留追踪): gid=%s video=%s err: %v", p.gid, p.video.Name, err)
			}
			continue
		}
		// active  waiting   paused   error   complete   removed
		switch info.Status {
		case "complete":
			if len(info.FollowedBy) > 0 {
				// .torrent 直链/磁力的元数据任务: 种子文件(.torrent)下完即 complete,
				// 真正的下载在 followedBy 子任务里。把追踪重新指向子任务, 不发通知,
				// 否则会在正片 0% 时就发出"下载完成"
				child := info.FollowedBy[0]
				a.mtx.Lock()
				delete(a.downloadTask, p.gid)
				if _, exists := a.downloadTask[child]; !exists {
					a.downloadTask[child] = p.video
				}
				a.mtx.Unlock()
				log.WithCtx(context.Background()).Infof("aria2 元数据任务完成, 追踪重定向到子任务: gid: %s -> %s, video: %s", p.gid, child, p.video.Name)
				continue
			}
			file, size := getMaxSizeFile(info.Files)
			completedVideos = append(completedVideos, &types.DownloadNotifyVideo{
				FeedVideo: p.video,
				File:      file,
				Size:      tools.ByteCountBinary(int64(size)),
				Gid:       p.gid,
			})
			finishedGIDs = append(finishedGIDs, p.gid)
		case "error":
			// 下载失败也要通知, 否则用户永远不知道任务挂了
			log.WithCtx(context.Background()).Warnf("aria2 任务失败: gid: %s, 错误: %s", p.gid, info.ErrorMessage)
			completedVideos = append(completedVideos, &types.DownloadNotifyVideo{
				FeedVideo: p.video,
				Gid:       p.gid,
				Failed:    true,
				ErrorMsg:  info.ErrorMessage,
			})
			finishedGIDs = append(finishedGIDs, p.gid)
		case "removed":
			// 任务被手动移除, 清理记录避免无限轮询, 不发通知
			log.WithCtx(context.Background()).Warnf("aria2 任务已移除: gid: %s, 从下载任务中清理", p.gid)
			finishedGIDs = append(finishedGIDs, p.gid)
		}
	}

	if len(finishedGIDs) > 0 {
		a.mtx.Lock()
		for _, gid := range finishedGIDs {
			delete(a.downloadTask, gid)
			delete(a.deadSeeds, gid)
		}
		a.mtx.Unlock()
	}
	return completedVideos
}

// ScanDeadSeeds 扫描自己发出的任务(downloadTask 表)的死种状态, 每 15 分钟由通知循环调度一次。
// 死种判定(必须同时满足): numSeeders == 0 且 connections == 0 且 completedLength 与上次扫描相比无增长。
// 不能单看 numSeeders: 新发行片子通常是 leecher 群, 满速下载时 numSeeders 也常为 0,
// 只有零连接+零进度同时成立才是死种。waiting 任务还没轮到下载, 不参与判定,
// 它变成 active 后自然会被后续扫描覆盖。非本系统发出的任务(手动添加的)不在
// downloadTask 表里, 不会被扫描到, 更不会被动。
// 处置: 连续 3 次判定死种 → 暂停; 第 4 次仍死种且从未有过下载进度(completedLength == 0) → 删除释放活动位。
// 有进度记录的任务保持暂停, 不自动删除, 等人工处理。每个环节都有详细日志。
func (a *Aria2) ScanDeadSeeds(ctx context.Context) {
	a.mtx.Lock()
	if a.deadSeeds == nil {
		a.deadSeeds = make(map[string]*deadSeedRecord)
	}
	type tracked struct {
		gid   string
		video *types.FeedVideo
	}
	tasks := make([]tracked, 0, len(a.downloadTask))
	for gid, v := range a.downloadTask {
		tasks = append(tasks, tracked{gid, v})
	}
	a.mtx.Unlock()

	log.WithCtx(ctx).Infof("ScanDeadSeeds: 开始死种扫描, 自己发出的任务 %d 个", len(tasks))
	if len(tasks) == 0 {
		log.WithCtx(ctx).Infof("ScanDeadSeeds: 无追踪任务, 跳过")
		return
	}

	for _, t := range tasks {
		a.scanDeadSeedOnce(ctx, t.gid, t.video)
	}
	log.WithCtx(ctx).Infof("ScanDeadSeeds: 死种扫描完成")
}

// ResyncDownloadTasks 从 aria2 活动/等待队列重建内存任务表。
// 进程重启后 downloadTask 丢失, 不重建则重启前开始的任务完成/失败时不会发通知。
// 匹配优先级: 1) files URIs 精确反查磁力; 2) infoHash 批量查 btih 列(索引,
// BT 任务尤其元数据阶段 files URIs 为空, 磁力链接只在 infoHash 里);
// 匹配不上的(如手动添加的非 feed 任务)保持不追踪。
//
//	@receiver a
//	@param ctx
//	@return 恢复的任务数
//	@return error
func (a *Aria2) ResyncDownloadTasks(ctx context.Context) (int, error) {
	db := model.NewMovieDB()
	resynced := 0
	// URI 匹配不上且带 infoHash 的 gid, 留给批量 hash 匹配
	// (BT 任务尤其元数据阶段 files URIs 为空, 磁力链接只在 infoHash 里)
	gidByHash := make(map[string][]string)
	// completedByGid 记录 resync 时各任务的 completedLength, 作为死种扫描的进度基线,
	// 避免重启后首轮扫描因无基线把正在下载的任务误报为死种
	completedByGid := make(map[string]int64)

	// tellActive/tellWaiting 直接带 keys 返回 files+infoHash+completedLength, 全部任务只需 1+N/1000 次 RPC
	active, err := a.aria2Client.TellActive("gid", "infoHash", "files", "completedLength")
	if err != nil {
		return 0, fmt.Errorf("TellActive err:%w", err)
	}
	for i := range active {
		if a.resyncTrackOne(ctx, db, &active[i], completedByGid, gidByHash) {
			resynced++
		}
	}
	// 等待队列可能超 1000, 分页取完
	tracked, err := a.resyncTrackWaiting(ctx, db, completedByGid, gidByHash)
	if err != nil {
		return 0, err
	}
	resynced += tracked

	// 批量 infoHash 匹配: 主路径走 btih 列索引查询, 未命中的 hash 才回退磁力前缀 LIKE 全表扫
	resynced += a.resyncMatchByHash(ctx, db, gidByHash, completedByGid)
	return resynced, nil
}

// resyncTrackOne 处理单个任务: 返回 true 表示已注册追踪。内嵌在队列 RPC 结果里处理,
// 不再逐 gid 调 TellStatus —— aria2 守护进程负载高时单次 RPC 可达分钟级, N+1 调用会把 resync 拖到数小时
func (a *Aria2) resyncTrackOne(ctx context.Context, db *model.MovieDB, info *rpc.StatusInfo, completedByGid map[string]int64, gidByHash map[string][]string) bool {
	gid := info.Gid
	c, err := strconv.ParseInt(info.CompletedLength, 10, 64)
	if err == nil {
		completedByGid[gid] = c
	}
	a.mtx.Lock()
	_, exists := a.downloadTask[gid]
	a.mtx.Unlock()
	if exists {
		return false
	}
	var v *types.FeedVideo
	for _, f := range info.Files {
		for _, u := range f.URIs {
			vv, err := db.FindFeedVideoByMagnet(ctx, u.URI)
			if err == nil && vv != nil {
				v = vv
				break
			}
		}
		if v != nil {
			break
		}
	}
	if v != nil {
		a.mtx.Lock()
		a.downloadTask[gid] = v
		a.deadSeeds[gid] = &deadSeedRecord{lastCompleted: completedByGid[gid]}
		a.mtx.Unlock()
		log.WithCtx(ctx).Infof("ResyncDownloadTasks: 恢复任务 gid=%s video=%s", gid, v.Name)
		return true
	}
	if h := strings.ToLower(info.InfoHash); h != "" {
		gidByHash[h] = append(gidByHash[h], gid)
		return false
	}
	log.WithCtx(ctx).Infof("ResyncDownloadTasks: gid=%s 无 URI 也无 infoHash, 跳过(手动添加的任务)", gid)
	return false
}

// resyncTrackWaiting 分页遍历等待队列并逐个追踪, 返回恢复数
func (a *Aria2) resyncTrackWaiting(ctx context.Context, db *model.MovieDB, completedByGid map[string]int64, gidByHash map[string][]string) (int, error) {
	resynced := 0
	for offset := 0; ; offset += 1000 {
		waiting, err := a.aria2Client.TellWaiting(offset, 1000, "gid", "infoHash", "files", "completedLength")
		if err != nil {
			return 0, fmt.Errorf("TellWaiting err:%w", err)
		}
		for i := range waiting {
			if a.resyncTrackOne(ctx, db, &waiting[i], completedByGid, gidByHash) {
				resynced++
			}
		}
		if len(waiting) < 1000 {
			break
		}
	}
	return resynced, nil
}

// resyncMatchByHash 批量 infoHash 匹配, 返回恢复的任务数
func (a *Aria2) resyncMatchByHash(ctx context.Context, db *model.MovieDB, gidByHash map[string][]string, completedByGid map[string]int64) int {
	if len(gidByHash) == 0 {
		return 0
	}
	resynced := 0
	hashes := make([]string, 0, len(gidByHash))
	for h := range gidByHash {
		hashes = append(hashes, h)
	}
	videos, err := db.FindFeedVideosByBTihs(ctx, hashes)
	if err != nil {
		log.WithCtx(ctx).Errorf("ResyncDownloadTasks: infoHash 批量查询失败: %v", err)
		videos = nil
	}
	for _, v := range videos {
		h := types.BTihFromMagnet(v.Magnet)
		gs, ok := gidByHash[h]
		if !ok {
			continue
		}
		delete(gidByHash, h)
		for _, gid := range gs {
			a.mtx.Lock()
			a.downloadTask[gid] = v
			a.deadSeeds[gid] = &deadSeedRecord{lastCompleted: completedByGid[gid]}
			a.mtx.Unlock()
			resynced++
			log.WithCtx(ctx).Infof("ResyncDownloadTasks: 恢复任务(infoHash) gid=%s video=%s", gid, v.Name)
		}
	}
	for h, gs := range gidByHash {
		for _, gid := range gs {
			log.WithCtx(ctx).Infof("ResyncDownloadTasks: gid=%s (infoHash=%s) 无匹配的 feed 任务, 跳过", gid, h)
		}
	}
	return resynced
}

// scanDeadSeedOnce 对单个追踪任务做一轮死种判定(含暂停/删除处置)
func (a *Aria2) scanDeadSeedOnce(ctx context.Context, gid string, video *types.FeedVideo) {
	info, err := a.aria2Client.TellStatus(gid, "status", "numSeeders", "connections", "completedLength", "totalLength")
	if err != nil {
		if strings.Contains(err.Error(), "is not found") {
			// 任务已被外部删除, 从追踪表摘除, 不再参与后续扫描
			a.mtx.Lock()
			delete(a.downloadTask, gid)
			delete(a.deadSeeds, gid)
			a.mtx.Unlock()
			log.WithCtx(ctx).Warnf("ScanDeadSeeds: gid=%s name=%s 任务已被外部删除, 停止追踪 (原始错误: %v)", gid, video.Name, err)
		} else {
			log.WithCtx(ctx).Warnf("ScanDeadSeeds: gid=%s name=%s TellStatus 失败: %v, 本轮跳过", gid, video.Name, err)
		}
		return
	}
	numSeeders, _ := strconv.Atoi(info.NumSeeders)
	connections, _ := strconv.Atoi(info.Connections)
	completed, _ := strconv.ParseInt(info.CompletedLength, 10, 64)
	total, _ := strconv.ParseInt(info.TotalLength, 10, 64)

	a.mtx.Lock()
	rec := a.deadSeeds[gid]
	if rec == nil {
		rec = &deadSeedRecord{lastCompleted: completed}
		a.deadSeeds[gid] = rec
	}
	progressChanged := rec.lastCompleted != completed
	rec.lastCompleted = completed
	wasPaused := rec.paused
	a.mtx.Unlock()

	log.WithCtx(ctx).Infof("ScanDeadSeeds: gid=%s name=%s status=%s numSeeders=%d connections=%d completed=%d/%d progressChanged=%v",
		gid, video.Name, info.Status, numSeeders, connections, completed, total, progressChanged)

	// waiting 任务还没轮到下载(活动位被占), 不是死种, 等它 active 后再判
	if info.Status == "waiting" {
		log.WithCtx(ctx).Infof("ScanDeadSeeds: gid=%s name=%s 等待队列中, 跳过判定", gid, video.Name)
		return
	}
	// 人工暂停的任务不由死种扫描接管
	if info.Status == "paused" && !wasPaused {
		log.WithCtx(ctx).Infof("ScanDeadSeeds: gid=%s name=%s 人工暂停, 跳过判定", gid, video.Name)
		return
	}
	// complete/error 等终态任务 Subscribe 循环会处理通知, 这里不重复判定
	if info.Status != "active" && !(info.Status == "paused" && wasPaused) {
		log.WithCtx(ctx).Infof("ScanDeadSeeds: gid=%s name=%s 状态 %s 不参与死种判定", gid, video.Name, info.Status)
		return
	}

	isDead := numSeeders == 0 && connections == 0 && !progressChanged
	if !isDead {
		if rec.consecutiveDead > 0 {
			reason := "出现 seeder 或 peer 连接"
			if progressChanged {
				reason = "进度有增长"
			}
			log.WithCtx(ctx).Infof("ScanDeadSeeds: gid=%s name=%s 死种状态解除(%s), 连续计数 %d 清零", gid, video.Name, reason, rec.consecutiveDead)
		}
		a.mtx.Lock()
		rec.consecutiveDead = 0
		rec.paused = false
		a.mtx.Unlock()
		return
	}

	a.mtx.Lock()
	rec.consecutiveDead++
	count := rec.consecutiveDead
	a.mtx.Unlock()

	// 每次判定死种都单独打一行, 带连续次数, 便于 grep "判定死种" 排查
	log.WithCtx(ctx).Infof("ScanDeadSeeds: gid=%s name=%s 判定死种, 连续第 %d 次 (numSeeders=%d connections=%d completed=%d 无增长)", gid, video.Name, count, numSeeders, connections, completed)

	a.actOnDeadSeedCount(ctx, gid, video, rec, count, completed)
}

// actOnDeadSeedCount 按连续死种次数处置: 3 次暂停, 4 次起无进度则删除释放活动位
func (a *Aria2) actOnDeadSeedCount(ctx context.Context, gid string, video *types.FeedVideo, rec *deadSeedRecord, count int, completed int64) {
	switch {
	case count == 3:
		log.WithCtx(ctx).Warnf("ScanDeadSeeds: gid=%s name=%s 连续 %d 次判定死种, 执行暂停", gid, video.Name, count)
		_, err := a.aria2Client.Pause(gid)
		if err != nil {
			log.WithCtx(ctx).Errorf("ScanDeadSeeds: gid=%s name=%s 暂停失败: %v", gid, video.Name, err)
		} else {
			a.mtx.Lock()
			rec.paused = true
			a.mtx.Unlock()
			log.WithCtx(ctx).Warnf("ScanDeadSeeds: gid=%s name=%s 已暂停, 等待下轮确认", gid, video.Name)
		}
	case count >= 4:
		if completed == 0 {
			log.WithCtx(ctx).Warnf("ScanDeadSeeds: gid=%s name=%s 第 %d 次判定死种且从未有下载进度(completed=0), 执行删除释放活动位", gid, video.Name, count)
			_, err := a.aria2Client.Remove(gid)
			if err != nil {
				log.WithCtx(ctx).Errorf("ScanDeadSeeds: gid=%s name=%s 删除失败: %v", gid, video.Name, err)
			} else {
				a.mtx.Lock()
				delete(a.downloadTask, gid)
				delete(a.deadSeeds, gid)
				a.mtx.Unlock()
				log.WithCtx(ctx).Warnf("ScanDeadSeeds: gid=%s name=%s 已删除", gid, video.Name)
			}
		} else {
			log.WithCtx(ctx).Warnf("ScanDeadSeeds: gid=%s name=%s 第 %d 次判定死种但有进度记录(completed=%d), 保持暂停待人工处理", gid, video.Name, count, completed)
		}
	}
}

// updateSeasonInfo 把已下载的单集在 TMDBVideo.SeasonInfo 里标记为 download(尽力而为的附属操作)
func (a *Aria2) updateSeasonInfo(ctx context.Context, v *types.FeedVideo) error {
	db := model.NewMovieDB()
	video, err := db.FetchOneTMDBVideoByImdbID(ctx, v.ImdbID)
	if err != nil {
		return fmt.Errorf("获取 TMDB 视频: %w", err)
	}
	// 电影没有季信息, SeasonInfo 是空串; 对空串做 json.Unmarshal 会报
	// "unexpected end of JSON input", 直接跳过即可。
	if video.SeasonInfo == "" {
		return nil
	}
	var info []*types.SeasonInfo
	err = json.Unmarshal([]byte(video.SeasonInfo), &info)
	if err != nil {
		return fmt.Errorf("解析季信息: %w", err)
	}

	for _, seasonInfo := range info {
		if seasonInfo.S == v.Season && seasonInfo.E == v.Episode {
			seasonInfo.Status = "download"
			break
		}
	}
	marshal, err := json.Marshal(info)
	if err != nil {
		return fmt.Errorf("序列化季信息: %w", err)
	}
	video.SeasonInfo = string(marshal)
	err = db.UpdateTMDBVideo(ctx, video)
	if err != nil {
		return fmt.Errorf("更新 TMDB 视频: %w", err)
	}
	return nil
}

// completedHandler
//
//	@Description: 处理已完成的文件
//	@receiver a
//	@param sessionInfo
//	@return []*types.ReportCompletedFiles
func (a *Aria2) completedHandler(sessionInfo []rpc.StatusInfo) []*types.ReportCompletedFiles {
	var completedFiles []*types.ReportCompletedFiles
	for _, v := range sessionInfo {
		file := getFile(v)
		if file == "" {
			continue
		}

		// 获取总大小（优先使用 TotalLength，如果为空则计算文件总大小）
		var totalSize int64
		if v.TotalLength != "" {
			totalSize = cast.ToInt64(v.TotalLength)
		} else {
			for _, f := range v.Files {
				totalSize += cast.ToInt64(f.Length)
			}
		}

		// 计算完成度百分比
		var completedPercent float32
		completedLength := cast.ToInt64(v.CompletedLength)
		if totalSize > 0 {
			completedPercent = float32(completedLength) / float32(totalSize) * 100
		}

		// 根据状态设置完成度显示
		completedStr := fmt.Sprintf("%.2f%%", completedPercent)
		status := v.Status
		var errorMsg string

		switch v.Status {
		case "complete":
			completedStr = "100%"
		case "error":
			if v.ErrorMessage != "" {
				errorMsg = v.ErrorMessage
				completedStr = "错误: " + v.ErrorMessage
			} else {
				errorMsg = "code: " + v.ErrorCode
				completedStr = "错误(code: " + v.ErrorCode
			}
		case "paused":
			completedStr = "已暂停 " + completedStr
		case "waiting":
			completedStr = "等待中 " + completedStr
		case "removed":
			completedStr = "已移除"
		}

		completedFiles = append(completedFiles, &types.ReportCompletedFiles{
			GID:       v.Gid,
			Size:      tools.ByteCountBinary(totalSize),
			Completed: completedStr,
			FileName:  file,
			Status:    status,
			ErrorMsg:  errorMsg,
		})
	}
	return completedFiles
}

func getMaxSizeFile(files []rpc.FileInfo) (string, int) {
	var maxSizeFile int
	var f rpc.FileInfo
	for _, file := range files {
		if strings.HasPrefix(file.Path, "[METADATA]") {
			continue
		}
		if cast.ToInt(file.Length) > maxSizeFile {
			maxSizeFile = cast.ToInt(file.Length)
			f = file
		}
	}
	filename := ""
	Length := 0
	if f.Length != "" {
		Length, _ = strconv.Atoi(f.Length)
		s := strings.Split(f.Path, "/")
		if len(s) > 0 {
			filename = s[len(s)-1]
		}
	}
	return filename, Length
}
