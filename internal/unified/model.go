// Package unified 实现「统一网关引擎」：
// 把 Nginx / Caddy / Traefik 三套异构语法解析为同一份傻瓜式配置（Profile），
// 并由纯 Go 运行时直接执行，无需安装 nginx / caddy / traefik 任何外部进程。
package unified

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Profile 是三种语法共同归一后的「傻瓜式配置」。
// 设计原则：所有字段都是扁平、可读、可表单编辑的；同一份 Profile 既能驱动运行时，
// 也能反向导出成 nginx.conf / Caddyfile / Traefik YAML。
type Profile struct {
	Version     string       `json:"version,omitempty"`
	Name        string       `json:"name,omitempty"`
	Description string       `json:"description,omitempty"`
	Globals     GlobalOptions `json:"globals,omitempty"`
	Sites       []Site       `json:"sites"`
	Upstreams   []Upstream   `json:"upstreams,omitempty"`
	Middlewares []Middleware `json:"middlewares,omitempty"`
}

// GlobalOptions 全局开关（对应 nginx http{} / Caddy 全局选项 / Traefik entryPoints）
type GlobalOptions struct {
	EntryPoints       []EntryPoint `json:"entrypoints,omitempty"`
	Gzip              bool         `json:"gzip,omitempty"`
	ClientMaxBodySize string       `json:"client_max_body_size,omitempty"` // 如 10m
	KeepAliveTimeout  string       `json:"keepalive_timeout,omitempty"`    // 如 75s
	AccessLog         string       `json:"access_log,omitempty"`
	ErrorLog          string       `json:"error_log,omitempty"`
	DefaultStatus     int          `json:"default_status,omitempty"`
}

// EntryPoint 监听入口（Traefik 概念，Nginx=listen，Caddy=site address）
type EntryPoint struct {
	Name    string `json:"name"`
	Address string `json:"address"` // :80 / :443 / :8088
	TLS     bool   `json:"tls,omitempty"`
}

// Site 一个站点（Nginx server{} / Caddy site block / Traefik router 组）
type Site struct {
	Name        string     `json:"name"`
	Listen      string     `json:"listen,omitempty"` // :80 / :443 / *:8088
	Hosts       []string   `json:"hosts,omitempty"`  // 空表示任意 Host（catch-all）
	TLS         *TLSConfig `json:"tls,omitempty"`
	Root        string     `json:"root,omitempty"`  // 静态站点根目录
	Index       []string   `json:"index,omitempty"` // 默认 index.html
	Rules       []Rule     `json:"rules"`
	Middlewares []string   `json:"middlewares,omitempty"` // 引用的具名中间件
	Disabled    bool       `json:"disabled,omitempty"`
}

// TLSConfig 证书配置。Auto=true 是 Caddy 风格的自动证书申请意图：
// 本引擎在单文件离线模式下不会私自申请公网证书，只会标记该需求并在报告中提示。
type TLSConfig struct {
	Enabled    bool   `json:"enabled,omitempty"`
	CertFile   string `json:"cert_file,omitempty"`
	KeyFile    string `json:"key_file,omitempty"`
	Auto       bool   `json:"auto,omitempty"`
	MinVersion string `json:"min_version,omitempty"`
}

// Rule 一条匹配规则（Nginx location{} / Caddy handle*/@matcher / Traefik router）
type Rule struct {
	Name        string            `json:"name,omitempty"`
	Match       MatchRule         `json:"match"`
	Action      string            `json:"action"` // proxy | static | redirect | respond | deny | file_server
	Upstream    string            `json:"upstream,omitempty"` // 指向 Upstreams[].Name
	Target      string            `json:"target,omitempty"`   // 直连 URL（无 upstream 时）
	Redirect    *Redirect         `json:"redirect,omitempty"`
	Status      int               `json:"status,omitempty"` // respond/deny 的 HTTP 状态码
	Body        string            `json:"body,omitempty"`   // respond 的响应体
	Root        string            `json:"root,omitempty"`   // static 根目录（留空取 Site.Root）
	Index       []string          `json:"index,omitempty"`
	TryFiles    []string          `json:"try_files,omitempty"`
	Rewrite     *PathRewrite      `json:"rewrite,omitempty"`
	Headers     *HeaderOps        `json:"headers,omitempty"`
	Middlewares []string          `json:"middlewares,omitempty"`
	Timeout     string            `json:"timeout,omitempty"` // 5s
	TLSSkipVerify bool           `json:"tls_skip_verify,omitempty"`
	WebSocket   bool              `json:"websocket,omitempty"`
	Priority    int               `json:"priority,omitempty"` // 数字越大越优先；0 按类型/长度自动排序
	Comment     string            `json:"comment,omitempty"`
}

