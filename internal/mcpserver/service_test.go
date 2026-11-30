package mcpserver

import (
	"context"
	"testing"

	"movieSpider/internal/config"
)

func init() {
	config.InitConfig("../../config.local.yaml")
}

func TestMovieService_PlayableTodayMovieTV(t *testing.T) {
	cfg := &MovieServiceConfig{
		AccountID:   config.Config().TMDB.AccountID,
		BearerToken: config.Config().TMDB.BearerToken,
	}
	svc, err := NewMovieService(cfg)
	if err != nil {
		t.Error(err)
		return
	}
	tv, err := svc.PlayableTodayMovieTV(context.Background())
	if err != nil {
		t.Error(err)
	}
	t.Log(tv)
}

func TestValidateDownloadURL(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"magnet链接", "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=test", false},
		{"https.torrent直链", "https://example.com/seeds/ubuntu-24.04.torrent", false},
		{"http.torrent带query", "http://example.com/torrent?file=a.torrent&x=1", true}, // query 里才是 .torrent, path 不是
		{"http.torrent路径", "http://example.com/ubuntu.torrent", false},
		{"普通网页", "https://pan.example.com/s/abc123", true},
		{"ftp协议", "ftp://example.com/a.torrent", true},
		{"空字符串", "  ", true},
		{"magnet缺参数", "magnet:", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDownloadURL(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateDownloadURL(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

func TestExtractInfoHash(t *testing.T) {
	// base32 全 A (32位) → 20字节全零
	zeroB32 := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	zeroHex := "0000000000000000000000000000000000000000"
	tests := []struct {
		name   string
		magnet string
		want   string
	}{
		{"40位hex直接透传", "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=x", "0123456789abcdef0123456789abcdef01234567"},
		{"hex大写转小写", "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567", "0123456789abcdef0123456789abcdef01234567"},
		{"base32转hex", "magnet:?xt=urn:btih:" + zeroB32 + "&dn=x", zeroHex},
		{"base32后跟其他参数", "magnet:?xt=urn:btih:" + zeroB32 + "&tr=udp://tracker:6969", zeroHex},
		{"无btih", "magnet:?xt=urn:ed2k:1234", ""},
		{"hex含非法字符", "magnet:?xt=urn:btih:zzzz456789abcdef0123456789abcdef01234567", ""},
		{"长度错误", "magnet:?xt=urn:btih:abc123", ""},
		{"非磁链", "https://example.com/a.torrent", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractInfoHash(tt.magnet); got != tt.want {
				t.Errorf("extractInfoHash() = %q, want %q", got, tt.want)
			}
		})
	}
}
