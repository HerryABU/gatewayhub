package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type ServerConfig struct {
	Host         string `yaml:"host"`
	Port         int    `yaml:"port"`
	ReadTimeout  int    `yaml:"read_timeout"`
	WriteTimeout int    `yaml:"write_timeout"`
	BaseDomain   string `yaml:"base_domain"` // 子域名后缀，如 localhost / myapp.local；空则禁用子域名路由
	// MaxHops 限制「target 指向网关自身」时的链式转发深度（自指与嵌套）。
	// 超过即返回 508，避免配错的自指把进程拖进请求生成器。<=0 用默认值 5。
	MaxHops int `yaml:"max_hops"`
	// ProxyPort 反向代理独立监听端口（经典反向代理 / 域名+路径站点）。
	// 与 Port（聚合端口）物理隔离：聚合控制台与路径式反代留在 Port，
	// 经典反代占用 ProxyPort，catch-all 也不会干扰管理界面。0 表示关闭。
	ProxyPort int `yaml:"proxy_port"`
	// TLSPort 反向代理 HTTPS 监听端口；0 表示不额外开启 HTTPS 监听。
	// 启用后从统一配置的 ssl_certificate / ssl_certificate_key 加载证书（SNI）。
	TLSPort int `yaml:"tls_port"`
}

type DatabaseConfig struct {
	Driver string `yaml:"driver"`
	DSN    string `yaml:"dsn"`
}

// UpdaterConfig 自动更新（从 GitHub Releases 拉取当前平台最新单文件二进制）
type UpdaterConfig struct {
	Enabled       bool   `yaml:"enabled"`        // 启动后台自动检查
	AutoCheck     bool   `yaml:"auto_check"`     // 启动时立即检查一次
	AutoUpdate    bool   `yaml:"auto_update"`    // 发现新版本时自动下载、替换并重启
	IntervalHours int    `yaml:"interval_hours"` // 检查周期（小时），默认 6
	Repo          string `yaml:"repo"`           // owner/repo，默认 HerryABU/gatewayhub
	Token         string `yaml:"token"`          // GitHub Token（可选，也可用 GITHUB_TOKEN 环境变量）
	APIBase       string `yaml:"api_base"`       // API 根地址（默认 https://api.github.com，可指向镜像）
	RequireSHA256 bool   `yaml:"require_sha256"` // 要求 Release 提供 sha256 校验值，否则拒绝安装
}

type JWTConfig struct {
	Secret       string `yaml:"secret"`
	Expires      string `yaml:"expires"`
	RememberDays int    `yaml:"remember_days"`
}

type HealthConfig struct {
	Interval         int    `yaml:"interval"`
	Timeout          int    `yaml:"timeout"`
	FailThreshold    int    `yaml:"fail_threshold"`
	RecoverThreshold int    `yaml:"recover_threshold"`
	HealthEndpoint   string `yaml:"health_endpoint"`
	SlowThreshold    int    `yaml:"slow_threshold"` // 超过该毫秒数判定为"缓慢"(橙)，默认 1000
}

type StatsConfig struct {
	RetainDays    int     `yaml:"retain_days"`
	BatchSize     int     `yaml:"batch_size"`
	BatchInterval int     `yaml:"batch_interval"`
	SampleRate    float64 `yaml:"sample_rate"`
}

type GeoConfig struct {
	Enabled        bool   `yaml:"enabled"`
	DBPath         string `yaml:"db_path"`
	OnlineFallback string `yaml:"online_fallback"`
}

type LogConfig struct {
	Level    string `yaml:"level"`
	Output   string `yaml:"output"`
	FilePath string `yaml:"file_path"`
}

// AccessLogConfig 访问日志落盘配置。
//
// 目录结构与记录格式与 NVS 一致：{dir}/requests/<YYYY-MM-DD>/<HH>.log（JSONL）。
type AccessLogConfig struct {
	Enabled         bool          `yaml:"enabled"`          // 是否落盘访问日志（含请求头）
	Dir             string        `yaml:"dir"`              // 日志根目录，按 类别/天/小时 组织
	Body            bool          `yaml:"body"`             // 是否记录请求体片段（≤64KB；multipart 只记占位）
	RedactSensitive bool          `yaml:"redact_sensitive"` // 落盘前脱敏 Cookie/Authorization/token（生产建议 true）
	Archive         ArchiveConfig `yaml:"archive"`          // 分层归档（日7z / 周月tar.gz / 年tar.xz）
}

// ArchiveConfig 日志分层归档配置（对齐 NVS 的 logarchive）。
type ArchiveConfig struct {
	Enabled  bool   `yaml:"enabled"`  // 是否启用定时分层归档
	Dir      string `yaml:"dir"`      // 归档输出目录，空则 {access_log.dir}/archive
	Interval string `yaml:"interval"` // 归档周期（Go duration），默认 24h
}

type SecurityConfig struct {
	Enabled      bool `yaml:"enabled"`
	RateLimit    int  `yaml:"rate_limit"`    // 每 IP 每秒最大请求数
	Burst        int  `yaml:"burst"`         // 突发峰值
	BanThreshold int  `yaml:"ban_threshold"` // 触发封禁的连续超限次数
	BanDuration  int  `yaml:"ban_duration"`  // 自动封禁时长（秒）
	WAFEnabled   bool `yaml:"waf_enabled"`   // SQL/XSS 拦截
	WAFBodyMax   int  `yaml:"waf_body_max"`  // WAF 请求体扫描上限（字节），超限跳过扫描（默认 512KB）
	GlobalRPS    int  `yaml:"global_rps"`    // 全局每秒最大请求数（0=不限）
	TrustProxies bool `yaml:"trust_proxies"` // 是否信任 X-Forwarded-For
	// LeakGuard 响应泄露防护：off=关闭 / log=仅记录 / block=阻断。
	// 检测被代理服务误发到公网的内部信息（错误堆栈、内网地址、密钥凭据、调试信息）。
	// 默认 log，便于先观察再收紧，不会突然打断正常业务。
	LeakGuard string `yaml:"leak_guard"`
}

type BackupConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Dir      string `yaml:"dir"`      // 备份目录
	Interval string `yaml:"interval"` // 备份间隔，如 "24h"
	Retain   int    `yaml:"retain"`   // 保留最近 N 份
}

type SetupConfig struct {
	AllowRemote bool `yaml:"allow_remote"` // 是否允许远程访问建站向导（默认仅 localhost）
}

// IsolationConfig 是「反向代理路径隔离网关」的开关与文件配置。
// 服务清单本身在独立的 isolation.yaml 里显式声明（便于审计与热更新）。
type IsolationConfig struct {
	Enabled       bool   `yaml:"enabled"`        // 是否启用路径隔离网关
	File          string `yaml:"file"`           // 服务配置表路径
	Watch         bool   `yaml:"watch"`          // 文件变更时自动热加载
	WatchInterval int    `yaml:"watch_interval"` // 轮询间隔（秒），默认 5
	AuditFile     string `yaml:"audit_file"`     // 变更审计日志（JSONL）
	TrustProxies  bool   `yaml:"trust_proxies"`  // 前面是否还有可信反代（决定客户端 IP 取值来源）
}

type Config struct {
	Server      ServerConfig    `yaml:"server"`
	Database    DatabaseConfig  `yaml:"database"`
	JWT         JWTConfig       `yaml:"jwt"`
	HealthCheck HealthConfig    `yaml:"health_check"`
	Stats       StatsConfig     `yaml:"stats"`
	Geo         GeoConfig       `yaml:"geo"`
	Log         LogConfig       `yaml:"log"`
	AccessLog   AccessLogConfig `yaml:"access_log"`
	Security    SecurityConfig  `yaml:"security"`
	Backup      BackupConfig    `yaml:"backup"`
	Setup       SetupConfig     `yaml:"setup"`
	Isolation   IsolationConfig `yaml:"isolation"`
	Updater     UpdaterConfig   `yaml:"updater"`
}

func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Host:         "0.0.0.0",
			Port:         8088,
			ProxyPort:    9080,
			ReadTimeout:  30,
			WriteTimeout: 30,
			BaseDomain:   "localhost",
			MaxHops:      5,
		},
		Database: DatabaseConfig{Driver: "sqlite", DSN: "data/gateway.db"},
		JWT: JWTConfig{
			Secret:       "gatewayhub-change-me-in-production",
			Expires:      "24h",
			RememberDays: 7,
		},
		HealthCheck: HealthConfig{
			Interval:         30,
			Timeout:          2,
			FailThreshold:    3,
			RecoverThreshold: 2,
			HealthEndpoint:   "/health",
			SlowThreshold:    1000,
		},
		Stats: StatsConfig{
			RetainDays:    180,
			BatchSize:     100,
			BatchInterval: 1,
			SampleRate:    1.0,
		},
		Geo: GeoConfig{
			Enabled: true,
			DBPath:  "data/ip2region.xdb",
		},
		Log: LogConfig{Level: "info", Output: "stdout"},
		AccessLog: AccessLogConfig{
			Enabled:         true,
			Dir:             "log",
			Body:            true,
			RedactSensitive: false,
			Archive: ArchiveConfig{
				Enabled:  true,
				Interval: "24h",
			},
		},
		Security: SecurityConfig{
			Enabled:      true,
			RateLimit:    100,
			Burst:        200,
			BanThreshold: 5,
			BanDuration:  300,
			WAFEnabled:   true,
			WAFBodyMax:   512 * 1024,
			GlobalRPS:    0,
			TrustProxies: true,
		},
		Backup: BackupConfig{
			Enabled:  true,
			Dir:      "backups",
			Interval: "24h",
			Retain:   30,
		},
		Setup: SetupConfig{AllowRemote: false},
		Updater: UpdaterConfig{
			Enabled:       true,
			AutoCheck:     true,
			AutoUpdate:    false,
			IntervalHours: 6,
			Repo:          "HerryABU/gatewayhub",
			APIBase:       "https://api.github.com",
		},
		Isolation: IsolationConfig{
			Enabled:       true,
			File:          "isolation.yaml",
			Watch:         true,
			WatchInterval: 5,
			AuditFile:     "logs/isolation-audit.log",
			TrustProxies:  false, // 网关通常直接对外：默认不信任客户端自带的转发头
		},
	}
}

func Load(path string) (*Config, error) {
	cfg := Default()
	if path == "" {
		path = "config.yaml"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil // 使用默认配置
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}

func (c *Config) JWTExpires() time.Duration {
	d, err := time.ParseDuration(c.JWT.Expires)
	if err != nil || d <= 0 {
		return 24 * time.Hour
	}
	return d
}

func (c *Config) RememberExpires() time.Duration {
	days := c.JWT.RememberDays
	if days <= 0 {
		days = 7
	}
	return time.Duration(days) * 24 * time.Hour
}

// Save 将配置写回文件
func (c *Config) Save(path string) error {
	if path == "" {
		path = "config.yaml"
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}
