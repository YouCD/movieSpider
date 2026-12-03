package download

import (
	"context"
	"testing"

	"movieSpider/internal/config"
	"movieSpider/internal/model"
	"movieSpider/internal/types"

	"github.com/youcd/toolkit/log"
)

func init() {
	config.InitConfig("../../config.local.yaml")
	model.NewMovieDB()
}

func Test_download_Run(_ *testing.T) {
	d := &Download{
		scheduling: "The.Peripheral",
	}
	d.Run(context.Background())
}

func Test_download_DownloadByName(_ *testing.T) {
	d := &Download{
		scheduling: "*/1 * * * *",
	}
	log.SetLogLevel("Debug")
	err := d.download(context.Background(), types.VideoTypeTV, model.NewMovieDB().GetFeedVideoTVByNames)
	if err != nil {
		log.WithCtx(context.Background()).Error(err)
	}

	// newAria2, err := aria2.NewAria2(config.Config().Downloader.Aria2Label)
	// if err != nil {
	//	t.Error(err)
	//}
	// downLoadChan := make(chan *types.DownloadNotifyVideo)
	// defer close(downLoadChan)
	// go func() {
	//	for {
	//		time.Sleep(time.Second * 1)
	//		newAria2.Subscribe(downLoadChan)
	//		select {
	//		case v, ok := <-downLoadChan:
	//			if ok {
	//				fmt.Println("subscribe", v)
	//			}
	//		}
	//	}
	// }()
}

// Test_HandlerMovie_Top1 验证 top-1 契约: 每档清晰度只下载最优的 1 个源
func Test_HandlerMovie_Top1(t *testing.T) {
	fv := func(name string, ts int64) *types.FeedVideo {
		return &types.FeedVideo{Name: "Movie A", TorrentName: name, Timestamp: ts}
	}

	// 1. 三个 2160p + 一个 1080p: 只下载时间戳最新的 2160p, 其余全部压掉
	need, record := HandlerMovie(
		fv("Movie.A.2026.2160p.WEB.x265-AAA", 100),
		fv("Movie.A.2026.2160p.WEB.x265-BBB", 300),
		fv("Movie.A.2026.2160p.WEB.x265-CCC", 200),
		fv("Movie.A.2026.1080p.WEB.x265-DDD", 400),
	)
	if len(need) != 1 || need[0].TorrentName != "Movie.A.2026.2160p.WEB.x265-BBB" {
		t.Fatalf("三个2160p应只下载时间戳最新的BBB, 实际: %v", namesOf(need))
	}
	if len(record) != 3 {
		t.Fatalf("其余3个片源应被压掉, 实际: %v", namesOf(record))
	}

	// 2. 一个 2160p + 两个 1080p: 2160p 下载, 1080p 全压
	need, record = HandlerMovie(
		fv("Movie.A.2026.2160p.WEB.x265-EEE", 100),
		fv("Movie.A.2026.1080p.WEB.x265-FFF", 200),
		fv("Movie.A.2026.1080p.WEB.x265-GGG", 300),
	)
	if len(need) != 1 || need[0].TorrentName != "Movie.A.2026.2160p.WEB.x265-EEE" {
		t.Fatalf("有2160p时只应下载2160p, 实际: %v", namesOf(need))
	}
	if len(record) != 2 {
		t.Fatalf("两个1080p应被压掉, 实际: %v", namesOf(record))
	}

	// 3. 无 2160p, 三个 1080p: 只下载时间戳最新的 1080p
	need, record = HandlerMovie(
		fv("Movie.A.2026.1080p.WEB.x265-HHH", 100),
		fv("Movie.A.2026.1080p.WEB.x265-III", 300),
		fv("Movie.A.2026.1080p.WEB.x265-JJJ", 200),
	)
	if len(need) != 1 || need[0].TorrentName != "Movie.A.2026.1080p.WEB.x265-III" {
		t.Fatalf("无2160p时应只下载时间戳最新的1080p III, 实际: %v", namesOf(need))
	}
	if len(record) != 2 {
		t.Fatalf("其余两个1080p应被压掉, 实际: %v", namesOf(record))
	}

	// 4. 空输入
	need, record = HandlerMovie()
	if len(need) != 0 || len(record) != 0 {
		t.Fatalf("空输入应无下载无记录, 实际: need=%v record=%v", namesOf(need), namesOf(record))
	}
}

func namesOf(videos []*types.FeedVideo) (names []string) {
	for _, v := range videos {
		names = append(names, v.TorrentName)
	}
	return
}
