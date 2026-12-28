// Package projects 实现宝塔面板式「傻瓜式项目配置」：
// 每个项目独立管理，前置选择「路径式反向代理」或「经典反向代理」。
package projects

// 代理模式常量
const (
	ModePath    = "path"    // 路径式：/{prefix}/... → 后端，保留 GatewayHub 全部响应改写与自动探测
	ModeClassic = "classic" // 经典式：域名 + 路径 → 上游，Nginx/Caddy/Traefik 经典语义
)

// Backend 单个后端节点
type Backend struct {
	URL    string `json:"url"`
	Weight int    `json:"weight,omitempty"`
	Backup bool   `json:"backup,omitempty"`
}

// TLS 项目级证书配置
type TLS struct {
	Enabled  bool   `json:"enabled,omitempty"`
	CertFile string `json:"cert_file,omitempty"`
	KeyFile  string `json:"key_file,omitempty"`
	Auto     bool   `json:"auto,omitempty"`
}

// Options 傻瓜式高级选项（全部表单可编辑，零语法输入）
type Options struct {
	Timeout         int               `json:"timeout,omitempty"`           // 秒，默认 10
	TLSSkipVerify   bool              `json:"tls_skip_verify,omitempty"`   // 后端自签证书
	WebSocket       bool              `json:"websocket,omitempty"`         // 流式/WebSocket
	Gzip            bool              `json:"gzip,omitempty"`              // 响应压缩
	ForceHTTPS      bool              `json:"force_https,omitempty"`       // 经典模式 HTTP 跳转 HTTPS
	RateLimit       string            `json:"rate_limit,omitempty"`        // 如 10r/s
	RateBurst       int               `json:"rate_burst,omitempty"`        // 默认 5
	BasicAuthUsers  string            `json:"basic_auth_users,omitempty"`  // 每行 user:password
	IPAllow         string            `json:"ip_allow,omitempty"`          // 逗号分隔 CIDR
	IPDeny          string            `json:"ip_deny,omitempty"`           // 逗号分隔 CIDR
	RequestHeaders  map[string]string `json:"request_headers,omitempty"`   // 转发请求头
	ResponseHeaders map[string]string `json:"response_headers,omitempty"`  // 响应头
	StripPrefix     string            `json:"strip_prefix,omitempty"`      // 剥离路径前缀
	AddPrefix       string            `json:"add_prefix,omitempty"`        // 追加路径前缀
	HealthCheckPath string            `json:"health_check_path,omitempty"` // 健康检查路径
	BackendPath     string            `json:"backend_path,omitempty"`      // 目标路径
	// 路径式专用（映射到 models.Route）；nil 表示默认开启自动探测
	AutoConfig  *bool  `json:"auto_config,omitempty"`
	Passthrough bool   `json:"passthrough,omitempty"`
	CookieHat   string `json:"cookie_hat,omitempty"`
}
