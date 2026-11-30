package types

import "time"

//nolint:tagliatelle
type DownloadHistory struct {
	ID          int    `gorm:"column:id;type:int(11);AUTO_INCREMENT;primary_key" json:"id"`
	Name        string `gorm:"uniqueIndex:tv_index;column:name;type:varchar(255);comment:片名;NOT NULL" json:"name"`
	Type        string `gorm:"uniqueIndex:tv_index;column:type;type:varchar(255);comment:tv或movie;NOT NULL" json:"type"`
	TorrentName string `gorm:"column:torrent_name;type:varchar(255);comment:种子名;NOT NULL" json:"torrent_name"`
	Timestamp   int64  `gorm:"column:timestamp;type:bigint(11);comment:修改创建时间;NOT NULL" json:"timestamp"`
	// UpdateTime 由数据库端维护 (DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP), 不加 autoUpdateTime 以免客户端写入覆盖
	UpdateTime time.Time `gorm:"column:update_time;type:datetime;not null;default:CURRENT_TIMESTAMP;comment:更新时间" json:"update_time"`
	Resolution int64     `gorm:"column:resolution;type:bigint(11);comment:分辨率;NOT NULL" json:"resolution"`
	Season     string    `gorm:"uniqueIndex:tv_index;column:season;type:varchar(3);comment:季数;NOT NULL" json:"season"`
	Episode    string    `gorm:"uniqueIndex:tv_index;column:episode;type:varchar(3);comment:集数;NOT NULL" json:"episode"`
	ImdbID     string    `gorm:"column:imdb_id;type:varchar(255);comment:imdbID;NOT NULL" json:"imdb_id"`
}

func (m *DownloadHistory) TableName() string {
	return "download_history"
}
