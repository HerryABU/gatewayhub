package unified

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var regexCache sync.Map // pattern -> *regexp.Regexp

func compiledRegex(pattern string) (*regexp.Regexp, error) {
	if v, ok := regexCache.Load(pattern); ok {
		return v.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	regexCache.Store(pattern, re)
	return re, nil
}

// Match 判断请求是否应由统一网关引擎接管（供挂载在主请求链最外层使用）
func (e *Engine) Match(req *http.Request) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.enabled || e.compiled == nil {
		return false
	}
	_, _, ok := resolve(e.compiled, req)
	return ok
}

// ServeHTTP 执行统一配置
func (e *Engine) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	e.stats.Requests.Add(1)
	e.mu.RLock()
	cp := e.compiled
	enabled := e.enabled
	e.mu.RUnlock()
	if !enabled || cp == nil {
		http.Error(w, "unified gateway disabled", http.StatusServiceUnavailable)
		return
	}
	site, rule, ok := resolve(cp, req)
	if !ok {
		http.NotFound(w, req)
		return
	}
	e.execute(w, req, cp, site, rule)
}

func resolve(cp *compiledProfile, req *http.Request) (*compiledSite, *Rule, bool) {
	host := strings.ToLower(hostWithoutPort(req.Host))
	path := req.URL.Path
	for i := range cp.sites {
		s := &cp.sites[i]
		if s.spec.Disabled {
			continue
		}
		if !siteMatchesHost(s, host) {
			continue
		}
		// 保护 GatewayHub 常驻 Web 控制台：catch-all 站点不得吞掉管理 API 与静态资源；
		// 显式绑定了域名的站点（如 example.com）则按用户意图完整接管该域名全部路径。
		if !s.hasHosts && isGatewayOwnPath(path) {
			continue
		}
		for j := range s.spec.Rules {
			r := &s.spec.Rules[j]
			if ruleMatches(r, req, host, path) {
				return s, r, true
			}
		}
	}
	return nil, nil, false
}

// gatewayAdminPrefixes 是 GatewayHub 常驻 Web 控制台实际占用的 API 前缀。
// 只保护这些路径，避免 catch-all 站点接管控制台；同时允许用户把 /api/ 等
// 业务前缀正常转发给后端（Nginx 配置里 /api/ 极常见）。
var gatewayAdminPrefixes = []string{
	"/api/auth", "/api/settings", "/api/routes", "/api/unified", "/api/setup",
	"/api/stats", "/api/logs", "/api/health", "/api/security", "/api/backup",
	"/api/migrate", "/api/isolation", "/api/announcements", "/api/friend-links",
	"/api/compliance",
}

func isGatewayOwnPath(p string) bool {
	if p == "/assets" || strings.HasPrefix(p, "/assets/") ||
		p == "/login" || p == "/dashboard" || p == "/setup" || p == "/favicon.ico" {
		return true
	}
	for _, prefix := range gatewayAdminPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

func hostWithoutPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.Trim(host, "[]")
}

func siteMatchesHost(s *compiledSite, host string) bool {
	if !s.hasHosts {
		return true
	}
	for _, want := range s.hosts {
		want = strings.ToLower(strings.TrimSpace(want))
		if want == host {
			return true
		}
		if strings.HasPrefix(want, "*.") && strings.HasSuffix(host, want[1:]) && host != want[2:] {
			return true
		}
	}
	return false
}

