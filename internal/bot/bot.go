package bot

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"movieSpider/internal/aria2"
	"movieSpider/internal/bus"
	"movieSpider/internal/config"
	"movieSpider/internal/download"
	"movieSpider/internal/httpclient"
	"movieSpider/internal/tools"
	"movieSpider/internal/types"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/youcd/toolkit/log"
)

//nolint:gochecknoglobals,unused
var (
	tgBotClient *TGBot
	tgBotMtx    sync.Mutex
)

const (
	CMDMoveDownload     = "movie_download"
	CMDReportDownload   = "report_download"
	CMDReportFeedVideos = "report_feedvioes"
)

type TGBot struct {
	botToken string
	IDs      []int
	bot      *bot.Bot
	// botMtx 保护 bot 客户端的创建状态, 与 t.mtx(通知发送串行化)分离, 避免发送路径重入时死锁
	botMtx sync.Mutex
	mtx    sync.Mutex
}

// NewTgBot 创建一个TGBot实例。
// TG 客户端创建失败(网络/代理异常)时也返回可用实例, StartBot 会在后台自动重试;
// aria2 下载追踪和通知流水线不再受 TG 可用性影响
func NewTgBot(botToken string, tgIDs []int) *TGBot {
	if tgBotClient != nil {
		return tgBotClient
	}
	tgBotMtx.Lock()
	defer tgBotMtx.Unlock()
	if tgBotClient != nil {
		return tgBotClient
	}

	t := &TGBot{botToken: botToken, IDs: tgIDs}
	t.tryCreateBot(context.Background())
	return t
}

// tryCreateBot 尝试创建并启动 TG 客户端(幂等, 重复调用安全)。
// 返回客户端当前是否可用; 失败时由调用方决定重试策略
//
//nolint:dupl
func (t *TGBot) tryCreateBot(ctx context.Context) bool {
	t.botMtx.Lock()
	defer t.botMtx.Unlock()
	if t.bot != nil {
		return true
	}

	opts := []bot.Option{}

	if config.Config().Global.ProxyURL != "" {
		log.WithCtx(ctx).Info("ProxyURL ", config.Config().Global.ProxyURL)
		client := httpclient.NewProxyHTTPClient(ctx)
		opts = append(opts, bot.WithHTTPClient(time.Second*60, client))
	}

	b, err := bot.New(t.botToken, opts...)
	if err != nil {
		log.WithCtx(ctx).Errorf("创建 TG bot 失败: %v (后台自动重试中)", err)
		return false
	}
	t.bot = b

	// 获取 bot 信息
	me, err := b.GetMe(ctx)
	if err != nil {
		log.WithCtx(ctx).Errorf("获取 bot 信息失败: %v", err)
	} else {
		log.WithCtx(ctx).Infof("TG bot 就绪, Authorized on account %s", me.Username)
	}

	// 注册命令处理器
	b.RegisterHandler(bot.HandlerTypeMessageText, CMDReportDownload, bot.MatchTypeCommand, t.handleReportDownloadHandler)
	b.RegisterHandler(bot.HandlerTypeMessageText, CMDReportFeedVideos, bot.MatchTypeCommand, t.handleReportFeedVideosHandler)
	b.RegisterHandler(bot.HandlerTypeMessageText, CMDMoveDownload, bot.MatchTypeCommand, t.handleMovieDownloadHandler)

	// 启动 bot。Start 是阻塞式更新轮询循环, 必须独立 goroutine 跑,
	// 否则调用方(NewTgBot 在 core.Start 里是同步调用)会被永久卡住
	go b.Start(ctx)
	return true
}

// sendWithBot TG 客户端可用时执行 sendFn;
// 未就绪时尝试创建一次(不阻塞等待), 仍失败则把通知内容完整写入 ERROR 日志, 保证通知不静默丢失
func (t *TGBot) sendWithBot(ctx context.Context, what string, sendFn func(b *bot.Bot) error) {
	t.botMtx.Lock()
	b := t.bot
	t.botMtx.Unlock()
	if b == nil {
		if !t.tryCreateBot(ctx) {
			log.WithCtx(ctx).Errorf("TG bot 不可用, 通知未发送: %s", what)
			return
		}
		t.botMtx.Lock()
		b = t.bot
		t.botMtx.Unlock()
	}
	if err := sendFn(b); err != nil {
		log.WithCtx(ctx).Error(err)
	}
}

