package aria2

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"movieSpider/internal/config"

	"github.com/youcd/toolkit/log"
)

func init() {
	config.InitConfig("../../config.local.yaml")
}

func Test_aria2_DownloadList(t *testing.T) {
	newAria2, err := NewAria2(config.Config().Downloader.Aria2Label)
	if err != nil {
		t.Error(err)
		return
	}
	// 动态取当前活动任务, 不再依赖硬编码 gid(任务随时可能被删)
	infos, err := newAria2.List()
	if err != nil {
		t.Error(err)
		return
	}
	if len(infos) == 0 {
		t.Skip("当前无活动任务")
	}
	for _, info := range infos {
		fmt.Printf("GID:%s 状态:%s 完成:%s/%s 下载速度:%s\n",
			info.Gid, info.Status, info.CompletedLength, info.TotalLength, info.DownloadSpeed)
	}
}

func Test_aria2_CompletedFiles(t *testing.T) {
	newAria2, err := NewAria2(config.Config().Downloader.Aria2Label)
	if err != nil {
		t.Error(err)
	}
	files := newAria2.CurrentActiveAndStopFiles()
	var msg string
	var msgSb45 strings.Builder
	for _, file := range files {
		msgSb45.WriteString(fmt.Sprintf("\nGID:%s, 大小:%s, 已完成:%s, 文件名:%s", file.GID, file.Size, file.Completed, file.FileName))
	}
	msg += msgSb45.String()

	log.WithCtx(context.Background()).Infof("Report: 下载统计: %s", msg)
	// fmt.Println(bs)
}

func Test_aria2_getAllActiveGID(t *testing.T) {
	// 动态取第一个活动任务, 不再依赖硬编码 gid(任务随时可能被删)
	newAria2, err := NewAria2(config.Config().Downloader.Aria2Label)
	if err != nil {
		t.Error(err)
		return
	}
	infos, err := newAria2.List()
	if err != nil {
		t.Error(err)
		return
	}
	if len(infos) == 0 {
		t.Skip("当前无活动任务")
	}
	gid := infos[0].Gid
	fmt.Println("动态取到活动任务 gid:", gid)
	info, err := newAria2.aria2Client.TellStatus(gid, "files", "gid", "status", "errorMessage", "belongsTo", "following", "followedBy")
	if err != nil {
		t.Error(err)
		return
	}
	fmt.Println(info.Files)
	fmt.Println(info.Status)

	fmt.Println(info.FollowedBy)
}

func Test_aria2_DownloadByMagnet(t *testing.T) {
	urls := []string{
		`magnet:?xt=urn:btih:AEBCD2368F6E5C992B1332B9164AE53B6AF85553&dn=The.Flash.2014.S09E01.1080p.WEB.H264-GGWP%5BTGx%5D&tr=udp://open.stealth.si:80/announce&tr=udp://tracker.tiny-vps.com:6969/announce&tr=udp://tracker.opentrackr.org:1337/announce&tr=udp://tracker.torrent.eu.org:451/announce&tr=udp://explodie.org:6969/announce&tr=udp://tracker.cyberia.is:6969/announce&tr=udp://ipv4.tracker.harry.lu:80/announce&tr=udp://p4p.arenabg.com:1337/announce&tr=udp://tracker.birkenwald.de:6969/announce&tr=udp://tracker.moeking.me:6969/announce&tr=udp://opentor.org:2710/announce&tr=udp://tracker.dler.org:6969/announce&tr=udp://9.rarbg.me:2970/announce&tr=https://tracker.foreverpirates.co:443/announce&tr=http://vps02.net.orel.ru:80/announce`,
	}
	newAria2, err := NewAria2(config.Config().Downloader.Aria2Label)
	if err != nil {
		t.Error(err)
		return
	}
	for _, url := range urls {
		gid, err := newAria2.DownloadByURL(url)
		if err != nil {
			t.Error(err)
			return
		}
		fmt.Println("gidgidgidgid             ", gid)
	}
}
