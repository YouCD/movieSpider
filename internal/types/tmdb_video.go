package types

import (
	"time"
)

// RowData 是 tmdb_video.row_data 列的反序列化视图。
// row_data 存的是 TMDB 详情接口(movie/TV details)的原始 JSON,
// 字段名与 TMDB API 保持一致。图片用 backdrop_path/poster_path 拼 image.tmdb.org 图床 URL。
type RowData struct {
	ID           int    `json:"id"`
	ImdbID       string `json:"imdb_id"`
	MovieTitle   string `json:"title"` // movie 片名
	TVName       string `json:"name"`  // TV 剧名
	Overview     string `json:"overview"`
	BackdropPath string `json:"backdrop_path"`
	PosterPath   string `json:"poster_path"`
	Genres       []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"genres"`
	Credits struct {
		Crew []struct {
			Name string `json:"name"`
			Job  string `json:"job"`
		} `json:"crew"`
		Cast []struct {
			Name string `json:"name"`
		} `json:"cast"`
	} `json:"credits"`
}

// SeasonInfo 季信息
type SeasonInfo struct {
	S      int    `json:"s"`
	E      int    `json:"e"`
	Date   string `json:"date,omitempty"`
	Status string `json:"status,omitempty"`
}

// TMDBVideo TMDB视频数据结构
type TMDBVideo struct {
	ID            int       `gorm:"column:id;type:int(11);AUTO_INCREMENT;primary_key" json:"id"`
	Names         string    `gorm:"uniqueIndex;column:names;type:varchar(255);comment:片名列表;NOT NULL" json:"names"`
	ImdbID        string    `gorm:"uniqueIndex;column:imdb_id;type:varchar(255);comment:imdbID;NOT NULL" json:"imdb_id"`
	RowData       string    `gorm:"column:row_data;type:longtext;comment:原始数据;NOT NULL" json:"row_data"`
	Timestamp     int64     `gorm:"column:timestamp;type:bigint(11);comment:修改创建时间;NOT NULL" json:"timestamp"`
	Type          string    `gorm:"column:type;type:varchar(255);comment:类型;NOT NULL" json:"type"`
	Playable      string    `gorm:"column:playable;type:varchar(255);comment:是否可以播放;NOT NULL" json:"playable"`
	DatePublished string    `gorm:"column:date_published;type:varchar(255);comment:上映时间;NOT NULL" json:"date_published"`
	UpdateTime    time.Time `gorm:"column:update_time;type:datetime;not null;default:CURRENT_TIMESTAMP;comment:更新时间" json:"update_time"`
	SeasonInfo    string    `gorm:"column:season_info;type:longtext;comment:季信息;NOT NULL" json:"season_info"`
}

func (d *TMDBVideo) TableName() string {
	return "tmdb_video"
}

func (d *TMDBVideo) IsDatePublished() bool {
	// 如果没有上映时间，就返回false
	if d.DatePublished == "" {
		return false
	}
	// 校验日期格式, 防止脏数据参与比较
	_, err := time.Parse("2006-01-02", d.DatePublished)
	if err != nil {
		return false
	}
	// ISO 日期字符串可按字典序比较: 今天之前(含今天)上映 → 已上映
	return d.DatePublished <= time.Now().Local().Format("2006-01-02")
}

// IsPublishedToday 判断影片是否正好在今天上映(用于每天定时发的上映通知)。
// IsDatePublished 的语义是"今天或之前已上映", 上映通知不能用它, 否则会把已上映影片每天重复推送。
func (d *TMDBVideo) IsPublishedToday() bool {
	if d.DatePublished == "" {
		return false
	}
	_, err := time.Parse("2006-01-02", d.DatePublished)
	if err != nil {
		return false
	}
	return d.DatePublished == time.Now().Local().Format("2006-01-02")
}