// MatchRule 匹配条件（全部条件 AND 关系）
type MatchRule struct {
	Type     string            `json:"type,omitempty"` // prefix | exact | regex | all
	Path     string            `json:"path,omitempty"` // /api、/、~ ^/v[0-9]+
	Hosts    []string          `json:"hosts,omitempty"`
	Methods  []string          `json:"methods,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Query    map[string]string `json:"query,omitempty"`
	ClientIPs []string         `json:"client_ips,omitempty"`
}

// Redirect 重定向配置
type Redirect struct {
	URL    string `json:"url"`              // 目标 URL 或正则替换串
	Code   int    `json:"code,omitempty"`   // 301/302/307/308，默认 302
	Regex  bool   `json:"regex,omitempty"`  // URL 为正则替换模板（$1 / ${1}）
	KeepPath bool `json:"keep_path,omitempty"` // 保留原请求路径（Caddy redir 语义）
}

// PathRewrite 路径改写
type PathRewrite struct {
	StripPrefix string `json:"strip_prefix,omitempty"` // 剥离前缀，如 /api
	Prefix      string `json:"prefix,omitempty"`       // 追加前缀
	Pattern     string `json:"pattern,omitempty"`      // 正则替换（Nginx rewrite / Caddy rewrite）
	Replace     string `json:"replace,omitempty"`
	Last        bool   `json:"last,omitempty"`         // rewrite ... last 而非 break
}

// HeaderOps 请求/响应头增删改
type HeaderOps struct {
	Request        map[string]string `json:"request,omitempty"`
	Response       map[string]string `json:"response,omitempty"`
	RequestRemove  []string          `json:"request_remove,omitempty"`
	ResponseRemove []string          `json:"response_remove,omitempty"`
}

// Upstream 后端服务组（Nginx upstream{} / Caddy reverse_proxy 多后端 / Traefik service）
type Upstream struct {
	Name        string           `json:"name"`
	Strategy    string           `json:"strategy,omitempty"` // round_robin | weighted | least_conn | ip_hash
	Servers     []UpstreamServer `json:"servers"`
	KeepAlive   int              `json:"keepalive,omitempty"`
	HealthCheck *HealthCheck     `json:"health_check,omitempty"`
	TLS         *TLSConfig       `json:"tls,omitempty"`
	Timeout     string           `json:"timeout,omitempty"`
	PassHost    string           `json:"pass_host,omitempty"` // origin | upstream | rewrite:<host>
}

// UpstreamServer 单个后端节点
type UpstreamServer struct {
	URL         string `json:"url"`
	Weight      int    `json:"weight,omitempty"` // 默认 1
	Backup      bool   `json:"backup,omitempty"`
	Down        bool   `json:"down,omitempty"`
	MaxFails    int    `json:"max_fails,omitempty"`    // 默认 1
	FailTimeout string `json:"fail_timeout,omitempty"` // 默认 10s
}

// HealthCheck 被动 + 主动健康检查
type HealthCheck struct {
	Path               string `json:"path,omitempty"`
	Method             string `json:"method,omitempty"`
	Interval           string `json:"interval,omitempty"`            // 10s
	Timeout            string `json:"timeout,omitempty"`             // 2s
	HealthyStatus      int    `json:"healthy_status,omitempty"`      // 默认 200..399
	UnhealthyThreshold int    `json:"unhealthy_threshold,omitempty"` // 默认 1
	HealthyThreshold   int    `json:"healthy_threshold,omitempty"`   // 默认 1
}

// Middleware 具名中间件（Nginx limit_req/auth_basic/allow/deny / Caddy 指令 / Traefik middlewares）
type Middleware struct {
	Name             string            `json:"name"`
	Type             string            `json:"type"` // basic_auth | rate_limit | ip_allow | ip_deny | cors | headers | body_limit | gzip
	Users            map[string]string `json:"users,omitempty"` // basic_auth: 用户名 -> 明文或 htpasswd 哈希
	Realm            string            `json:"realm,omitempty"`
	Rate             string            `json:"rate,omitempty"` // 如 10r/s、100r/m
	Burst            int               `json:"burst,omitempty"`
	Key              string            `json:"key,omitempty"` // rate_limit 维度：ip（默认）/ host / path
	CIDRs            []string          `json:"cidrs,omitempty"`
	AllowOrigins     []string          `json:"allow_origins,omitempty"`
	AllowMethods     []string          `json:"allow_methods,omitempty"`
	AllowHeaders     []string          `json:"allow_headers,omitempty"`
	AllowCredentials bool              `json:"allow_credentials,omitempty"`
	Headers          *HeaderOps        `json:"headers,omitempty"`
	MaxBody          string            `json:"max_body,omitempty"`
	Level            int               `json:"level,omitempty"`
	Disabled         bool              `json:"disabled,omitempty"`
}

// ParseReport 语法翻译报告：让用户明确知道哪些指令被翻译、哪些被忽略
type ParseReport struct {
	Format      string   `json:"format"`               // 用户指定或 auto
	Detected    string   `json:"detected"`             // 自动识别结果
	Sites       int      `json:"sites"`
	Rules       int      `json:"rules"`
	Upstreams   int      `json:"upstreams"`
	Middlewares int      `json:"middlewares"`
	Supported   []string `json:"supported,omitempty"`
	Unsupported []string `json:"unsupported,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// ParseResult 解析结果
type ParseResult struct {
	Profile Profile     `json:"profile"`
	Report  ParseReport `json:"report"`
	Simple  string      `json:"simple"` // 傻瓜式人类可读摘要
}

// 常用动作常量
const (
	ActionProxy    = "proxy"
	ActionStatic   = "static"
	ActionRedirect = "redirect"
	ActionRespond  = "respond"
	ActionDeny     = "deny"
)

// Normalize 补齐默认值，保证运行时与导出器看到的是规范化的配置。
func (p *Profile) Normalize() {
	if p.Version == "" {
		p.Version = "1"
	}
	if p.Globals.DefaultStatus == 0 {
		p.Globals.DefaultStatus = 404
	}
	if p.Globals.ClientMaxBodySize == "" {
		p.Globals.ClientMaxBodySize = "10m"
	}
	for i := range p.Upstreams {
		u := &p.Upstreams[i]
		if u.Strategy == "" {
			u.Strategy = "round_robin"
		}
		if u.Timeout == "" {
			u.Timeout = "10s"
		}
		for j := range u.Servers {
			s := &u.Servers[j]
			if s.Weight <= 0 {
				s.Weight = 1
			}
			if s.MaxFails <= 0 {
				s.MaxFails = 1
			}
			if s.FailTimeout == "" {
				s.FailTimeout = "10s"
			}
		}
		if hc := u.HealthCheck; hc != nil {
			if hc.Interval == "" {
				hc.Interval = "10s"
			}
			if hc.Timeout == "" {
				hc.Timeout = "2s"
			}
			if hc.Method == "" {
				hc.Method = "GET"
			}
			if hc.UnhealthyThreshold <= 0 {
				hc.UnhealthyThreshold = 1
			}
			if hc.HealthyThreshold <= 0 {
				hc.HealthyThreshold = 1
			}
			if hc.HealthyStatus <= 0 {
				hc.HealthyStatus = 200
			}
		}
	}
	for i := range p.Sites {
		s := &p.Sites[i]
		if len(s.Index) == 0 {
			s.Index = []string{"index.html"}
		}
		for j := range s.Rules {
			r := &s.Rules[j]
			if r.Action == "" {
				r.Action = ActionProxy
			}
			if r.Match.Type == "" {
				r.Match.Type = "prefix"
			}
			if r.Match.Path == "" && r.Match.Type != "all" {
				r.Match.Path = "/"
			}
			if r.Status == 0 && (r.Action == ActionRedirect || r.Action == ActionRespond || r.Action == ActionDeny) {
				switch r.Action {
				case ActionRedirect:
					r.Status = 302
				case ActionDeny:
					r.Status = 403
				default:
					r.Status = 200
				}
			}
			if r.Redirect != nil && r.Redirect.Code == 0 {
				r.Redirect.Code = 302
			}
			if r.Timeout == "" {
				r.Timeout = "10s"
			}
		}
		// 规则排序：显式优先级 > exact > prefix(长的优先) > regex > all
		sort.SliceStable(s.Rules, func(a, b int) bool {
			return ruleWeight(s.Rules[a]) > ruleWeight(s.Rules[b])
		})
	}
	for i := range p.Middlewares {
		m := &p.Middlewares[i]
		if m.Key == "" {
			m.Key = "ip"
		}
		if m.Burst <= 0 {
			m.Burst = 5
		}
		if m.Realm == "" {
			m.Realm = "Restricted"
		}
		if len(m.AllowMethods) == 0 {
			m.AllowMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"}
		}
		if m.AllowHeaders == nil {
			m.AllowHeaders = []string{"*"}
		}
	}
}

func ruleWeight(r Rule) int {
	if r.Priority != 0 {
		return 10000 + r.Priority
	}
	switch r.Match.Type {
	case "exact":
		return 9000
	case "prefix":
		return 8000 + len(r.Match.Path)
	case "regex":
		return 5000
	default:
		return 1000
	}
}

// Validate 校验引用完整性，返回人类可读错误列表
func (p *Profile) Validate() []string {
	var errs []string
	upstreams := map[string]bool{}
	for _, u := range p.Upstreams {
		if u.Name == "" {
			errs = append(errs, "存在未命名的上游服务组")
			continue
		}
		upstreams[u.Name] = true
		if len(u.Servers) == 0 {
			errs = append(errs, fmt.Sprintf("上游 %s 没有后端节点", u.Name))
		}
		for _, s := range u.Servers {
			if _, err := url.Parse(s.URL); err != nil || !strings.Contains(s.URL, "://") {
				errs = append(errs, fmt.Sprintf("上游 %s 的后端地址 %q 需要完整 URL（如 http://127.0.0.1:8080）", u.Name, s.URL))
			}
		}
	}
	mws := map[string]bool{}
	for _, m := range p.Middlewares {
		mws[m.Name] = true
		if m.Type == "rate_limit" {
			if _, err := ParseRate(m.Rate); err != nil {
				errs = append(errs, fmt.Sprintf("中间件 %s 的限流速率 %q 无效：%v", m.Name, m.Rate, err))
			}
		}
		if m.Type == "body_limit" {
			if _, err := ParseSize(m.MaxBody); err != nil {
				errs = append(errs, fmt.Sprintf("中间件 %s 的 body 上限 %q 无效：%v", m.Name, m.MaxBody, err))
			}
		}
	}
	if len(p.Sites) == 0 {
		errs = append(errs, "没有配置任何站点")
	}
	for _, s := range p.Sites {
		for _, name := range s.Middlewares {
			if !mws[name] {
				errs = append(errs, fmt.Sprintf("站点 %s 引用了不存在的中间件 %s", s.Name, name))
			}
		}
		for _, r := range s.Rules {
			for _, name := range r.Middlewares {
				if !mws[name] {
					errs = append(errs, fmt.Sprintf("站点 %s 规则 %s 引用了不存在的中间件 %s", s.Name, r.Match.Path, name))
				}
			}
			if r.Action == ActionProxy {
				target := firstNonEmpty(r.Upstream, r.Target)
				if target == "" {
					errs = append(errs, fmt.Sprintf("站点 %s 规则 %s 未指定 upstream 或 target", s.Name, r.Match.Path))
					continue
				}
				if !upstreams[target] {
					if _, err := url.Parse(target); err != nil || !strings.Contains(target, "://") {
						errs = append(errs, fmt.Sprintf("站点 %s 规则 %s 的上游 %q 既不是已定义上游，也不是完整 URL", s.Name, r.Match.Path, target))
					}
				}
			}
			if r.Action == ActionRedirect && (r.Redirect == nil || r.Redirect.URL == "") {
				errs = append(errs, fmt.Sprintf("站点 %s 规则 %s 缺少重定向地址", s.Name, r.Match.Path))
			}
		}
	}
	return errs
}

// SimpleSummary 生成「傻瓜式」可读摘要，前端解析后第一时间展示用户看得懂的结论。
func (p *Profile) SimpleSummary() string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("站点 %d 个 · 上游 %d 组 · 规则 %d 条 · 中间件 %d 个\n",
		len(p.Sites), len(p.Upstreams), countRules(p), len(p.Middlewares)))
	for _, s := range p.Sites {
		hosts := strings.Join(s.Hosts, ", ")
		if hosts == "" {
			hosts = "任意域名"
		}
		b.WriteString(fmt.Sprintf("\n【%s】监听 %s · 域名 %s\n", firstNonEmpty(s.Name, "未命名站点"), firstNonEmpty(s.Listen, "继承网关端口"), hosts))
		if s.TLS != nil && (s.TLS.Enabled || s.TLS.Auto) {
			b.WriteString("  HTTPS：")
			if s.TLS.CertFile != "" {
				b.WriteString(s.TLS.CertFile)
			} else if s.TLS.Auto {
				b.WriteString("自动证书（需外部 ACME 或反向代理终止 TLS）")
			} else {
				b.WriteString("已启用")
			}
			b.WriteString("\n")
		}
		for _, r := range s.Rules {
			b.WriteString("  " + describeRule(r) + "\n")
		}
	}
	for _, u := range p.Upstreams {
		addrs := make([]string, 0, len(u.Servers))
		for _, s := range u.Servers {
			addrs = append(addrs, s.URL)
		}
		b.WriteString(fmt.Sprintf("上游 %s（%s）：%s\n", u.Name, u.Strategy, strings.Join(addrs, ", ")))
	}
	return strings.TrimSpace(b.String())
}