func ruleMatches(r *Rule, req *http.Request, host, path string) bool {
	m := r.Match
	if len(m.Hosts) > 0 {
		matched := false
		for _, want := range m.Hosts {
			want = strings.ToLower(strings.TrimSpace(want))
			if want == host || (strings.HasPrefix(want, "*.") && strings.HasSuffix(host, want[1:])) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	switch m.Type {
	case "exact":
		if path != m.Path {
			return false
		}
	case "regex":
		re, err := compiledRegex(m.Path)
		if err != nil || !re.MatchString(path) {
			return false
		}
	case "all":
	default: // prefix
		if m.Path != "/" && !strings.HasPrefix(path, m.Path) {
			return false
		}
	}
	if len(m.Methods) > 0 {
		ok := false
		for _, method := range m.Methods {
			if strings.EqualFold(method, req.Method) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	for k, v := range m.Headers {
		if req.Header.Get(k) != v {
			return false
		}
	}
	for k, v := range m.Query {
		if req.URL.Query().Get(k) != v {
			return false
		}
	}
	if len(m.ClientIPs) > 0 {
		ip := clientIP(req)
		if !ipMatches(ip, m.ClientIPs) {
			return false
		}
	}
	return true
}

func clientIP(req *http.Request) string {
	if xff := req.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	h, _, err := net.SplitHostPort(req.RemoteAddr)
	if err == nil {
		return h
	}
	return req.RemoteAddr
}

func ipMatches(ip string, cidrs []string) bool {
	parsed := net.ParseIP(ip)
	for _, c := range cidrs {
		c = strings.TrimSpace(c)
		if c == "all" || c == "*" {
			return true
		}
		if strings.Contains(c, "/") {
			_, netw, err := net.ParseCIDR(c)
			if err == nil && parsed != nil && netw.Contains(parsed) {
				return true
			}
			continue
		}
		if c == ip {
			return true
		}
	}
	return false
}

func (e *Engine) execute(w http.ResponseWriter, req *http.Request, cp *compiledProfile, site *compiledSite, rule *Rule) {
	names := appendUnique(append([]string{}, site.spec.Middlewares...), rule.Middlewares...)
	rw := &headerWriter{ResponseWriter: w, headers: map[string]string{}, removed: map[string]bool{}}
	ctx := &execContext{engine: e, cp: cp, site: site, rule: rule, rw: rw, middlewares: names, req: req}

	// 1. 前置中间件（短路返回 true 表示已响应）
	if ctx.runRequestMiddlewares() {
		return
	}
	// 2. 响应头改写 + gzip 包装
	applyHeaderOps(req, rw, rule.Headers, ctx.middlewares, cp)
	final := http.ResponseWriter(rw)
	if shouldGzip(req, cp, ctx.middlewares) {
		gz := newGzipWriter(final)
		gz.enabled = true
		defer gz.Close()
		final = gz
	}

	// 3. 执行动作
	switch rule.Action {
	case ActionRedirect:
		e.stats.Requests.Add(0)
		target := resolveRedirect(req, rule)
		http.Redirect(final, req, target, rule.Status)
	case ActionDeny:
		http.Error(final, http.StatusText(rule.Status), rule.Status)
	case ActionRespond:
		final.Header().Set("Content-Type", "text/plain; charset=utf-8")
		final.WriteHeader(rule.Status)
		_, _ = fmt.Fprint(final, rule.Body)
	case ActionStatic:
		e.serveStatic(final, req, cp, site, rule)
	default:
		e.serveProxy(final, req, cp, site, rule)
	}
}

type execContext struct {
	engine      *Engine
	cp          *compiledProfile
	site        *compiledSite
	rule        *Rule
	rw          *headerWriter
	middlewares []string
	req         *http.Request
}

func (c *execContext) runRequestMiddlewares() bool {
	// 按语义顺序执行：body 上限 → IP 名单 → 基础认证 → 限流 → CORS
	for _, typ := range []string{"body_limit", "ip_allow", "ip_deny", "basic_auth", "rate_limit", "cors", "headers"} {
		for _, name := range c.middlewares {
			m, ok := c.cp.middlewares[name]
			if !ok || m.Disabled || m.Type != typ {
				continue
			}
			if !c.engine.applyMiddleware(c.rw, c.req, c.rule, c.cp, name, m) {
				return true
			}
		}
	}
	return false
}

// applyHeaderOps 把规则级与 headers 中间件里的响应头变更写入 headerWriter
func applyHeaderOps(req *http.Request, rw *headerWriter, ops *HeaderOps, names []string, cp *compiledProfile) {
	applyOne := func(o *HeaderOps) {
		if o == nil {
			return
		}
		for k, v := range o.Response {
			rw.headers[k] = expandTemplate(v, req)
		}
		for _, k := range o.ResponseRemove {
			rw.removed[http.CanonicalHeaderKey(k)] = true
		}
	}
	applyOne(ops)
	for _, name := range names {
		if m, ok := cp.middlewares[name]; ok && m.Type == "headers" {
			applyOne(m.Headers)
		}
	}
}

// resolveRedirect 处理重定向目标（支持 Caddy/Traefik 风格 {host} / {path} / {uri} 与正则 $1）
func resolveRedirect(req *http.Request, r *Rule) string {
	if r.Redirect == nil {
		return "/"
	}
	target := r.Redirect.URL
	if r.Redirect.Regex {
		re, err := compiledRegex(r.Match.Path)
		if err == nil {
			target = re.ReplaceAllString(req.URL.Path, target)
		}
	} else if r.Redirect.KeepPath && (strings.Contains(target, "{path}") || strings.Contains(target, "{uri}") || strings.Contains(target, "$uri")) {
		target = expandTemplate(target, req)
	} else if r.Redirect.KeepPath && !strings.ContainsAny(target, "{}") && !strings.Contains(target, "$") {
		// Caddy redir：目标不含路径时保留原路径
		base := strings.TrimSuffix(target, "/")
		target = base + req.URL.Path
		if req.URL.RawQuery != "" {
			target += "?" + req.URL.RawQuery
		}
	}
	return expandTemplate(target, req)
}

func expandTemplate(s string, req *http.Request) string {
	host := req.Host
	scheme := "http"
	if req.TLS != nil || strings.EqualFold(req.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	r := strings.NewReplacer(
		"{host}", host,
		"{scheme}", scheme,
		"{path}", req.URL.Path,
		"{uri}", req.URL.RequestURI(),
		"{query}", req.URL.RawQuery,
		"$host", host,
		"$uri", req.URL.RequestURI(),
	)
	return r.Replace(s)
}

// serveStatic 静态文件服务：支持 root / index / try_files（SPA 回退）/ 目录穿越防护
func (e *Engine) serveStatic(w http.ResponseWriter, req *http.Request, cp *compiledProfile, site *compiledSite, rule *Rule) {
	root := firstNonEmpty(rule.Root, site.spec.Root, ".")
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		http.Error(w, "invalid root", http.StatusInternalServerError)
		return
	}
	rel := strings.TrimPrefix(req.URL.Path, "/")
	if rule.Match.Type == "prefix" && rule.Match.Path != "/" && strings.HasPrefix(req.URL.Path, rule.Match.Path) {
		rel = strings.TrimPrefix(strings.TrimPrefix(req.URL.Path, rule.Match.Path), "/")
	}
	if len(rule.TryFiles) > 0 {
		for _, cand := range rule.TryFiles {
			cand = strings.ReplaceAll(cand, "$uri", "/"+rel)
			cand = strings.ReplaceAll(cand, "$uri/", "/"+rel+"/")
			if strings.Contains(cand, "$") {
				continue
			}
			p := safeJoin(rootAbs, cand)
			if info, err := filepath.Abs(p); err == nil && isFileOrDir(info) {
				serveStaticPath(w, req, info, site.spec.Index)
				return
			}
		}
		http.NotFound(w, req)
		return
	}
	path := safeJoin(rootAbs, rel)
	serveStaticPath(w, req, path, firstNonEmptySlice(rule.Index, site.spec.Index))
}

func isFileOrDir(p string) bool {
	return fileExists(p)
}

func statPath(p string) (os.FileInfo, error) {
	return os.Stat(p)
}

func fileExists(p string) bool {
	_, err := statPath(p)
	return err == nil
}

// safeJoin 防止 ../ 目录穿越：结果必须落在 root 之内
func safeJoin(root, rel string) string {
	clean := filepath.Clean(filepath.Join(root, rel))
	root = filepath.Clean(root)
	if clean != root && !strings.HasPrefix(clean, root+string(filepath.Separator)) {
		return root
	}
	return clean
}

func serveStaticPath(w http.ResponseWriter, req *http.Request, path string, index []string) {
	info, err := statPath(path)
	if err != nil {
		http.NotFound(w, req)
		return
	}
	if info.IsDir() {
		for _, idx := range index {
			candidate := filepath.Join(path, idx)
			if fi, err := statPath(candidate); err == nil && !fi.IsDir() {
				http.ServeFile(w, req, candidate)
				return
			}
		}
		http.NotFound(w, req)
		return
	}
	http.ServeFile(w, req, path)
}

func firstNonEmptySlice(a, b []string) []string {
	if len(a) > 0 {
		return a
	}
	return b
}
