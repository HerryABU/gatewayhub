package unified

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"gatewayhub/internal/models"
)

// Engine 统一网关运行时引擎。
// 既是独立 http.Handler，也可挂到 GatewayHub 主请求链最外层；
// Web 控制台常驻运行，CLI / CUI / TUI 改配置写库后由本引擎自动热加载。
type Engine struct {
	mu      sync.RWMutex
	db      *gorm.DB
	profile Profile
	compiled *compiledProfile
	enabled bool
	rev     string // 当前生效配置指纹（updated_at 字符串）
	stats      RuntimeStats
	stop       chan struct{}
	client     *http.Client
	transports sync.Map // transportKey -> *http.Transport（按超时/TLS 复用连接池）
}

// RuntimeStats 运行时指标
type RuntimeStats struct {
	Requests   atomic.Int64
	Errors     atomic.Int64
	Reloads    atomic.Int64
	LastReload atomic.Int64 // unix seconds
}

// ServerState 单个后端节点的运行态
type ServerState struct {
	URL        string
	Weight     int
	Backup     bool
	Down       bool
	FailCount  int
	Unhealthy  bool
	Until      time.Time
	Active     atomic.Int64
	Hits       atomic.Int64
}

type compiledUpstream struct {
	spec    Upstream
	servers []*ServerState
	rr      atomic.Uint64
	weighted []*ServerState
	activeHc bool
}

type compiledSite struct {
	spec  Site
	hosts []string
	hasHosts bool
}

type compiledProfile struct {
	profile       Profile
	sites         []compiledSite
	upstreams     map[string]*compiledUpstream
	middlewares   map[string]Middleware
	rateLimiters  map[string]*tokenBucket
	certificates  []tls.Certificate
}

// Status 对外展示的运行时状态
type Status struct {
	Enabled    bool                     `json:"enabled"`
	Profile    string                   `json:"profile"`
	Revision   string                   `json:"revision"`
	Requests   int64                    `json:"requests"`
	Errors     int64                    `json:"errors"`
	Reloads    int64                    `json:"reloads"`
	LastReload int64                    `json:"last_reload"`
	Upstreams  []UpstreamRuntimeStatus  `json:"upstreams"`
}

type UpstreamRuntimeStatus struct {
	Name    string               `json:"name"`
	Strategy string              `json:"strategy"`
	Servers []ServerRuntimeStatus `json:"servers"`
}

type ServerRuntimeStatus struct {
	URL       string `json:"url"`
	Weight    int    `json:"weight"`
	Backup    bool   `json:"backup"`
	Down      bool   `json:"down"`
	Unhealthy bool   `json:"unhealthy"`
	Hits      int64  `json:"hits"`
	Active    int64  `json:"active"`
}

// NewEngine 创建引擎；db 可为 nil（纯离线解析/测试场景）
func NewEngine(db *gorm.DB) *Engine {
	e := &Engine{
		db:     db,
		stop:   make(chan struct{}),
		client: &http.Client{},
	}
	e.reloadLocked(Profile{}, "")
	if db != nil {
		_ = e.ReloadFromDB()
		go e.watchLoop()
		go e.healthLoop()
	}
	return e
}

// Enabled 是否已启用统一配置
func (e *Engine) Enabled() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.enabled
}

// Profile 返回当前生效的傻瓜式配置
func (e *Engine) Profile() Profile {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.profile
}

// Status 返回运行时状态
func (e *Engine) Status() Status {
	e.mu.RLock()
	defer e.mu.RUnlock()
	s := Status{
		Enabled:    e.enabled,
		Profile:    e.profile.Name,
		Revision:   e.rev,
		Requests:   e.stats.Requests.Load(),
		Errors:     e.stats.Errors.Load(),
		Reloads:    e.stats.Reloads.Load(),
		LastReload: e.stats.LastReload.Load(),
	}
	if e.compiled != nil {
		names := make([]string, 0, len(e.compiled.upstreams))
		for k := range e.compiled.upstreams {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			u := e.compiled.upstreams[name]
			us := UpstreamRuntimeStatus{Name: name, Strategy: u.spec.Strategy}
			for _, srv := range u.servers {
				us.Servers = append(us.Servers, ServerRuntimeStatus{
					URL: srv.URL, Weight: srv.Weight, Backup: srv.Backup,
					Down: srv.Down, Unhealthy: srv.Unhealthy,
					Hits: srv.Hits.Load(), Active: srv.Active.Load(),
				})
			}
			s.Upstreams = append(s.Upstreams, us)
		}
	}
	return s
}

