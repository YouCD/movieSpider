package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// HasWatchProviders 检查是否有可用的观看提供商
func HasWatchProviders(providers *WatchProvidersResponse) bool {
	if providers == nil || len(providers.Results) == 0 {
		return false
	}

	// 遍历所有国家/地区的提供商
	for _, result := range providers.Results {
		// 检查是否有流媒体订阅
		if result.Flatrate != nil && len(*result.Flatrate) > 0 {
			return true
		}
		// 检查是否有租赁
		if result.Rent != nil && len(*result.Rent) > 0 {
			return true
		}
		// 检查是否有购买
		if result.Buy != nil && len(*result.Buy) > 0 {
			return true
		}
	}

	return false
}

// ErrNon200Status TMDB API 返回非 200 状态码
var ErrNon200Status = errors.New("non-200 status code")

func (c *Client) fmtOptions(urlOptions map[string]string) string {
	var options strings.Builder
	if len(urlOptions) > 0 {
		for key, value := range urlOptions {
			fmt.Fprintf(&options, "&%s=%s", key, url.QueryEscape(value))
		}
	}
	return options.String()
}

func (c *Client) get(ctx context.Context, url string, data any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("could not fetch the url: %w", err)
	}
	req.Header.Add("Content-Type", "application/json;charset=utf-8")
	if c.bearerToken != "" {
		req.Header.Add("Authorization", "Bearer "+c.bearerToken)
	}
	res, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("could not fetch the url: %w", err)
	}
	defer func() { _ = res.Body.Close() }() // 只读关闭, 失败无意义

	if res.StatusCode == http.StatusNoContent {
		return nil
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s", ErrNon200Status, res.Status)
	}
	err = json.NewDecoder(res.Body).Decode(data)
	if err != nil {
		return fmt.Errorf("could not decode the data: %w", err)
	}
	return nil
}
