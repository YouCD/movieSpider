package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strings"
	"text/template"
	"unicode/utf8"

	"movieSpider/internal/model"
	"movieSpider/internal/types"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/youcd/toolkit/log"
)

func (t *TGBot) SendReportFeedVideosMsg(ctx context.Context, msgChatID, msgID int64) {
	count, err := model.NewMovieDB().CountFeedVideo()
	if err != nil {
		log.WithCtx(ctx).Error(err)
	}
	reportFeedVideosTmpl := template.New("reportFeedVideosTmpl")
	_, _ = reportFeedVideosTmpl.Parse(`<b>Feed数据统计</b>
{{range .}} <b>{{ .Web }}：</b>   {{ .Count }}
{{end}} 
`)
	b := new(bytes.Buffer)
	_ = reportFeedVideosTmpl.Execute(b, count)

	t.sendWithBot(ctx, "Feed数据统计: "+b.String(), func(botClient *bot.Bot) error {
		_, err := botClient.SendMessage(ctx, &bot.SendMessageParams{
			ChatID:    msgChatID,
			Text:      b.String(),
			ParseMode: models.ParseModeHTML,
			ReplyParameters: &models.ReplyParameters{
				MessageID: int(msgID),
			},
		})
		if err != nil {
			return fmt.Errorf("SendMessage: %w", err)
		}
		return nil
	})
}

// msgType 通知消息字段。所有文本字段在构造时已做 HTML 转义, 模板直接渲染。
type msgType struct {
	Name          string
	ImdbID        string
	DatePublished string
	Director      []string
	Actor         []string
	Genre         []string
	Description   string
	File          string
	Size          string
	Gid           string
	ErrorMsg      string
}

// baseMsgTmpl 基础消息模板，包含所有通知共用的部分。
// 豆瓣链接已移除: 旧实现依赖的 rowData.URL 在 TMDB row_data 里根本不存在, 渲染出来永远是空链接。
// IMDB 链接改用 row_data 里真实存在的 imdb_id 生成。
const baseMsgTmpl = `<b>片名：</b> {{.Name}}
{{if .ImdbID}}<b>IMDB：</b> <a href="https://www.imdb.com/title/{{.ImdbID}}/">{{.ImdbID}}</a>
{{end}}{{if .DatePublished}}<b>上映时间：</b> {{.DatePublished}}
{{end}}{{if .Director}}<b>导演：</b> {{range .Director}}{{.}} {{end}}
{{end}}{{if .Actor}}<b>演员：</b> {{range .Actor}}{{.}} {{end}}
{{end}}{{if .Genre}}<b>类型：</b> {{range .Genre}}{{.}} {{end}}
{{end}}{{if .Description}}<b>简介：</b> {{.Description}}
{{end}}{{if .Gid}}<b>任务：</b> {{.Gid}}{{if .File}}
<b>文件：</b> {{.File}}{{end}}{{if .Size}}
<b>大小：</b> {{.Size}}{{end}}{{end}}{{if .ErrorMsg}}
<b>错误：</b> {{.ErrorMsg}}{{end}}`

// notificationTemplates 定义不同通知类型的模板
var notificationTemplates = map[notifyType]string{
	notifyTypeDownload: `<b>下载通知</b>
` + baseMsgTmpl,
	notifyTypeDatePublished: `<b>上映通知</b>
` + baseMsgTmpl,
	notifyTypeDownloadComplete: `<b>下载完毕通知</b>
` + baseMsgTmpl,
	notifyTypeDownloadFailed: `<b>下载失败通知</b>
` + baseMsgTmpl,
}

// maxCaptionLen Telegram caption 长度上限
const maxCaptionLen = 1024

// tmdbImageURL 由 TMDB 图片路径拼出图床 URL, 优先 backdrop(w780), 其次 poster(w500)
func tmdbImageURL(rowData *types.RowData) string {
	if rowData.BackdropPath != "" {
		return "https://image.tmdb.org/t/p/w780" + rowData.BackdropPath
	}
	if rowData.PosterPath != "" {
		return "https://image.tmdb.org/t/p/w500" + rowData.PosterPath
	}
	return ""
}

// truncateRune 按 rune 截断到 n 个字符, 截断时补省略号, 保证不拆半个字符
func truncateRune(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	if n <= 1 {
		return string(runes[:n])
	}
	return string(runes[:n-1]) + "…"
}

// escapeSlice 批量 HTML 转义
func escapeSlice(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = html.EscapeString(s)
	}
	return out
}

var (
	// ErrUnsupportedNotifyType 通知类型未在模板表中注册
	ErrUnsupportedNotifyType = errors.New("unsupported notifyType")
	// ErrNotifyVideoEmpty 通知视频 FeedVideo 与 TMDBVideo 同时为空, 无内容可渲染
	ErrNotifyVideoEmpty = errors.New("FeedVideo 和 TMDBVideo 均为空")
)

func (t *TGBot) notifyTemplate(notifyType notifyType) (*template.Template, error) {
	tmplContent, ok := notificationTemplates[notifyType]
	if !ok {
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedNotifyType, notifyType)
	}
	tmpl, err := template.New("base").Parse(tmplContent)
	if err != nil {
		return nil, fmt.Errorf("解析通知模板: %w", err)
	}
	return tmpl, nil
}

