package aria2

import (
	"errors"
	"fmt"
	"testing"

	"movieSpider/internal/types"

	"github.com/zyxar/argo/rpc"
)

// fakeAria2Client 只实现 Subscribe 用到的 TellStatus, 其余方法嵌入接口留空
type fakeAria2Client struct {
	rpc.Client
	byGid     map[string]rpc.StatusInfo
	transient error // 模拟连接拒绝/超时等瞬时故障, 非 nil 时所有 TellStatus 都返回它
}

var (
	// 与真实 aria2 错误同句式, 供生产代码 strings.Contains(err, "is not found") 识别
	errGIDNotFound = errors.New("GID is not found")
	// 模拟连接拒绝的瞬时故障
	errConnRefused = errors.New("dial tcp 192.168.1.188:6800: connect: connection refused")
)

func (f *fakeAria2Client) TellStatus(gid string, _ ...string) (rpc.StatusInfo, error) {
	if f.transient != nil {
		return rpc.StatusInfo{}, f.transient
	}
	s, ok := f.byGid[gid]
	if !ok {
		// 与真实 aria2 一致: 任务不存在(已被外部删除)返回 code=-1 错误
		return rpc.StatusInfo{}, fmt.Errorf("%w: %s", errGIDNotFound, gid)
	}
	return s, nil
}

func newTestAria2(byGid map[string]rpc.StatusInfo, tasks map[string]*types.FeedVideo) *Aria2 {
	return &Aria2{
		aria2Client:  &fakeAria2Client{byGid: byGid},
		downloadTask: tasks,
	}
}

// 元数据任务(.torrent 文件)complete 且带 followedBy 时, 不应发通知,
// 而是把追踪从父 gid 重定向到子 gid
func Test_Subscribe_MetadataRetarget(t *testing.T) {
	video := &types.FeedVideo{Name: "Contra El Huracán"}
	a := newTestAria2(
		map[string]rpc.StatusInfo{
			"parent1": {
				Gid:        "parent1",
				Status:     "complete",
				FollowedBy: []string{"child1"},
			},
		},
		map[string]*types.FeedVideo{"parent1": video},
	)

	completed := a.Subscribe()
	if len(completed) != 0 {
		t.Fatalf("元数据任务 complete 不应发通知, 实际发了 %d 条", len(completed))
	}
	if _, ok := a.downloadTask["parent1"]; ok {
		t.Fatal("父 gid 应被移除")
	}
	v, ok := a.downloadTask["child1"]
	if !ok {
		t.Fatal("子 gid 应被注册追踪")
	}
	if v != video {
		t.Fatal("子 gid 应关联同一个 feed 视频")
	}
}

// 子任务已在追踪表中时, 重定向不应覆盖它
func Test_Subscribe_MetadataRetargetChildExists(t *testing.T) {
	video := &types.FeedVideo{Name: "Contra El Huracán"}
	other := &types.FeedVideo{Name: "Other"}
	a := newTestAria2(
		map[string]rpc.StatusInfo{
			"p2": {Gid: "p2", Status: "complete", FollowedBy: []string{"c2"}},
			"c2": {Gid: "c2", Status: "active"}, // 子任务在 aria2 侧真实存在(元数据已拆出正片任务)
		},
		map[string]*types.FeedVideo{"p2": video, "c2": other},
	)

	completed := a.Subscribe()
	if len(completed) != 0 {
		t.Fatalf("不应发通知, 实际 %d 条", len(completed))
	}
	if a.downloadTask["c2"] != other {
		t.Fatal("已存在的子任务追踪不应被覆盖")
	}
	if _, ok := a.downloadTask["p2"]; ok {
		t.Fatal("父 gid 应被移除")
	}
}

// 普通任务 complete 且无 followedBy: 正常发通知并移除
func Test_Subscribe_NormalComplete(t *testing.T) {
	video := &types.FeedVideo{Name: "The Flash"}
	a := newTestAria2(
		map[string]rpc.StatusInfo{
			"done1": {
				Gid:    "done1",
				Status: "complete",
				Files: []rpc.FileInfo{
					{Path: "[METADATA]flash.torrent", Length: "22156"},
					{Path: "flash.mp4", Length: "1931420299"},
				},
			},
		},
		map[string]*types.FeedVideo{"done1": video},
	)

	completed := a.Subscribe()
	if len(completed) != 1 {
		t.Fatalf("应发 1 条通知, 实际 %d 条", len(completed))
	}
	if completed[0].Failed {
		t.Fatal("完成通知不应标记失败")
	}
	if _, ok := a.downloadTask["done1"]; ok {
		t.Fatal("完成的任务应从追踪表移除")
	}
}

// error 状态: 发失败通知
func Test_Subscribe_Error(t *testing.T) {
	video := &types.FeedVideo{Name: "The Pitt"}
	a := newTestAria2(
		map[string]rpc.StatusInfo{
			"err1": {Gid: "err1", Status: "error", ErrorMessage: "peer error"},
		},
		map[string]*types.FeedVideo{"err1": video},
	)

	completed := a.Subscribe()
	if len(completed) != 1 || !completed[0].Failed {
		t.Fatalf("应发 1 条失败通知, 实际 %d 条", len(completed))
	}
	if completed[0].ErrorMsg != "peer error" {
		t.Fatalf("失败通知应携带 aria2 错误理由, 实际: %q", completed[0].ErrorMsg)
	}
}

// 任务被外部删除(手动在 aria2 上移除)时, TellStatus 返回 "is not found":
// 应把 gid 从 downloadTask 和 deadSeeds 里摘除, 不发通知, 不再无限轮询
func Test_Subscribe_ExternallyRemovedCleansUp(t *testing.T) {
	video := &types.FeedVideo{Name: "The Pitt"}
	a := newTestAria2(
		map[string]rpc.StatusInfo{}, // 空: 该 gid 在 aria2 侧已不存在
		map[string]*types.FeedVideo{"ghost1": video},
	)
	a.deadSeeds = map[string]*deadSeedRecord{"ghost1": {consecutiveDead: 2, lastCompleted: 42}}

	completed := a.Subscribe()
	if len(completed) != 0 {
		t.Fatalf("外部删除的任务不应发通知, 实际发了 %d 条", len(completed))
	}
	if _, ok := a.downloadTask["ghost1"]; ok {
		t.Fatal("ghost gid 应从 downloadTask 摘除")
	}
	if _, ok := a.deadSeeds["ghost1"]; ok {
		t.Fatal("ghost gid 应从 deadSeeds 摘除")
	}
}

// 连接拒绝/超时等瞬时故障: 任务可能还在, 不能摘除追踪
func Test_Subscribe_TransientErrorKeepsTracking(t *testing.T) {
	video := &types.FeedVideo{Name: "The Flash"}
	a := newTestAria2(
		map[string]rpc.StatusInfo{"flash1": {Gid: "flash1", Status: "active"}},
		map[string]*types.FeedVideo{"flash1": video},
	)
	a.aria2Client = &fakeAria2Client{transient: errConnRefused}

	completed := a.Subscribe()
	if len(completed) != 0 {
		t.Fatalf("瞬时故障不应发通知, 实际发了 %d 条", len(completed))
	}
	if _, ok := a.downloadTask["flash1"]; !ok {
		t.Fatal("瞬时故障不应摘除追踪")
	}
}
