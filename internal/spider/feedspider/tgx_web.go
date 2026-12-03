package feedspider

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"movieSpider/internal/types"

	"github.com/PuerkitoBio/goquery"
	"github.com/youcd/toolkit/log"
)

const (
	// tgxMinInterval 相邻详情请求之间的最小间隔, 用于规避 429 限流
	tgxMinInterval = 200 * time.Millisecond
	// tgxMaxRetry 遇到 429 时的最大重试次数
	tgxMaxRetry = 5
)

type TgxWeb struct {
	webHost string
	BaseFeeder
	typ types.VideoType
}

func NewTgxWeb(scheduling string, resourceType types.VideoType, siteURL string, useIPProxy bool) Feeder {
	parse, err := url.Parse(siteURL)
	if err != nil {
		panic(err)
	}
	return &TgxWeb{
		BaseFeed: types.BaseFeed{
			Scheduling: scheduling,
			Url:        siteURL,
			UseIPProxy: useIPProxy,
		},
		web:     "tgx",
		typ:     resourceType,
		webHost: fmt.Sprintf("%s://%s", parse.Scheme, parse.Host),
	}
}

func (t *TgxWeb) Crawler(ctx context.Context) ([]*types.FeedVideoBase, error) {
	log.WithCtx(ctx).Debugf("%s type: %v url: %s", t.web, t.typ, t.Url)
	resp, err := t.HTTPRequest(ctx, t.Url)
	if err != nil {
		return nil, fmt.Errorf("%s new request,url: %s, err: %w", t.web, t.Url, err)
	}
	var videosArr []*types.FeedVideoBase
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(resp))
	if err != nil {
		return nil, fmt.Errorf("getMovies goquery,err: %w", err)
	}

	selector := "#panelmain > div.panel-body > div.container-fluid > div > div"

	doc.Find(selector).Each(func(_ int, selection *goquery.Selection) {
		var video types.FeedVideoBase
		selector = `div.tgxtablecell.clickable-row.click.textshadow.rounded.txlight > div > a.txlight`
		video.TorrentName = selection.Find(selector).Text()
		video.TorrentURL = fmt.Sprintf("%s/%s", t.webHost, selection.Find(selector).AttrOr("href", ""))
		video.Type = t.typ.String()
		video.Web = t.web
		videosArr = append(videosArr, &video)
	})
	var videosList []*types.FeedVideoBase
	for i, v := range videosArr {
		if i > 0 {
			time.Sleep(tgxMinInterval)
		}
		magnet, ok := t.fetchMagnet(ctx, v.TorrentURL)
		if !ok {
			continue
		}
		v.Magnet = magnet
		videosList = append(videosList, v)
	}
	return videosList, nil
}

// fetchMagnet 抓取详情页中的 magnet 链接; 遇到 429 按 Retry-After 退避重试,
// 无 Retry-After 时用指数退避。返回 (magnet, 是否成功)。
func (t *TgxWeb) fetchMagnet(ctx context.Context, torrentURL string) (string, bool) {
	selector := "#covercell > center > a.btn.btn-danger.lift.txlight.dl-magnet"
	for attempt := 0; attempt <= tgxMaxRetry; attempt++ {
		status, retryAfter, resp, err := t.HTTPRequestStatus(ctx, torrentURL)
		if err != nil {
			log.WithCtx(ctx).Warnf("tgx: %s", err)
			return "", false
		}
		if status == http.StatusTooManyRequests {
			if attempt == tgxMaxRetry {
				log.WithCtx(ctx).Warnf("tgx: 429 重试 %d 次仍被限流: %s", tgxMaxRetry, torrentURL)
				return "", false
			}
			wait := retryAfter
			if wait <= 0 {
				wait = tgxMinInterval * time.Duration(1<<uint(attempt)) // 指数退避
			}
			log.WithCtx(ctx).Warnf("tgx: 429 限流, %s 后重试(%d/%d): %s", wait, attempt+1, tgxMaxRetry, torrentURL)
			time.Sleep(wait)
			continue
		}
		if status != http.StatusOK {
			log.WithCtx(ctx).Warnf("tgx: 状态码 %d: %s", status, torrentURL)
			return "", false
		}
		doc, err := goquery.NewDocumentFromReader(bytes.NewReader(resp))
		if err != nil {
			log.WithCtx(ctx).Warnf("tgx: %s", err)
			return "", false
		}
		return doc.Find(selector).AttrOr("href", ""), true
	}
	return "", false
}