// Apply 校验并热加载一份新配置。
// persist=true 时写入数据库（Web 常驻进程与 CLI/CUI/TUI 共用同一份配置）。
func (e *Engine) Apply(p Profile, sourceFormat, source string, persist bool) (string, error) {
	p.Normalize()
	if errs := p.Validate(); len(errs) > 0 {
		return "", fmt.Errorf("配置校验失败：%s", strings.Join(errs, "; "))
	}
	if persist && e.db == nil {
		return "", fmt.Errorf("未连接数据库，无法持久化配置")
	}
	if persist {
		cfgJSON, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return "", err
		}
		// 先关掉旧启用记录，再写入新记录（单条 active 语义）
		err = e.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&models.UnifiedProfile{}).Where("enabled = ?", true).
				Update("enabled", false).Error; err != nil {
				return err
			}
			rec := models.UnifiedProfile{
				Name: p.Name, SourceFormat: sourceFormat, Source: source,
				Config: string(cfgJSON), Enabled: true,
			}
			return tx.Create(&rec).Error
		})
		if err != nil {
			return "", err
		}
	}
	e.mu.Lock()
	e.reloadLocked(p, fmt.Sprintf("apply-%d", time.Now().UnixNano()))
	e.mu.Unlock()
	log.Printf("[unified] 已启用统一配置：%d 站点 / %d 上游 / %d 规则",
		len(p.Sites), len(p.Upstreams), countRules(&p))
	return p.SimpleSummary(), nil
}

// Deactivate 停用统一配置，回落到 GatewayHub 原生路由
func (e *Engine) Deactivate() error {
	if e.db != nil {
		if err := e.db.Model(&models.UnifiedProfile{}).Where("enabled = ?", true).
			Update("enabled", false).Error; err != nil {
			return err
		}
	}
	e.mu.Lock()
	e.reloadLocked(Profile{}, "")
	e.mu.Unlock()
	log.Printf("[unified] 已停用统一配置，回落到原生路由")
	return nil
}

// ReloadFromDB 从数据库读取当前启用的配置；若无启用记录则关闭引擎
func (e *Engine) ReloadFromDB() error {
	if e.db == nil {
		return nil
	}
	var rec models.UnifiedProfile
	err := e.db.Where("enabled = ?", true).Order("updated_at desc, id desc").First(&rec).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			e.mu.Lock()
			if e.enabled {
				e.reloadLocked(Profile{}, "")
			}
			e.mu.Unlock()
			return nil
		}
		return err
	}
	rev := fmt.Sprintf("%d-%d", rec.ID, rec.UpdatedAt.UnixNano())
	e.mu.RLock()
	same := e.enabled && e.rev == rev
	e.mu.RUnlock()
	if same {
		return nil
	}
	var p Profile
	if err := json.Unmarshal([]byte(rec.Config), &p); err != nil {
		return fmt.Errorf("解析已保存配置失败: %w", err)
	}
	e.mu.Lock()
	e.reloadLocked(p, rev)
	e.mu.Unlock()
	log.Printf("[unified] 热加载配置 %q（%d 站点）", rec.Name, len(p.Sites))
	return nil
}

// watchLoop 定时检查数据库配置版本，使 CLI/CUI/TUI 的修改能在常驻 Web 进程中自动生效
func (e *Engine) watchLoop() {
	tk := time.NewTicker(2 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-tk.C:
			if err := e.ReloadFromDB(); err != nil {
				log.Printf("[unified] 热加载失败（继续使用原配置）: %v", err)
			}
		}
	}
}

// healthLoop 主动健康探测（仅对配置了 health_check.path 的上游）
func (e *Engine) healthLoop() {
	tk := time.NewTicker(5 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-tk.C:
			e.probeHealth()
		}
	}
}

func (e *Engine) probeHealth() {
	e.mu.RLock()
	cp := e.compiled
	e.mu.RUnlock()
	if cp == nil {
		return
	}
	for _, u := range cp.upstreams {
		if u.spec.HealthCheck == nil || u.spec.HealthCheck.Path == "" {
			continue
		}
		hc := u.spec.HealthCheck
		interval, _ := ParseDuration(hc.Interval)
		if interval < 5*time.Second {
			interval = 5 * time.Second
		}
		timeout, _ := ParseDuration(hc.Timeout)
		if timeout <= 0 {
			timeout = 2 * time.Second
		}
		client := &http.Client{Timeout: timeout}
		for _, srv := range u.servers {
			if time.Since(srv.Until) < 0 && srv.Until.After(time.Now()) {
				continue
			}
			probeURL := strings.TrimSuffix(srv.URL, "/") + "/" + strings.TrimPrefix(hc.Path, "/")
			resp, err := client.Get(probeURL)
			ok := err == nil && resp.StatusCode >= hc.HealthyStatus && resp.StatusCode < 400
			if resp != nil {
				_ = resp.Body.Close()
			}
			if ok {
				srv.Unhealthy = false
				srv.FailCount = 0
			} else {
				srv.FailCount++
				if srv.FailCount >= hc.UnhealthyThreshold {
					srv.Unhealthy = true
				}
			}
		}
	}
}

