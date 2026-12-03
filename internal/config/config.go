package config

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"

	"movieSpider/internal/types"

	"github.com/fsnotify/fsnotify"
	"github.com/go-playground/validator/v10"
	"github.com/natefinch/lumberjack"
	"github.com/spf13/viper"
	"github.com/youcd/toolkit/log"
	"gopkg.in/yaml.v3"
)

type downloader struct {
	Scheduling string `json:"Scheduling" yaml:"Scheduling" validate:"cron"`
	Aria2Label string `json:"Aria2Label" yaml:"Aria2Label" validate:"required"`
}

type global struct {
	LogLevel  string `json:"LogLevel" yaml:"LogLevel" validate:"required,oneof=debug info warn error panic fatal"`
	LogFile   string `json:"LogFile" yaml:"LogFile" validate:"omitempty"`
	Report    bool   `json:"Report" yaml:"Report" validate:"required"`
	DHTThread int    `json:"DHTThread" yaml:"DHTThread"`
	Timeout   int    `json:"Timeout" yaml:"Timeout" validate:"required"`
	ProxyURL  string `json:"ProxyUrl" yaml:"ProxyUrl" validate:"omitempty,url"`
}

type aria2 struct {
	URL   string `json:"URL" yaml:"Url" validate:"required,http_url"`
	Token string `json:"Token" yaml:"Token" validate:"required"`
	Label string `json:"Label" yaml:"Label" validate:"required"`
}

type llm struct {
	ApiKey  string `json:"ApiKey,omitempty" yaml:"ApiKey" validate:"required"`
	BaseURL string `json:"BaseURL,omitempty" yaml:"BaseUrl" validate:"required,http_url"`
	Model   string `json:"Model,omitempty" yaml:"Model" validate:"required"`
}

type tg struct {
	BotToken string `json:"BotToken" yaml:"BotToken" validate:"required"`
	TgIDs    []int  `json:"TgIDs" yaml:"TgIDs" validate:"required"`
}

type mysql struct {
	Host     string `json:"Host" yaml:"Host" validate:"required"`
	Port     int    `json:"Port" yaml:"Port" validate:"gte=0,lte=65535"`
	Database string `json:"Database" yaml:"Database" validate:"required"`
	User     string `json:"User" yaml:"User" validate:"required"`
	Password string `json:"Password" yaml:"Password" validate:"required"`
}

type BaseRT struct {
	types.BaseFeed `mapstructure:",squash" yaml:",inline"`
	ResourceType   types.VideoType `json:"ResourceType" yaml:"ResourceType" validate:"required,oneof=movie tv"`
}

type config struct {
	MySQL        *mysql   `json:"MySQL" yaml:"MySQL" validate:"required"`
	ExcludeWords []string `json:"ExcludeWords" yaml:"ExcludeWords" validate:"required"`
	Feed         struct {
		EZTV         *types.BaseFeed `json:"EZTV" yaml:"EZTV" validate:"required"`
		TORLOCK      []*BaseRT       `json:"TORLOCK" yaml:"TORLOCK" validate:"required"`
		Tgx          []*BaseRT       `json:"Tgx" yaml:"Tgx" validate:"required"`
		ThePirateBay *types.BaseFeed `json:"ThePirateBay" yaml:"ThePirateBay" validate:"required"`
		Knaben       *types.BaseFeed `json:"Knaben" yaml:"Knaben" validate:"required"`
		TheRarbg     []*BaseRT       `json:"TheRarbg" yaml:"TheRarbg" validate:"required"`
		Uindex       []*BaseRT       `json:"Uindex" yaml:"Uindex" validate:"required"`
		Yts          *types.BaseFeed `json:"Yts" yaml:"Yts" validate:"required"`
	} `json:"Feed" yaml:"Feed" validate:"required"`
	Global     *global     `json:"Global" yaml:"Global" validate:"required"`
	Downloader *downloader `json:"Downloader" yaml:"Downloader" validate:"required"`
	Aria2cList []aria2     `json:"Aria2cList" yaml:"Aria2cList" validate:"required"`
	TG         *tg         `json:"TG" yaml:"TG" validate:"omitempty"`
	LLM        *llm        `json:"LLM" yaml:"LLM" validate:"required"`
	MCP        *struct {
		HostPort string `json:"hostPort" yaml:"hostPort"`
		ApiKey   string `json:"apiKey" yaml:"apiKey"`
	} `json:"mcp" yaml:"mcp"`
	TMDB struct {
		BearerToken string `json:"bearerToken" yaml:"bearerToken"`
		AccountID   int    `json:"accountID" yaml:"accountID"`
	} `json:"tmdb" yaml:"tmdb"`
}

