package feedspider

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"movieSpider/internal/config"
	"movieSpider/internal/types"

	"github.com/youcd/toolkit/log"
)

type Eztv struct {
	BaseFeeder
}

func NewEztv() *Eztv {
	return &Eztv{BaseFeeder{
		web: "eztv",
		BaseFeed: types.BaseFeed{
			Scheduling: config.Config().Feed.EZTV.Scheduling,
			Url:        config.Config().Feed.EZTV.Url,
			UseIPProxy: config.Config().Feed.EZTV.UseIPProxy,
		},
	}}
}

func (f *Eztv) Crawler(ctx context.Context) (videos []*types.FeedVideoBase, err error) {
	fd, err := f.FeedParser(ctx).ParseURL(f.Url)
	if err != nil {
		return nil, ErrFeedParseURL
	}
	log.WithCtx(ctx).Debugf("%s Data: %s", f.web, fd.String())
	for _, v := range fd.Items {
		fVideo := new(types.FeedVideoBase)
		fVideo.Web = f.web
		fVideo.TorrentName = v.Title
		fVideo.TorrentURL = v.Link
		fVideo.Magnet = v.Extensions["torrent"]["magnetURI"][0].Value
		//nolint:errchkjson // RowData 仅诊断用途, marshal 失败留空可接受
		bytes, _ := json.Marshal(v)
		fVideo.Type = strings.ToLower(v.Categories[0])
		fVideo.RowData = sql.NullString{String: string(bytes)}
		videos = append(videos, fVideo)
	}
	return
}