// Stop 停止后台热加载与健康检查
func (e *Engine) Stop() {
	select {
	case <-e.stop:
	default:
		close(e.stop)
	}
}

// reloadLocked 编译并替换当前配置（调用方持有写锁）
func (e *Engine) reloadLocked(p Profile, rev string) {
	p.Normalize()
	cp := compileProfile(p)
	e.profile = p
	e.compiled = cp
	e.rev = rev
	e.enabled = len(p.Sites) > 0
	if e.enabled {
		e.stats.Reloads.Add(1)
		e.stats.LastReload.Store(time.Now().Unix())
	}
}

func compileProfile(p Profile) *compiledProfile {
	cp := &compiledProfile{
		profile:      p,
		upstreams:    map[string]*compiledUpstream{},
		middlewares:  map[string]Middleware{},
		rateLimiters: map[string]*tokenBucket{},
	}
	for _, u := range p.Upstreams {
		cu := &compiledUpstream{spec: u}
		for _, s := range u.Servers {
			if s.Down {
				continue
			}
			w := s.Weight
			if w <= 0 {
				w = 1
			}
			cu.servers = append(cu.servers, &ServerState{URL: s.URL, Weight: w, Backup: s.Backup, Down: s.Down})
		}
		for _, srv := range cu.servers {
			for i := 0; i < srv.Weight; i++ {
				cu.weighted = append(cu.weighted, srv)
			}
		}
		cp.upstreams[u.Name] = cu
	}
	for _, m := range p.Middlewares {
		cp.middlewares[m.Name] = m
		if m.Type == "rate_limit" {
			r, err := ParseRate(m.Rate)
			if err != nil || r <= 0 {
				r = 10
			}
			cp.rateLimiters[m.Name] = newTokenBucket(r, m.Burst)
		}
	}
	for _, s := range p.Sites {
		cs := compiledSite{spec: s, hosts: s.Hosts, hasHosts: len(s.Hosts) > 0}
		sort.SliceStable(cs.spec.Rules, func(i, j int) bool { return ruleWeight(cs.spec.Rules[i]) > ruleWeight(cs.spec.Rules[j]) })
		cp.sites = append(cp.sites, cs)
	}
	// 精确域名站点优先于通配域名，通配优先于 catch-all
	sort.SliceStable(cp.sites, func(i, j int) bool {
		return siteWeight(cp.sites[i]) > siteWeight(cp.sites[j])
	})
	// 加载 TLS 证书
	for _, s := range p.Sites {
		if s.TLS != nil && s.TLS.CertFile != "" && s.TLS.KeyFile != "" {
			cert, err := tls.LoadX509KeyPair(s.TLS.CertFile, s.TLS.KeyFile)
			if err != nil {
				log.Printf("[unified] TLS 证书加载失败（%s / %s）：%v", s.TLS.CertFile, s.TLS.KeyFile, err)
			} else {
				cp.certificates = append(cp.certificates, cert)
			}
		}
	}
	return cp
}

func siteWeight(s compiledSite) int {
	if !s.hasHosts {
		return 0
	}
	for _, h := range s.hosts {
		if strings.HasPrefix(h, "*.") {
			return 500
		}
	}
	return 1000
}

// TLSConfig 返回带 SNI 证书的 TLS 配置，供独立 HTTPS 监听入口使用
func (e *Engine) TLSConfig() *tls.Config {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.compiled == nil || len(e.compiled.certificates) == 0 {
		return nil
	}
	certs := append([]tls.Certificate{}, e.compiled.certificates...)
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: certs,
	}
}

// StartTLS 在独立端口启动 HTTPS 监听（证书来自统一配置）
func (e *Engine) StartTLS(addr string, handler http.Handler) error {
	cfg := e.TLSConfig()
	if cfg == nil {
		return fmt.Errorf("统一配置中没有可用的 TLS 证书")
	}
	srv := &http.Server{Addr: addr, Handler: handler, TLSConfig: cfg}
	log.Printf("[unified] HTTPS 监听已启动：%s", addr)
	return srv.ListenAndServeTLS("", "")
}
