package types

import "testing"

func Test_BTihFromMagnet(t *testing.T) {
	// hex 形式(大写, 站点常见)
	if got := BTihFromMagnet("magnet:?xt=urn:btih:AEBCD2368F6E5C992B1332B9164AE53B6AF85553&dn=The.Flash"); got != "aebcd2368f6e5c992b1332b9164ae53b6af85553" {
		t.Errorf("大写 hex: got %s", got)
	}
	// hex 形式(小写)
	if got := BTihFromMagnet("magnet:?xt=urn:btih:aebcd2368f6e5c992b1332b9164ae53b6af85553&dn=x"); got != "aebcd2368f6e5c992b1332b9164ae53b6af85553" {
		t.Errorf("小写 hex: got %s", got)
	}
	// base32 形式
	if got := BTihFromMagnet("magnet:?xt=urn:btih:E3K7AVR3HH5CQYEWKJ5WFHHV4G7C5KZA&dn=x"); got != "26d5f0563b39fa286096527b629cf5e1be2eab20" {
		t.Errorf("base32: got %s", got)
	}
	// btih 后面没有其他参数
	if got := BTihFromMagnet("magnet:?xt=urn:btih:AEBCD2368F6E5C992B1332B9164AE53B6AF85553"); got != "aebcd2368f6e5c992b1332b9164ae53b6af85553" {
		t.Errorf("无尾参: got %s", got)
	}
	// 非磁力链接
	if got := BTihFromMagnet("http://example.com/a.rar"); got != "" {
		t.Errorf("http 链接应返回空, got %s", got)
	}
	// 非法长度
	if got := BTihFromMagnet("magnet:?xt=urn:btih:ABC123"); got != "" {
		t.Errorf("短 hash 应返回空, got %s", got)
	}
}

func Test_BTihToBase32(t *testing.T) {
	// hex -> base32, 与 BTihFromMagnet 的 base32 用例互为逆运算
	if got := BTihToBase32("26d5f0563b39fa286096527b629cf5e1be2eab20"); got != "E3K7AVR3HH5CQYEWKJ5WFHHV4G7C5KZA" {
		t.Errorf("hex->base32: got %s", got)
	}
	// 非法输入
	if got := BTihToBase32("xyz"); got != "" {
		t.Errorf("非法 hex 应返回空, got %s", got)
	}
	// 长度不足 20 字节
	if got := BTihToBase32("aebcd236"); got != "" {
		t.Errorf("短 hex 应返回空, got %s", got)
	}
	// 大小写不敏感
	if got := BTihToBase32("26D5F0563B39FA286096527B629CF5E1BE2EAB20"); got != "E3K7AVR3HH5CQYEWKJ5WFHHV4G7C5KZA" {
		t.Errorf("大写 hex 输入: got %s", got)
	}
}