// buildNotifyMessage 组装通知消息。
// TMDB 元数据缺失(ImdbID 为空或反查无果)时降级为纯 feed 信息, 而不是整条丢弃:
// 下载通知/完成通知的价值在于让用户知道任务状态, 海报只是锦上添花。
func (t *TGBot) buildNotifyMessage(ctx context.Context, v *types.DownloadNotifyVideo) (*msgType, string, error) {
	msg := &msgType{
		File:     v.File,
		Size:     v.Size,
		Gid:      v.Gid,
		ErrorMsg: html.EscapeString(v.ErrorMsg),
	}
	var rowData *types.RowData
	switch {
	case v.TMDBVideo != nil:
		rowData = t.fillTMDBVideoMsg(ctx, msg, v.TMDBVideo)
	case v.FeedVideo != nil:
		rowData = t.fillFeedVideoMsg(ctx, msg, v.FeedVideo)
	default:
		return nil, "", ErrNotifyVideoEmpty
	}
	msg.Director = escapeSlice(msg.Director)
	msg.Actor = escapeSlice(msg.Actor)
	msg.Genre = escapeSlice(msg.Genre)
	imageURL := ""
	if rowData != nil {
		imageURL = tmdbImageURL(rowData)
	}
	return msg, imageURL, nil
}

// fillTMDBVideoMsg 从 TMDB 元数据填充消息字段(下载完成通知的主路径)
func (t *TGBot) fillTMDBVideoMsg(ctx context.Context, msg *msgType, video *types.TMDBVideo) *types.RowData {
	var names []string
	err := json.Unmarshal([]byte(video.Names), &names)
	if err != nil || len(names) == 0 {
		log.WithCtx(ctx).Errorf("buildNotifyMessage: 解析片名失败: %v, names: %s", err, video.Names)
	} else {
		msg.Name = html.EscapeString(names[0])
	}
	msg.ImdbID = video.ImdbID
	msg.DatePublished = video.DatePublished
	rd := types.RowData{}
	err = json.Unmarshal([]byte(video.RowData), &rd)
	if err != nil {
		log.WithCtx(ctx).Errorf("buildNotifyMessage: 解析 RowData 失败: %v, imdb_id: %s", err, video.ImdbID)
		return nil
	}
	msg.Description = html.EscapeString(rd.Overview)
	for _, g := range rd.Genres {
		msg.Genre = append(msg.Genre, g.Name)
	}
	for _, c := range rd.Credits.Crew {
		if c.Job == "Director" {
			msg.Director = append(msg.Director, c.Name)
		}
	}
	for _, c := range rd.Credits.Cast {
		if len(msg.Actor) < 5 {
			msg.Actor = append(msg.Actor, c.Name)
		}
	}
	return &rd
}

// fillFeedVideoMsg 用 feed 信息填消息, 再反查 TMDB 补充元数据; 失败时降级为纯 feed 信息
func (t *TGBot) fillFeedVideoMsg(ctx context.Context, msg *msgType, fv *types.FeedVideo) *types.RowData {
	msg.Name = html.EscapeString(fv.Name)
	msg.ImdbID = fv.ImdbID
	if fv.ImdbID == "" {
		return nil
	}
	video, err := model.NewMovieDB().FetchOneTMDBVideoByImdbID(ctx, fv.ImdbID)
	if err != nil {
		log.WithCtx(ctx).Warnf("buildNotifyMessage: 反查 TMDB 失败, 降级为纯 feed 通知: %v, imdb_id: %s", err, fv.ImdbID)
		return nil
	}
	if video == nil {
		return nil
	}
	var names []string
	if err := json.Unmarshal([]byte(video.Names), &names); err == nil && len(names) > 0 {
		msg.Name = html.EscapeString(names[0])
	}
	msg.DatePublished = video.DatePublished
	rd := types.RowData{}
	if err := json.Unmarshal([]byte(video.RowData), &rd); err != nil {
		return nil
	}
	msg.Description = html.EscapeString(rd.Overview)
	for _, g := range rd.Genres {
		msg.Genre = append(msg.Genre, g.Name)
	}
	return &rd
}

// SendDatePublishedOrDownloadMsg 发送电影上映消息或下载通知。
// 有图走 SendPhoto(图片用 TMDB 图床 URL, Telegram 服务端拉取), 无图降级 SendMessage 纯文本。
func (t *TGBot) SendDatePublishedOrDownloadMsg(ctx context.Context, v *types.DownloadNotifyVideo, notify notifyType) {
	// 锁由调用方负责(downloadCompleteNotify 持 t.mtx 调用, 其余调用方不加锁), 这里不再重复加锁防死锁
	msg, imageURL, err := t.buildNotifyMessage(ctx, v)
	if err != nil {
		log.WithCtx(ctx).Error(err)
		return
	}
	tmpl, err := t.notifyTemplate(notify)
	if err != nil {
		log.WithCtx(ctx).Error(err)
		return
	}
	b := strings.Builder{}
	err = tmpl.Execute(&b, msg)
	if err != nil {
		log.WithCtx(ctx).Error(err)
		return
	}
	caption := truncateRune(b.String(), maxCaptionLen)
	t.sendWithBot(ctx, "通知内容: "+caption, func(botClient *bot.Bot) error {
		var lastErr error
		for _, id := range t.IDs {
			var err error
			if imageURL != "" {
				_, err = botClient.SendPhoto(ctx, &bot.SendPhotoParams{
					ChatID:    id,
					Photo:     &models.InputFileString{Data: imageURL},
					Caption:   caption,
					ParseMode: "HTML",
				})
			} else {
				_, err = botClient.SendMessage(ctx, &bot.SendMessageParams{
					ChatID:    id,
					Text:      caption,
					ParseMode: "HTML",
				})
			}
			if err != nil {
				log.WithCtx(ctx).Error(err)
				lastErr = err
			}
		}
		return lastErr
	})
}
