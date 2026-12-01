package httpclient

import (
	"fmt"
	"net/http"
	"time"

	"github.com/youcd/toolkit/log"
)

// LoggingTransport 包装 http.RoundTripper，逐条打印请求日志
// (方法/URL/状态码/耗时)，便于观察 API 请求量与限流情况
type LoggingTransport struct {
	Base http.RoundTripper
}

// NewLoggingTransport base 为 nil 时回退到 http.DefaultTransport
func NewLoggingTransport(base http.RoundTripper) *LoggingTransport {
	if base == nil {
		base = http.DefaultTransport
	}
	return &LoggingTransport{Base: base}
}

func (t *LoggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.Base.RoundTrip(req)
	if err != nil {
		log.WithCtx(req.Context()).Errorf("HTTP %s %s 失败: %v (耗时 %s)", req.Method, req.URL, err, time.Since(start))
		return resp, fmt.Errorf("logging transport: %w", err)
	}
	log.WithCtx(req.Context()).Infow(
		"HTTP 请求",
		"method", req.Method,
		"url", req.URL.String(),
		"status", resp.StatusCode,
		"耗时", time.Since(start).String(),
	)
	return resp, nil
}