type notifyType int

const (
	notifyTypeDownload notifyType = iota + 1
	notifyTypeDownloadComplete
	notifyTypeDatePublished
	notifyTypeDownloadFailed // 下载失败(aria2 状态 error)通知
)

// StartBot 启动bot。
// 三条通知流水线(下载/上映/下载完毕, 含 aria2 追踪表重建)无条件启动;
// TG 客户端创建失败只影响消息投递, 后台每 30 秒自动重试直到成功
func (t *TGBot) StartBot(ctx context.Context) {
	// 发送通知 下载 通知
	t.downloadNotify(ctx)
	// 发送通知 上映 通知
	t.datePublishedNotify(ctx)
	// 发送通知 下载完毕 通知
	t.downloadCompleteNotify(ctx)

	// TG 客户端未就绪时(代理/网络异常), 后台每 30 秒重试, 恢复后通知自动恢复
	if !t.tryCreateBot(ctx) {
		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					if t.tryCreateBot(ctx) {
						return
					}
				case <-ctx.Done():
					return
				}
			}
		}()
	}
}

// handleReportDownloadHandler 处理下载报告命令
func (t *TGBot) handleReportDownloadHandler(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	if update.Message.From == nil {
		log.WithCtx(ctx).Warnf("消息无发送者信息, chatID: %d, 拒绝执行", update.Message.Chat.ID)
		return
	}

	if !t.checkUser(update.Message.Chat.ID, update) {
		log.WithCtx(ctx).Warnf("用户 %s(%d) 没有权限执行命令", update.Message.From.Username, update.Message.From.ID)
		return
	}

	aria2Server, err := aria2.NewAria2(config.Config().Downloader.Aria2Label)
	if err != nil {
		log.WithCtx(ctx).Error(err)
		t.sendReplyMessage(update.Message.Chat.ID, update.Message.ID, "aria2下载器服务异常")
		return
	}

	files := aria2Server.CurrentActiveAndStopFiles()
	var sb strings.Builder
	for _, file := range files {
		fileName := truncateString(file.FileName, 40)
		sb.WriteString(fmt.Sprintf("%-40s | %s\n", fileName, file.Completed))
	}

	t.sendReplyMessage(update.Message.Chat.ID, update.Message.ID, sb.String())
}

// handleReportFeedVideosHandler 处理 Feed 视频报告命令
func (t *TGBot) handleReportFeedVideosHandler(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	if update.Message.From == nil {
		log.WithCtx(ctx).Warnf("消息无发送者信息, chatID: %d, 拒绝执行", update.Message.Chat.ID)
		return
	}

	if !t.checkUser(update.Message.Chat.ID, update) {
		log.WithCtx(ctx).Warnf("用户 %s(%d) 没有权限执行命令", update.Message.From.Username, update.Message.From.ID)
		return
	}

	t.SendReportFeedVideosMsg(ctx, update.Message.Chat.ID, int64(update.Message.ID))
}

// handleMovieDownloadHandler 处理电影下载命令
func (t *TGBot) handleMovieDownloadHandler(ctx context.Context, b *bot.Bot, update *models.Update) {
	if update.Message == nil {
		return
	}
	if update.Message.From == nil {
		log.WithCtx(ctx).Warnf("消息无发送者信息, chatID: %d, 拒绝执行", update.Message.Chat.ID)
		return
	}

	if !t.checkUser(update.Message.Chat.ID, update) {
		log.WithCtx(ctx).Warnf("用户 %s(%d) 没有权限执行命令", update.Message.From.Username, update.Message.From.ID)
		return
	}

	// 获取命令参数
	text := update.Message.Text
	// 移除命令部分，获取参数
	args := strings.TrimPrefix(text, "/"+CMDMoveDownload)
	args = strings.TrimSpace(args)
	pars := tools.RemoveSpaceItem(strings.Split(args, " "))

	if len(pars) < 2 {
		t.sendReplyMessage(update.Message.Chat.ID, update.Message.ID, "参数不足，格式: /movie_download <name> <resolution>")
		return
	}

	downloader := download.NewDownloader(config.Config().Downloader.Scheduling)
	downloadMsg := downloader.DownloadByName(ctx, pars[0], pars[1])
	t.sendReplyMessage(update.Message.Chat.ID, update.Message.ID, downloadMsg)
}

