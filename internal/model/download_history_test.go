package model

import (
	"testing"

	"movieSpider/internal/types"
)

func Test_decideShouldDownload(t *testing.T) {
	newHistory := func(name, typ, season, episode string, res int64) *types.DownloadHistory {
		return &types.DownloadHistory{Name: name, Type: typ, Season: season, Episode: episode, Resolution: res, TorrentName: "t"}
	}
	tv := "tv"
	movie := "movie"
	hist1080 := newHistory("Show", tv, "01", "02", 1080)
	hist2160 := newHistory("Show", tv, "01", "02", 2160)
	pack1080 := newHistory("Show", tv, "01", types.EpisodeAllSeasons, 1080)
	pack2160 := newHistory("Show", tv, "01", types.EpisodeAllSeasons, 2160)

	cases := []struct {
		name string
		h    *types.DownloadHistory
		hist *types.DownloadHistory
		pack *types.DownloadHistory
		want bool
	}{
		{"新视频无历史", newHistory("Show", tv, "01", "02", 1080), nil, nil, true},
		{"已有同清晰度", newHistory("Show", tv, "01", "02", 1080), hist1080, nil, false},
		{"已有更高清", newHistory("Show", tv, "01", "02", 1080), hist2160, nil, false},
		{"升级下载", newHistory("Show", tv, "01", "02", 2160), hist1080, nil, true},
		{"全集包抑制同清晰度单集", newHistory("Show", tv, "01", "02", 1080), nil, pack1080, false},
		{"全集包抑制低清晰度单集", newHistory("Show", tv, "01", "02", 1080), nil, pack2160, false},
		{"单集高于全集包仍下载", newHistory("Show", tv, "01", "02", 2160), nil, pack1080, true},
		{"分辨率0拒绝", newHistory("Show", tv, "01", "02", 0), nil, nil, false},
		{"电影不适用全集包规则", newHistory("Movie", movie, "", "", 1080), nil, pack1080, true},
	}
	for _, c := range cases {
		got := decideShouldDownload(c.h, c.hist, c.pack)
		if got.ShouldDownload != c.want {
			t.Errorf("%s: ShouldDownload = %v, want %v (reason: %s)", c.name, got.ShouldDownload, c.want, got.Reason)
		}
	}
}
