package aria2

import (
	"testing"

	"movieSpider/internal/types"

	"github.com/zyxar/argo/rpc"
)

// deadSeedFakeClient 在 fakeAria2Client 基础上额外记录 Pause/Remove 调用
type deadSeedFakeClient struct {
	fakeAria2Client
	paused  map[string]int
	removed map[string]int
}

func (f *deadSeedFakeClient) Pause(gid string) (string, error) {
	f.paused[gid]++
	return gid, nil
}

func (f *deadSeedFakeClient) Remove(gid string) (string, error) {
	f.removed[gid]++
	return gid, nil
}

func newDeadSeedTestAria2(status map[string]rpc.StatusInfo, tasks map[string]*types.FeedVideo) (*Aria2, *deadSeedFakeClient) {
	fake := &deadSeedFakeClient{
		fakeAria2Client: fakeAria2Client{byGid: status},
		paused:          make(map[string]int),
		removed:         make(map[string]int),
	}
	return &Aria2{
		aria2Client:  fake,
		downloadTask: tasks,
		deadSeeds:    make(map[string]*deadSeedRecord),
	}, fake
}

func deadTaskStatus(gid string, completed string) rpc.StatusInfo {
	return rpc.StatusInfo{
		Gid:             gid,
		Status:          "active",
		NumSeeders:      "0",
		Connections:     "0",
		CompletedLength: completed,
		TotalLength:     "1000000000",
	}
}

// 连续 3 次判定死种后暂停, 第 4 次且 completedLength 为 0 时删除并释放追踪
func Test_ScanDeadSeeds_PauseThenRemove(t *testing.T) {
	video := &types.FeedVideo{Name: "Dead Movie"}
	a, fake := newDeadSeedTestAria2(
		map[string]rpc.StatusInfo{"g1": deadTaskStatus("g1", "0")},
		map[string]*types.FeedVideo{"g1": video},
	)

	a.ScanDeadSeeds(t.Context())
	a.ScanDeadSeeds(t.Context())
	if fake.paused["g1"] != 0 {
		t.Fatalf("2 次扫描不应暂停, 实际暂停 %d 次", fake.paused["g1"])
	}
	a.ScanDeadSeeds(t.Context())
	if fake.paused["g1"] != 1 {
		t.Fatalf("第 3 次应暂停 1 次, 实际 %d", fake.paused["g1"])
	}
	a.ScanDeadSeeds(t.Context())
	if fake.removed["g1"] != 1 {
		t.Fatalf("第 4 次且无进度应删除 1 次, 实际 %d", fake.removed["g1"])
	}
	if _, ok := a.downloadTask["g1"]; ok {
		t.Fatal("删除后任务应移出追踪表")
	}
}

// 有进度记录(completedLength > 0)的任务保持暂停, 不自动删除
func Test_ScanDeadSeeds_WithProgressKeptPaused(t *testing.T) {
	video := &types.FeedVideo{Name: "Half Downloaded"}
	a, fake := newDeadSeedTestAria2(
		map[string]rpc.StatusInfo{"g1": deadTaskStatus("g1", "500000000")},
		map[string]*types.FeedVideo{"g1": video},
	)

	for i := 0; i < 5; i++ {
		a.ScanDeadSeeds(t.Context())
	}
	if fake.paused["g1"] != 1 {
		t.Fatalf("应暂停 1 次, 实际 %d", fake.paused["g1"])
	}
	if fake.removed["g1"] != 0 {
		t.Fatalf("有进度记录不应删除, 实际删除 %d 次", fake.removed["g1"])
	}
	if _, ok := a.downloadTask["g1"]; !ok {
		t.Fatal("保持暂停的任务不应移出追踪表")
	}
}

// 死种状态中途解除(进度增长)后计数清零, 需重新累计 3 次才会暂停
func Test_ScanDeadSeeds_ProgressReset(t *testing.T) {
	video := &types.FeedVideo{Name: "Revived Movie"}
	status := map[string]rpc.StatusInfo{"g1": deadTaskStatus("g1", "0")}
	a, fake := newDeadSeedTestAria2(status, map[string]*types.FeedVideo{"g1": video})

	a.ScanDeadSeeds(t.Context())
	a.ScanDeadSeeds(t.Context())
	// 进度增长, 死种解除
	status["g1"] = deadTaskStatus("g1", "1000")
	a.ScanDeadSeeds(t.Context())
	a.ScanDeadSeeds(t.Context())
	a.ScanDeadSeeds(t.Context())
	// 解除后只累计了 2 次, 不应暂停
	if fake.paused["g1"] != 0 {
		t.Fatalf("解除后累计不足 3 次不应暂停, 实际 %d", fake.paused["g1"])
	}
	a.ScanDeadSeeds(t.Context())
	if fake.paused["g1"] != 1 {
		t.Fatalf("重新累计满 3 次应暂停, 实际 %d", fake.paused["g1"])
	}
}

