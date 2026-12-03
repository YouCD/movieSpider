package tools

import (
	"fmt"
	"strings"
)

// RemoveSpaceItem
//
//	@Description: 去除数组中的空格
//	@param a
//	@return ret
func RemoveSpaceItem(a []string) (ret []string) {
	aLen := len(a)
	for i := range aLen {
		if (i > 0 && a[i-1] == a[i]) || len(a[i]) == 0 {
			continue
		}
		ret = append(ret, a[i])
	}
	return
}

// ExcludeVideo
// ExcludeVideo 排除  480p 720p  dvsux  hdr 视频源
//
//	@Description:
//	@param name
//	@return bool
//
//nolint:dupword // godoc 模板固定格式, 单词重复非笔误
func ExcludeVideo(name string, excludeWords []string) bool {
	lowerTorrentName := strings.ToLower(name)
	for _, word := range excludeWords {
		if strings.Contains(lowerTorrentName, word) {
			return true
		}
	}
	return false
}

func ByteCountBinary(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// ContainsChinese 判断字符串中是否包含中文
func ContainsChinese(s string) bool {
	for _, r := range s {
		if r >= '\u4e00' && r <= '\u9fff' {
			return true
		}
	}
	return false
}
