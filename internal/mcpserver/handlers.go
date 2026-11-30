package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
)

// jsonToolResult 将结果序列化为紧凑 JSON 作为工具返回内容
// 只回 JSON 一份, 避免"人类可读文本+JSON"双份冗余浪费 LLM token
func jsonToolResult(v any) *mcp.CallToolResult {
	data, err := json.Marshal(v)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("序列化结果失败: %v", err))
	}
	return mcp.NewToolResultText(string(data))
}

// watchlistPage 收藏列表分页结果
type watchlistPage struct {
	Page         int             `json:"page"`
	TotalPages   int             `json:"total_pages"`
	TotalResults int             `json:"total_results"`
	Items        []WatchlistItem `json:"items"`
}

// SearchMovieHandler 搜索电影工具处理函数
func SearchMovieHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 获取电影名称参数

		movieName := request.GetString("movie_name", "")
		if movieName == "" {
			return mcp.NewToolResultError("请提供电影名称参数 movie_name"), nil
		}

		// 调用搜索服务
		results, err := service.SearchMovie(ctx, movieName)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("搜索失败: %v", err)), nil
		}

		if len(results) == 0 {
			return mcp.NewToolResultText("未找到电影: " + movieName), nil
		}

		return jsonToolResult(results), nil
	}
}

// SearchTVHandler 搜索电视剧工具处理函数
func SearchTVHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 获取电视剧名称参数
		tvName := request.GetString("tv_name", "")
		if tvName == "" {
			return mcp.NewToolResultError("请提供电视剧名称参数 tv_name"), nil
		}

		// 调用搜索服务
		results, err := service.SearchTV(ctx, tvName)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("搜索失败: %v", err)), nil
		}

		if len(results) == 0 {
			return mcp.NewToolResultText("未找到电视剧: " + tvName), nil
		}

		return jsonToolResult(results), nil
	}
}

// DownloadVideoHandler 下载视频工具处理函数（支持电影和电视剧）
func DownloadVideoHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var result *DownloadResult
		var err error

		// 检查参数优先级：video_id > video_name
		videoID := request.GetInt("video_id", 0)
		videoName := request.GetString("video_name", "")

		switch {
		case videoID > 0:
			// 通过ID下载
			//nolint:gosec // G115: MCP 工具入参 video_id 为正整数 ID, int32 安全
			result, err = service.DownloadVideoByID(ctx, int32(videoID))
		case videoName != "":
			// 通过名称下载
			result, err = service.DownloadVideoByName(ctx, videoName)
		default:
			return mcp.NewToolResultError("请提供 video_id 或 video_name 参数"), nil
		}

		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("下载失败: %v", err)), nil
		}

		if !result.Success {
			return mcp.NewToolResultError(result.Message), nil
		}

		return jsonToolResult(result), nil
	}
}

// DownloadByLinkHandler 链接下载工具处理函数（磁力链接 / .torrent 直链）
func DownloadByLinkHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		link := request.GetString("link", "")
		if link == "" {
			return mcp.NewToolResultError("请提供 link 参数"), nil
		}

		result, err := service.DownloadByMagnet(ctx, link)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("下载失败: %v", err)), nil
		}
		if !result.Success {
			return mcp.NewToolResultError(result.Message), nil
		}

		return jsonToolResult(result), nil
	}
}

// DownloadProgressHandler 获取下载进度工具处理函数
func DownloadProgressHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 获取可选的GID参数
		gid := request.GetString("gid", "")
		if gid == "" {
			return mcp.NewToolResultError("请提供 gid 参数"), nil
		}
		// 获取下载进度
		results, err := service.GetDownloadProgress(ctx, gid)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("获取下载进度失败: %v", err)), nil
		}

		if len(results) == 0 {
			return mcp.NewToolResultText(fmt.Sprintf("未找到GID为 %s 的下载任务", gid)), nil
		}

		return jsonToolResult(results), nil
	}
}

// AllDownloadProgressHandler 获取所有下载任务进度工具处理函数
func AllDownloadProgressHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 获取所有下载进度
		results, err := service.GetAllDownloadProgress(ctx)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("获取下载进度失败: %v", err)), nil
		}

		if len(results) == 0 {
			return mcp.NewToolResultText("当前没有下载任务"), nil
		}

		return jsonToolResult(results), nil
	}
}

