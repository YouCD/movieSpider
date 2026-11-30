package download

import (
	"context"
	"testing"

	"movieSpider/internal/model"
	"movieSpider/internal/types"
)

// Test_MoU_CronRound_E2E 端到端复现 cron 的 movie 分支:
// 真实 DB(107 行 MoU 候选, 全部 download=0) + 真实 aria2(192.168.1.188)。
// 断言 HandlerMovie 的 top-1 契约: 单轮选中 <=1 个, 选中者标 download=1,
// 其余候选标 download=3, download_history 恰好 1 条。
//
// B1 修复后的自愈契约: 若本轮 aria2 添加失败(如 TellStatus 抖动), 该行不标
// download=1 也不写历史, 保持 download=3; 下一轮 cron 会重新选中同一行,
// 以"already registered"(error code 12)路径接回追踪并完成标记。
// 本测试模拟这一生产行为: 第 1 轮 0 标记时自动补跑第 2 轮, 两轮后仍 0 标记才判失败。
//
// 注意: 本测试会真实向 aria2 添加 MoU 下载任务。
func Test_MoU_CronRound_E2E(t *testing.T) {
	ctx := context.Background()
	d := &Download{scheduling: "*/60 * * * *"}

	if err := d.download(ctx, types.VideoTypeMovie, model.NewMovieDB().GetFeedVideoMovieByNames); err != nil {
		t.Fatalf("movie 下载轮执行失败: %v", err)
	}
	count1 := countMoUMarked(t)
	if count1 == 0 {
		t.Logf("第 1 轮 0 标记: 添加失败被 B1 推迟(行保持 download=3), 模拟下一轮 cron 自愈重试")
		if err := d.download(ctx, types.VideoTypeMovie, model.NewMovieDB().GetFeedVideoMovieByNames); err != nil {
			t.Fatalf("第 2 轮 movie 下载轮执行失败: %v", err)
		}
		count1 = countMoUMarked(t)
	}
	assertTop1Contract(t, count1)
	assertMoUHistory(t)
}

// countMoUMarked 裸查 MoU 全部 feed 行(不带 download 过滤, 否则 =1 的选中行会被排除),
// 返回 download=1 的行数并打印明细
func countMoUMarked(t *testing.T) (count1 int) {
	t.Helper()
	var all []*types.FeedVideo
	if err := model.NewMovieDB().GetDB().
		Where("name = ? and type = ?", "Masters Of The Universe", "movie").
		Find(&all).Error; err != nil {
		t.Fatalf("查询 feed_video 失败: %v", err)
	}
	count0, count3 := 0, 0
	for _, v := range all {
		switch v.Download {
		case 0:
			count0++
			t.Logf("  [仍为0/待重试] %s", v.TorrentName)
		case 1:
			count1++
			t.Logf("  [选中=1] %s", v.TorrentName)
		case 3:
			count3++
		}
	}
	t.Logf("feed 状态: download=0 %d 行, =1 %d 行, =3 %d 行 (共 %d 行)", count0, count1, count3, len(all))
	return
}

// assertTop1Contract 断言 top-1 契约: 单轮选中 <=1 个, 两轮自愈后至少 1 个
func assertTop1Contract(t *testing.T, count1 int) {
	t.Helper()
	if count1 > 1 {
		t.Fatalf("选中 %d 个, 超过 top-1 上限", count1)
	}
	if count1 == 0 {
		t.Fatal("两轮后仍 0 标记, 候选池或筛选逻辑异常")
	}
}

// assertMoUHistory 历史表 upsert 语义: 同一部片只留一条
func assertMoUHistory(t *testing.T) {
	t.Helper()
	var hist []*types.DownloadHistory
	if err := model.NewMovieDB().GetDB().Where("name = ?", "Masters Of The Universe").Find(&hist).Error; err != nil {
		t.Fatalf("查询 download_history 失败: %v", err)
	}
	t.Logf("download_history MoU 记录 %d 条", len(hist))
	for _, h := range hist {
		t.Logf("  - %s (resolution: %d, torrent: %s)", h.Name, h.Resolution, h.TorrentName)
	}
	if len(hist) != 1 {
		t.Fatalf("download_history MoU 应有且仅有 1 条(upsert 语义), 实际 %d 条", len(hist))
	}
}