var (
	// configPtr 原子指针，保证配置热更新时其他 goroutine 的读取是安全的
	configPtr atomic.Pointer[config]
	v         = viper.New()
	// validate 单例，避免重复创建
	validate = validator.New()
)

// Config 返回当前配置（线程安全）
// 在 InitConfig 之前调用会 panic, 避免深层解引用 nil 难以排查
//
//nolint:revive // unexported-return: config 结构体刻意保持私有, 只暴露 Config() 访问器
func Config() *config {
	cfg := configPtr.Load()
	if cfg == nil {
		panic("config 未初始化, 请先调用 InitConfig")
	}
	return cfg
}

func InitConfig(configFile string) {
	v.SetConfigType("yaml")
	v.SetConfigFile(configFile)

	fmt.Printf("config file is %s.\n", configFile)
	err := v.ReadInConfig()
	if err != nil {
		fmt.Printf("配置文件错误: %v\n", err)
		os.Exit(1)
	}

	cfg := new(config)
	// 直接用 yaml 库解析文件, 避免 viper 缓存合并导致已删除的 key 残留旧值
	data, err := os.ReadFile(configFile)
	if err != nil {
		fmt.Printf("配置文件错误: %v\n", err)
		os.Exit(1)
	}
	err = yaml.Unmarshal(data, cfg)
	if err != nil {
		fmt.Printf("读取配置错误: %v\n", err)
		os.Exit(1)
	}

	v.WatchConfig()
	v.OnConfigChange(handleConfigChange)

	initLogger(cfg)

	err = ValidateConfig(cfg)
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	configPtr.Store(cfg)
}

// handleConfigChange 处理配置文件变更
func handleConfigChange(e fsnotify.Event) {
	log.WithCtx(context.Background()).Infof("Config file changed: %s\n", e.Name)
	c := new(config)
	// 重新读取文件并用 yaml 库解析, 避免 viper 缓存合并导致已删除的 key 残留旧值
	data, err := os.ReadFile(e.Name)
	if err != nil {
		log.WithCtx(context.Background()).Errorf("读取配置文件失败: %s", err)
		return
	}
	err = yaml.Unmarshal(data, c)
	if err != nil {
		log.WithCtx(context.Background()).Errorf("Unmarshal yaml failed: %s", err)
		return
	}

	err = ValidateConfig(c)
	if err != nil {
		log.WithCtx(context.Background()).Errorf("配置验证失败: %s", err)
		return
	}

	initLogger(c)
	configPtr.Store(c)
	log.WithCtx(context.Background()).Debug("日志级别： ", c.Global.LogLevel)
}

// initLogger 初始化日志配置
func initLogger(cfg *config) {
	logConfig := &log.Config{
		Stdout: true,
	}
	if cfg.Global.LogFile != "" {
		logConfig.LumberjackCfg = &lumberjack.Logger{
			Filename: cfg.Global.LogFile,
		}
	}
	log.Init(logConfig)
	log.SetLogLevel(cfg.Global.LogLevel)
}

// ValidateConfig 验证配置
func ValidateConfig(s any) error {
	err := validate.Struct(s)
	if err != nil {
		//nolint:errorlint // 哨兵类型判断: InvalidValidationError 是 validator 内部错误, 需单独识别
		if _, ok := err.(*validator.InvalidValidationError); ok {
			//nolint:wrapcheck // 同上, validator 自身错误而非被包装错误, 原样返回
			return err
		}
		//nolint:errorlint,forcetypeassert // validate.Struct 失败时必返回 ValidationErrors, 断言安全
		for _, err := range err.(validator.ValidationErrors) {
			//nolint:err113 // 动态消息含字段/条件/当前值, 是配置诊断信息
			return fmt.Errorf("配置项: %s 条件: %s %v 当前值: %#v", err.StructField(), err.Tag(), err.Param(), err.Value())
		}
	}
	return nil
}

// ValidateFc 是 ValidateConfig 的别名，保持向后兼容。
//
// Deprecated: 使用 ValidateConfig 代替
func ValidateFc(s any) error {
	return ValidateConfig(s)
}