// waiting 任务不参与死种判定, 即使扫描多次也不会被暂停
func Test_ScanDeadSeeds_WaitingSkipped(t *testing.T) {
	video := &types.FeedVideo{Name: "Waiting Movie"}
	s := deadTaskStatus("g1", "0")
	s.Status = "waiting"
	a, fake := newDeadSeedTestAria2(map[string]rpc.StatusInfo{"g1": s}, map[string]*types.FeedVideo{"g1": video})

	for i := 0; i < 5; i++ {
		a.ScanDeadSeeds(t.Context())
	}
	if fake.paused["g1"] != 0 {
		t.Fatalf("waiting 任务不应被暂停, 实际 %d", fake.paused["g1"])
	}
}

// 人工暂停的任务不由死种扫描接管
func Test_ScanDeadSeeds_ManualPauseSkipped(t *testing.T) {
	video := &types.FeedVideo{Name: "Manual Pause"}
	s := deadTaskStatus("g1", "0")
	s.Status = "paused"
	a, fake := newDeadSeedTestAria2(map[string]rpc.StatusInfo{"g1": s}, map[string]*types.FeedVideo{"g1": video})

	for i := 0; i < 5; i++ {
		a.ScanDeadSeeds(t.Context())
	}
	if fake.paused["g1"] != 0 || fake.removed["g1"] != 0 {
		t.Fatalf("人工暂停的任务不应被接管, paused=%d removed=%d", fake.paused["g1"], fake.removed["g1"])
	}
}

// 重启后 resync 会用 resync 时刻的 completedLength 填基线,
// 首轮扫描时期间有增长的任务不被误报为死种
func Test_ScanDeadSeeds_ResyncBaseline(t *testing.T) {
	video := &types.FeedVideo{Name: "Downloading Movie"}
	a, fake := newDeadSeedTestAria2(
		map[string]rpc.StatusInfo{"g1": deadTaskStatus("g1", "1000")},
		map[string]*types.FeedVideo{"g1": video},
	)
	// 模拟 resync 时填的基线: 重启后已完成 0 字节
	a.deadSeeds["g1"] = &deadSeedRecord{lastCompleted: 0}
	a.ScanDeadSeeds(t.Context())
	if fake.paused["g1"] != 0 {
		t.Fatalf("期间有进度增长不应判定死种, 实际暂停 %d 次", fake.paused["g1"])
	}
	rec := a.deadSeeds["g1"]
	if rec.consecutiveDead != 0 {
		t.Fatalf("有进度增长时计数应为 0, 实际 %d", rec.consecutiveDead)
	}
	if rec.lastCompleted != 1000 {
		t.Fatalf("基线应更新为最新 completedLength, 实际 %d", rec.lastCompleted)
	}
}

// 非本系统发出的任务(不在 downloadTask 表)不会被扫描, 也不会被误删
func Test_ScanDeadSeeds_NotOursUntouched(t *testing.T) {
	video := &types.FeedVideo{Name: "Ours"}
	manual := rpc.StatusInfo{Gid: "manual1", Status: "active", NumSeeders: "0", Connections: "0"}
	a, fake := newDeadSeedTestAria2(
		map[string]rpc.StatusInfo{"g1": deadTaskStatus("g1", "0"), "manual1": manual},
		map[string]*types.FeedVideo{"g1": video},
	)

	for i := 0; i < 5; i++ {
		a.ScanDeadSeeds(t.Context())
	}
	if _, ok := fake.byGid["manual1"]; !ok {
		t.Fatal("非本系统任务不应被触碰")
	}
	if fake.removed["manual1"] != 0 {
		t.Fatalf("非本系统任务不应被删除, 实际 %d", fake.removed["manual1"])
	}
}