func countRules(p *Profile) int {
	n := 0
	for _, s := range p.Sites {
		n += len(s.Rules)
	}
	return n
}

func describeRule(r Rule) string {
	cond := r.Match.Path
	if r.Match.Type == "regex" {
		cond = "正则 " + cond
	} else if r.Match.Type == "exact" {
		cond = "精确 " + cond
	}
	if len(r.Match.Methods) > 0 {
		cond += " [" + strings.Join(r.Match.Methods, "/") + "]"
	}
	switch r.Action {
	case ActionProxy:
		return fmt.Sprintf("%s → 转发 %s", cond, firstNonEmpty(r.Upstream, r.Target))
	case ActionStatic:
		return fmt.Sprintf("%s → 静态目录 %s", cond, firstNonEmpty(r.Root, "(站点根目录)"))
	case ActionRedirect:
		url := ""
		if r.Redirect != nil {
			url = r.Redirect.URL
		}
		return fmt.Sprintf("%s → %d 跳转 %s", cond, r.Status, url)
	case ActionDeny:
		return fmt.Sprintf("%s → %d 拒绝", cond, r.Status)
	case ActionRespond:
		return fmt.Sprintf("%s → %d 直接响应", cond, r.Status)
	default:
		return cond + " → " + r.Action
	}
}

