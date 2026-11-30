package types

import (
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//nolint:tagliatelle
type BaseFeed struct {
	Scheduling string `json:"Scheduling" yaml:"Scheduling" validate:"cron" `
	Url        string `json:"Url" yaml:"Url" validate:"http_url" `
	UseIPProxy bool   `json:"UseIPProxy,omitempty" yaml:"UseIPProxy,omitempty"`
}

//nolint:tagliatelle
type FeedVideoBase struct {
	TorrentName string         `gorm:"uniqueIndex:nt;column:torrent_name;type:varchar(255);comment:种子名;NOT NULL" json:"torrent_name"`
	TorrentURL  string         `gorm:"column:torrent_url;type:longtext;comment:种子引用地址;NOT NULL" json:"torrent_url"`
	Magnet      string         `gorm:"column:magnet;type:longtext;comment:磁力链接;NOT NULL;index:idx_magnet,prefix:191" json:"magnet"`
	BTih        string         `gorm:"column:btih;type:varchar(40);comment:BT info hash小写hex;not null;default:'';index" json:"btih"`
	Type        string         `gorm:"column:type;type:varchar(255);comment:tv或movie;NOT NULL" json:"type"`
	RowData     sql.NullString `gorm:"column:row_data;type:longtext;comment:原始数据" json:"row_data"`
	Year        string         `gorm:"column:year;type:varchar(255);comment:年份;NOT NULL" json:"year"`
	Web         string         `gorm:"column:web;type:varchar(255);comment:站点;NOT NULL" json:"web"`
}

//nolint:tagliatelle
type FeedVideo struct {
	FeedVideoBase
	ID        int32  `gorm:"column:id;type:int(11);AUTO_INCREMENT;primary_key" json:"id"`
	Name      string `gorm:"uniqueIndex:nt;column:name;type:varchar(255);comment:片名;NOT NULL" json:"name"`
	Download  int    `gorm:"column:download;type:int(11);comment:1:已经下载;NOT NULL" json:"download"`
	Timestamp int64  `gorm:"column:timestamp;type:bigint(11);comment:修改创建时间;NOT NULL" json:"timestamp"`
	// UpdateTime 由数据库端维护 (DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP), 代码不写入
	UpdateTime time.Time `gorm:"column:update_time;type:datetime;not null;default:CURRENT_TIMESTAMP;comment:更新时间" json:"update_time"`
	ImdbID    string `gorm:"column:imdb_id;type:varchar(255);comment:imdbID;NOT NULL" json:"imdb_id"`
	Season    int    `gorm:"column:season;type:int(11);comment:季;default:0" json:"season"`
	Episode   int    `gorm:"column:episode;type:int(11);comment:集;default:0" json:"episode"`
	Complete  bool   `gorm:"column:complete;type:tinyint(1);comment:是否完成;default:0" json:"complete"`
}

func (f *FeedVideo) TableName() string {
	return "feed_video"
}

func (f *FeedVideo) VideoType() VideoType {
	return Convert2VideoType(f.Type)
}

// EpisodeAllSeasons 整季包的集数占位值
const EpisodeAllSeasons = "全集"

var (
	// 季/集支持 1-2 位数字: S1E2 与 S01E02 等价, 归一化后同一 key
	tvRegSxxExx   = regexp.MustCompile("[Ss]([0-9]{1,2})[eE]([0-9]{1,2})")
	tvRegSxx      = regexp.MustCompile("[Ss]([0-9]{1,2})")
	resolutionReg = regexp.MustCompile("(2160p|2160P|1080p|1080P)")
)

// normalizeSxEx 季/集数字统一补零为两位, 使 S1E2 与 S01E02 归一到同一 key
func normalizeSxEx(s string) string {
	n, err := strconv.Atoi(s)
	if err != nil {
		return s
	}
	return fmt.Sprintf("%02d", n)
}

func (f *FeedVideo) Convert2DownloadHistory() *DownloadHistory {
	var downloadHistory DownloadHistory
	downloadHistory.TorrentName = f.TorrentName
	downloadHistory.Type = f.Type
	downloadHistory.ImdbID = f.ImdbID
	downloadHistory.Name = f.Name
	//nolint:exhaustive
	switch f.VideoType() {
	case VideoTypeTV:
		// 这个匹配的是 SxxExx 的格式
		TVNameArr := tvRegSxxExx.FindStringSubmatch(f.TorrentName)
		downloadHistory.Resolution = ParseResolution(f.TorrentName)
		if len(TVNameArr) <= 2 {
			// 这个匹配的是 Sxx 的格式
			TVNameArr = tvRegSxx.FindStringSubmatch(f.TorrentName)
			if len(TVNameArr) == 0 {
				return nil
			}

			downloadHistory.Season = normalizeSxEx(TVNameArr[1])
			downloadHistory.Episode = EpisodeAllSeasons

			return &downloadHistory
		}
		downloadHistory.Episode = normalizeSxEx(TVNameArr[2])
		downloadHistory.Season = normalizeSxEx(TVNameArr[1])
	case VideoTypeMovie:
		downloadHistory.Resolution = ParseResolution(f.TorrentName)
	}

	return &downloadHistory
}

// BTihFromMagnet 从磁力链接提取 BT info hash, 统一转为小写 hex
// 兼容 xt=urn:btih:<40位hex> 与 xt=urn:btih:<32位base32> 两种形式, 其他形式返回空串
func BTihFromMagnet(magnet string) string {
	const marker = "urn:btih:"
	idx := strings.Index(magnet, marker)
	if idx == -1 {
		return ""
	}
	rest := magnet[idx+len(marker):]
	if i := strings.IndexAny(rest, "& \t"); i != -1 {
		rest = rest[:i]
	}
	rest = strings.ToLower(rest)
	if len(rest) == 40 {
		for _, c := range rest {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return ""
			}
		}
		return rest
	}
	if len(rest) == 32 {
		if b, err := base32.StdEncoding.DecodeString(strings.ToUpper(rest)); err == nil && len(b) == 20 {
			return hex.EncodeToString(b)
		}
	}
	return ""
}

// BTihToBase32 把 40 位 hex info hash 转成 32 位 base32 形式
// 磁力链接 btih 的另一种写法, 输入不是合法 40 位 hex 时返回空串
func BTihToBase32(hexHash string) string {
	b, err := hex.DecodeString(strings.ToLower(hexHash))
	if err != nil || len(b) != 20 {
		return ""
	}
	return base32.StdEncoding.EncodeToString(b)
}

// ParseResolution
//
//	@Description: 解析分辨率, 2160p/1080p 返回对应数值, 其它(含720p/不带p后缀)返回0
//	@param torrentName
//	@return resolution
func ParseResolution(torrentName string) (resolution int64) {
	resolutionArr := resolutionReg.FindStringSubmatch(torrentName)
	if len(resolutionArr) < 1 {
		return 0
	}
	//  转换为int
	_, err := fmt.Sscanf(resolutionArr[1], "%d", &resolution)
	if err != nil {
		return 0
	}
	return
}