// RemoveDownloadHandler 删除下载任务工具处理函数
func RemoveDownloadHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 获取GID参数
		gid := request.GetString("gid", "")
		if gid == "" {
			return mcp.NewToolResultError("请提供 gid 参数"), nil
		}

		// 获取是否强制删除参数
		force := request.GetBool("force", false)

		// 删除任务
		err := service.RemoveDownloadTask(ctx, gid, force)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("删除下载任务失败: %v", err)), nil
		}

		forceStr := ""
		if force {
			forceStr = "(强制)"
		}
		return mcp.NewToolResultText(fmt.Sprintf("✅ 已成功删除下载任务%s，GID: %s", forceStr, gid)), nil
	}
}

// PlayableTodayMovieTV 获取最近24小时内更新为可播放状态的电影或电视剧
func PlayableTodayMovieTV(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 调用搜索服务
		results, err := service.PlayableTodayMovieTV(ctx)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("搜索失败: %v", err)), nil
		}

		if len(results) == 0 {
			return mcp.NewToolResultText("今日无可播放的电影或电视剧，稍后再试"), nil
		}

		return jsonToolResult(results), nil
	}
}

func CheckMovieIsPlayable(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 获取GID参数
		movieName := request.GetString("movie_name", "")
		if movieName == "" {
			return mcp.NewToolResultError("请提供 movie_name 参数"), nil
		}
		// 调用搜索服务
		ok, err := service.CheckMovieIsPlayable(ctx, movieName)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("搜索失败: %v", err)), nil
		}

		if ok {
			return mcp.NewToolResultText("该电影今日可播放"), nil
		}

		return mcp.NewToolResultText("该电影今日不可播放,有可能输入的名称不正确"), nil
	}
}

// GetWatchlistHandler 获取TMDB收藏列表工具处理函数
func GetWatchlistHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// 获取类型参数
		listType := request.GetString("type", "all")
		page := request.GetInt("page", 1)
		if page <= 0 {
			page = 1
		}

		// 根据类型获取收藏列表
		allItems, totalPages, totalResults, err := fetchWatchlistByType(ctx, service, listType, page)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		if len(allItems) == 0 {
			return mcp.NewToolResultText("收藏列表为空"), nil
		}

		return jsonToolResult(watchlistPage{
			Page:         page,
			TotalPages:   totalPages,
			TotalResults: totalResults,
			Items:        allItems,
		}), nil
	}
}

// fetchWatchlistByType 根据类型获取收藏列表
func fetchWatchlistByType(ctx context.Context, service *MovieService, listType string, page int) ([]WatchlistItem, int, int, error) {
	switch listType {
	case "movie":
		items, tp, tr, err := service.GetWatchlistMovies(ctx, page)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("获取收藏电影列表失败: %w", err)
		}
		return items, tp, tr, nil
	case "tv":
		items, tp, tr, err := service.GetWatchlistTV(ctx, page)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("获取收藏电视剧列表失败: %w", err)
		}
		return items, tp, tr, nil
	default:
		return fetchAllWatchlist(ctx, service, page)
	}
}

// fetchAllWatchlist 获取所有收藏列表（电影和电视剧）
func fetchAllWatchlist(ctx context.Context, service *MovieService, page int) ([]WatchlistItem, int, int, error) {
	// 获取电影
	movies, mp, mr, err := service.GetWatchlistMovies(ctx, page)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("获取收藏电影列表失败: %w", err)
	}
	// 获取电视剧
	tvs, tp, tr, err := service.GetWatchlistTV(ctx, page)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("获取收藏电视剧列表失败: %w", err)
	}
	allItems := make([]WatchlistItem, 0, len(movies)+len(tvs))
	allItems = append(allItems, movies...)
	allItems = append(allItems, tvs...)
	return allItems, mp + tp, mr + tr, nil
}

// formatWatchlistOutput 已废弃: 输出统一为紧凑 JSON (见 jsonToolResult)

// CheckTVEpisodeIsPlayableHandler 检查电视剧某季某集是否可播放
func CheckTVEpisodeIsPlayableHandler(service *MovieService) func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		tvName := request.GetString("tv_name", "")
		if tvName == "" {
			return mcp.NewToolResultError("请提供 tv_name 参数"), nil
		}
		season := request.GetInt("season_number", 0)
		if season <= 0 {
			return mcp.NewToolResultError("请提供正确的 season_number 参数"), nil
		}
		episode := request.GetInt("episode_number", 0)
		if episode <= 0 {
			return mcp.NewToolResultError("请提供正确的 episode_number 参数"), nil
		}

		// 调用服务
		info, err := service.CheckTVEpisodeIsPlayable(ctx, tvName, season, episode)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("检查失败: %v", err)), nil
		}

		return jsonToolResult(info), nil
	}
}