// ParseSize 解析 nginx/Caddy 风格大小：10m / 512k / 1g / 1024
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, fmt.Errorf("empty size")
	}
	s = strings.TrimSuffix(s, "ib")
	s = strings.TrimSuffix(s, "b")
	mult := int64(1)
	switch s[len(s)-1] {
	case 'k':
		mult = 1024
		s = s[:len(s)-1]
	case 'm':
		mult = 1024 * 1024
		s = s[:len(s)-1]
	case 'g':
		mult = 1024 * 1024 * 1024
		s = s[:len(s)-1]
	}
	s = strings.TrimSpace(s)
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return n * mult, nil
}

// ParseDuration 解析 nginx/Caddy/Traefik 风格时长：5s / 1m / 200ms / 10（秒）
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if n, err := strconv.Atoi(s); err == nil {
		return time.Duration(n) * time.Second, nil
	}
	// nginx 支持 1m30s
	if strings.Contains(s, "m") && strings.Contains(s, "s") && !strings.HasSuffix(s, "ms") {
		parts := strings.SplitN(s, "m", 2)
		mins, e1 := strconv.Atoi(parts[0])
		secs, e2 := strconv.Atoi(strings.TrimSuffix(parts[1], "s"))
		if e1 == nil && e2 == nil {
			return time.Duration(mins)*time.Minute + time.Duration(secs)*time.Second, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	return d, nil
}

// ParseRate 解析 10r/s / 100r/m / 5/1s（Traefik）为每秒速率
func ParseRate(s string) (float64, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "rate=")
	s = strings.ReplaceAll(s, "r/s", "/s")
	s = strings.ReplaceAll(s, "r/m", "/m")
	s = strings.ReplaceAll(s, "req/s", "/s")
	s = strings.ReplaceAll(s, "req/m", "/m")
	s = strings.ReplaceAll(s, "requests/s", "/s")
	s = strings.ReplaceAll(s, "requests/m", "/m")
	parts := strings.SplitN(s, "/", 2)
	n, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid rate %q", s)
	}
	if len(parts) == 1 {
		return n, nil
	}
	switch strings.TrimSpace(parts[1]) {
	case "s":
		return n, nil
	case "m":
		return n / 60, nil
	case "h":
		return n / 3600, nil
	default:
		return 0, fmt.Errorf("unknown rate unit %q", parts[1])
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
