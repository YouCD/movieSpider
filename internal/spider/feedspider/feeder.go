package feedspider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"movieSpider/internal/httpclient"
	"movieSpider/internal/types"

	"github.com/mmcdole/gofeed"
)

type Feeder interface {
	Scheduling() string
	WebName() string
	URL() string
	Crawler(ctx context.Context) ([]*types.FeedVideoBase, error)
}
type Crawler func() ([]*types.FeedVideo, error)

type BaseFeeder struct {
	types.BaseFeed
	web string
}

func (b *BaseFeeder) HTTPClient() *http.Client {
	return httpclient.HTTPClient
}

func (b *BaseFeeder) HTTPClientIPProxyPool(ctx context.Context) *http.Client {
	return httpclient.NewProxyHTTPClient(ctx)
}

func (b *BaseFeeder) HTTPClientDynamic(ctx context.Context) *http.Client {
	if b.UseIPProxy {
		return b.HTTPClientIPProxyPool(ctx)
	}
	return b.HTTPClient()
}

func (b *BaseFeeder) FeedParser(ctx context.Context) *gofeed.Parser {
	fp := gofeed.NewParser()
	fp.Client = b.HTTPClientDynamic(ctx)
	return fp
}

func (b *BaseFeeder) FeedParserUserAgent(ctx context.Context, userAgent string) *gofeed.Parser {
	fp := gofeed.NewParser()
	fp.Client = b.HTTPClientDynamic(ctx)
	fp.UserAgent = userAgent
	return fp
}

func (b *BaseFeeder) Crawler() ([]*types.FeedVideo, error) {
	return nil, nil
}

func (b *BaseFeeder) URL() string {
	return b.BaseFeed.Url
}

func (b *BaseFeeder) Scheduling() string {
	return b.BaseFeed.Scheduling
}

func (b *BaseFeeder) WebName() string {
	return b.web
}

type FeederAbstractFactory interface {
	CreateFeeder(args ...any) Feeder
}

func (b *BaseFeeder) HTTPRequest(ctx context.Context, urlStr string) ([]byte, error) {
	var req *http.Request

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, fmt.Errorf("HTTPRequest new request,err: %w", err)
	}

	resp, err := b.HTTPClientDynamic(ctx).Do(req)
	if err != nil {
		return nil, fmt.Errorf("HTTPRequest do,err: %w", err)
	}
	defer func() {
		if resp != nil {
			_ = resp.Body.Close()
		}
	}()
	//nolint:wrapcheck // 调用方据错误内容决定是否重试, 保留原始错误
	return io.ReadAll(resp.Body)
}

// HTTPRequestStatus 与 HTTPRequest 相同, 额外返回状态码与 Retry-After 头(秒, 无则 0),
// 便于调用方识别 429 限流并按需退避。
func (b *BaseFeeder) HTTPRequestStatus(ctx context.Context, urlStr string) (int, time.Duration, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("HTTPRequest new request,err: %w", err)
	}
	resp, err := b.HTTPClientDynamic(ctx).Do(req)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("HTTPRequest do,err: %w", err)
	}
	defer func() {
		if resp != nil {
			_ = resp.Body.Close()
		}
	}()
	retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, retryAfter, nil, fmt.Errorf("HTTPRequest read body,err: %w", err)
	}
	return resp.StatusCode, retryAfter, body, nil
}

// parseRetryAfter 解析 Retry-After 头, 仅支持秒数形式; 解析失败返回 0
func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}
