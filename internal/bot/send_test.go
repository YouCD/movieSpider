package bot

import (
	"testing"

	"movieSpider/internal/types"
)

func Test_tmdbImageURL(t *testing.T) {
	cases := []struct {
		name    string
		rowData types.RowData
		want    string
	}{
		{
			name:    "backdrop 优先",
			rowData: types.RowData{BackdropPath: "/bd.jpg", PosterPath: "/poster.jpg"},
			want:    "https://image.tmdb.org/t/p/w780/bd.jpg",
		},
		{
			name:    "无 backdrop 用 poster",
			rowData: types.RowData{PosterPath: "/poster.jpg"},
			want:    "https://image.tmdb.org/t/p/w500/poster.jpg",
		},
		{
			name:    "都没有返回空",
			rowData: types.RowData{},
			want:    "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := tmdbImageURL(&c.rowData); got != c.want {
				t.Errorf("tmdbImageURL() = %q, want %q", got, c.want)
			}
		})
	}
}

func Test_truncateRune(t *testing.T) {
	if got := truncateRune("短文本", 10); got != "短文本" {
		t.Errorf("不截断时返回原文, got %q", got)
	}
	// 10 个 rune, 截断到 5 → 4 个字符 + 省略号(共 5 个 rune)
	long := "一二三四五六七八九十"
	if got := truncateRune(long, 5); got != "一二三四…" {
		t.Errorf("截断到 5 = %q, want 一二三四…", got)
	}
	// 不拆半个字符
	if got := truncateRune("ab中文", 3); got != "ab…" {
		t.Errorf("按 rune 截断 = %q, want ab…", got)
	}
}

func Test_escapeSlice(t *testing.T) {
	got := escapeSlice([]string{"War & Peace", `a<b`})
	if got[0] != "War &amp; Peace" {
		t.Errorf("HTML 转义 & = %q", got[0])
	}
	if got[1] != "a&lt;b" {
		t.Errorf("HTML 转义 < = %q", got[1])
	}
}
