package searchspider

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"movieSpider/internal/model"
	"movieSpider/internal/types"

	"github.com/mmcdole/gofeed"
	"github.com/youcd/toolkit/log"
)

const (
	urlBt4g = "https://bt4g.org"
)

type BT4g struct {
	url        string
	resolution types.Resolution
	web        string
}

// NewFeedBt4g 创建 BT4g 爬虫, 失败时返回 nil
func NewFeedBt4g(name string, resolution types.Resolution) *BT4g {
	parse, err := url.Parse(urlBt4g)
	if err != nil {
		log.WithCtx(context.Background()).Error(err)
		return nil
	}

	bURL := fmt.Sprintf("%s://%s/search/%s/bysize/1?page=rss", parse.Scheme, parse.Host, name)
	return &BT4g{url: bURL, resolution: resolution, web: "BT4g"}
}

//nolint:nakedret // 多处出口复用命名返回值
func (b *BT4g) Search(ctx context.Context) (videos []*types.FeedVideo, err error) {
	f := gofeed.NewParser()
	fd, err := f.ParseURL(b.url)
	if fd == nil {
		//nolint:err113 // 哨兵语义错误, 调用方据此判断无数据
		return nil, errors.New("BT4G: 没有feed数据")
	}
	log.WithCtx(context.Background()).Debugf("BT4G Config: %#v", b)
	log.WithCtx(context.Background()).Debugf("BT4G Data: %#v", fd.String())
	if len(fd.Items) == 0 {
		//nolint:err113 // 同上, 无数据哨兵错误
		return nil, errors.New("BT4G: 没有feed数据")
	}
	for _, v := range fd.Items {
		// 片名
		if v.Link == "" {
			continue
		}

		fVideo := new(types.FeedVideo)
		fVideo.Web = b.web
		fVideo.Magnet = v.Link
		// 种子名
		fVideo.TorrentName = v.Title

		fVideo.TorrentURL = v.GUID
		fVideo.Type = "other"
		//nolint:errchkjson // RowData 仅诊断用途, marshal 失败留空可接受
		bytes, _ := json.Marshal(v)

		fVideo.RowData = sql.NullString{String: string(bytes)}
		videos = append(videos, fVideo)
	}

	model.ProxySaveVideo2DB(ctx, videos...)
	// 指定清晰度
	if b.resolution != types.ResolutionOther {
		var resolutionVideos []*types.FeedVideo
		for _, v := range videos {
			if strings.Contains(v.Name, b.resolution.Res()) {
				resolutionVideos = append(resolutionVideos, v)
			}
		}
		return resolutionVideos, nil
	}
	return
}
