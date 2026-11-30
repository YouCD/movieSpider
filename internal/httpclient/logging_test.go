package httpclient

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoggingTransport_Passthrough(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	client := &http.Client{Transport: NewLoggingTransport(nil)}
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("GET 失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码错误: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应体失败: %v", err)
	}
	if string(body) != `{"ok":true}` {
		t.Fatalf("响应体被破坏: %s", body)
	}
}

func TestLoggingTransport_Error(t *testing.T) {
	client := &http.Client{Transport: NewLoggingTransport(nil)}
	// 指向一个必然失败的地址, 验证 error 路径不 panic 且错误透传
	_, err := client.Get("http://127.0.0.1:1/")
	if err == nil {
		t.Fatal("预期请求失败, 实际成功")
	}
	_ = context.Background()
}