// sendReplyMessage 发送回复消息
func (t *TGBot) sendReplyMessage(chatID int64, messageID int, text string) {
	ctx := context.Background()
	t.sendWithBot(ctx, "回复消息: "+text, func(b *bot.Bot) error {
		_, err := b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: chatID,
			Text:   text,
			ReplyParameters: &models.ReplyParameters{
				MessageID: messageID,
			},
		})
		return err
	})
}

// truncateString 截断字符串到指定长度
func truncateString(s string, maxLen int) string {
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	nameRune := []rune(s)
	return string(nameRune[:maxLen])
}

// SendStrMsg 发送字符串消息
func (t *TGBot) SendStrMsg(msg string) {
	ctx := context.Background()
	t.sendWithBot(ctx, "文本消息: "+msg, func(b *bot.Bot) error {
		var lastErr error
		for _, id := range t.IDs {
			if _, err := b.SendMessage(ctx, &bot.SendMessageParams{
				ChatID: int64(id),
				Text:   msg,
			}); err != nil {
				log.WithCtx(ctx).Error(err)
				lastErr = err
			}
		}
		return lastErr
	})
}

// inArray 判断数组中是否存在某个值
func inArray(val int, array []int) bool {
	for _, v := range array {
		if v == val {
			return true
		}
	}
	return false
}

// checkUser 检查用户是否有权限
func (t *TGBot) checkUser(chatID int64, update *models.Update) bool {
	if !inArray(int(chatID), config.Config().TG.TgIDs) {
		t.sendReplyMessage(chatID, update.Message.ID, "您没有权限")
		return false
	}
	return true
}

// downloadNotify 下载通知
func (t *TGBot) downloadNotify(ctx context.Context) {
	go func() {
		for {
			select {
			case video, ok := <-bus.DownloadNotifyChan:
				if !ok {
					return
				}
				t.SendDatePublishedOrDownloadMsg(ctx, video, notifyTypeDownload)
			case <-ctx.Done():
				return
			}
		}
	}()
}

// datePublishedNotify 上映通知
func (t *TGBot) datePublishedNotify(ctx context.Context) {
	go func() {
		for {
			select {
			case v, ok := <-bus.DatePublishedChan:
				if !ok {
					return
				}
				t.SendDatePublishedOrDownloadMsg(ctx, &types.DownloadNotifyVideo{
					TMDBVideo: v,
				}, notifyTypeDatePublished)
			case <-ctx.Done():
				return
			}
		}
	}()
}

// downloadCompleteNotify 下载完成通知
func (t *TGBot) downloadCompleteNotify(ctx context.Context) {
	go func() {
		aria2Server, err := aria2.NewAria2(config.Config().Downloader.Aria2Label)
		if err != nil {
			log.WithCtx(context.Background()).Error(err)
			return
		}
		// 进程重启后内存任务表丢失, 从 aria2 活动/等待队列重建, 恢复下载完成/失败通知
		// resync 是慢操作(逐 gid RPC + 一次全表扫描), 后台执行, 不阻塞下面的订阅循环
		go func() {
			if n, err := aria2Server.ResyncDownloadTasks(ctx); err != nil {
				log.WithCtx(ctx).Errorf("ResyncDownloadTasks 失败: %v", err)
			} else {
				log.WithCtx(ctx).Infof("ResyncDownloadTasks: 恢复 %d 个下载任务的通知追踪", n)
			}
		}()
		ticker := time.NewTicker(time.Second)
		// 死种扫描: 每 15 分钟一次, 只扫自己发出的任务, 连续 3 次死种暂停, 第 4 次且无进度删除
		deadSeedTicker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		defer deadSeedTicker.Stop()
		for {
			select {
			case <-ticker.C:
				completedVideos := aria2Server.Subscribe()
				for _, video := range completedVideos {
					t.mtx.Lock()
					if video.Failed {
						t.SendDatePublishedOrDownloadMsg(ctx, video, notifyTypeDownloadFailed)
					} else {
						t.SendDatePublishedOrDownloadMsg(ctx, video, notifyTypeDownloadComplete)
					}
					t.mtx.Unlock()
				}
			case <-deadSeedTicker.C:
				aria2Server.ScanDeadSeeds(ctx)
			case <-ctx.Done():
				return
			}
		}
	}()
}
