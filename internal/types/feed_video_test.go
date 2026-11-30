package types

import (
	"fmt"
	"testing"
)

func TestFeedVideo_FormatTvByName(t *testing.T) {
	f := &FeedVideo{
		ID:          1,
		TorrentName: "Deadliest.Catch.the.Viking.Returns.S01E04.Norwegian.Blood.iNTERNAL.1080p.WEB.h264-B2B[rartv]",
		TorrentURL:  "ccc",
		Type:        "tv",
	}

	f1 := &FeedVideo{
		TorrentName: "Spider-Man.No.Way.Home.2021.EXTENDED.1080p.WEBRip.x264-RARBG",
		TorrentURL:  "ccc",
		Type:        "movie",
	}

	fmt.Println(f.Convert2DownloadHistory())
	fmt.Printf("%+v\n", f1.Convert2DownloadHistory())
}

func Test_ParseResolution(t *testing.T) {
	cases := []struct {
		name string
		want int64
	}{
		{"Movie.2024.2160p.WEB", 2160},
		{"Movie.2024.2160P.WEB", 2160},
		{"Show.S01E01.1080p.HDTV", 1080},
		{"Show.S1E2.1080P.HDTV", 1080},
		{"Movie.2024.720p.WEB", 0},
		{"Movie.2024.2160.REMUX", 0}, // 不带p后缀不识别, 与过滤器口径一致
	}
	for _, c := range cases {
		if got := ParseResolution(c.name); got != c.want {
			t.Errorf("ParseResolution(%q) = %d, want %d", c.name, got, c.want)
		}
	}
}

func Test_Convert2DownloadHistory(t *testing.T) {
	// 单位数季集号 S1E2 必须识别, 且与 S01E02 归一到同一 key
	tv := &FeedVideo{FeedVideoBase: FeedVideoBase{TorrentName: "Show.S1E2.1080p.HDTV", Type: "tv"}, Name: "Show"}
	h := tv.Convert2DownloadHistory()
	if h == nil {
		t.Fatal("S1E2 未识别")
	}
	if h.Season != "01" || h.Episode != "02" {
		t.Errorf("S1E2 归一化 = %s/%s, want 01/02", h.Season, h.Episode)
	}
	if h.Resolution != 1080 {
		t.Errorf("分辨率 = %d, want 1080", h.Resolution)
	}

	// 两位数字 S01E02 与 S1E2 同 key
	tv2 := &FeedVideo{FeedVideoBase: FeedVideoBase{TorrentName: "Show.S01E02.1080p.WEB", Type: "tv"}, Name: "Show"}
	h2 := tv2.Convert2DownloadHistory()
	if h2 == nil || h2.Season != h.Season || h2.Episode != h.Episode {
		t.Errorf("S01E02 与 S1E2 key 不一致: %+v vs %+v", h2, h)
	}

	// 整季包 Sxx 无集号 → 全集
	tv3 := &FeedVideo{FeedVideoBase: FeedVideoBase{TorrentName: "Show.S01.1080p.WEB", Type: "tv"}, Name: "Show"}
	h3 := tv3.Convert2DownloadHistory()
	if h3 == nil || h3.Season != "01" || h3.Episode != EpisodeAllSeasons {
		t.Errorf("整季包解析 = %+v, want season 01 episode 全集", h3)
	}

	// 无任何 Sxx 标记 → nil
	tv4 := &FeedVideo{FeedVideoBase: FeedVideoBase{TorrentName: "Show.1080p.WEB", Type: "tv"}, Name: "Show"}
	if h4 := tv4.Convert2DownloadHistory(); h4 != nil {
		t.Errorf("无Sxx标记应返回 nil, got %+v", h4)
	}
}
