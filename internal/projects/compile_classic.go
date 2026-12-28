package projects

import (
	"fmt"
	"strings"

	"gatewayhub/internal/unified"
)

// CompileClassic 把所有「经典反向代理」项目编译为一份统一网关配置。
// 经典式按 Nginx / Caddy / Traefik 语义执行：域名 + 路径匹配、多节点负载均衡、健康检查与中间件。
func CompileClassic(list []Project) unified.Profile {
	p := unified.Profile{Version: "1", Name: "宝塔式项目配置"}
	for _, proj := range list {
		if !proj.Enabled || proj.Mode != ModeClassic {
			continue
		}
		uName := upstreamName(proj)
		p.Upstreams = append(p.Upstreams, compileUpstream(proj, uName))
		p.Sites = append(p.Sites, compileSite(proj, uName, &p))
	}
	p.Normalize()
	return p
}

func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if b.Len() > 0 {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "site"
	}
	return out
}

func upstreamName(p Project) string {
	return fmt.Sprintf("proj-%d-%s", p.ID, slug(p.Name))
}

func compileUpstream(p Project, name string) unified.Upstream {
	u := unified.Upstream{
		Name:     name,
		Strategy: firstNonEmpty(p.Strategy, "round_robin"),
		PassHost: "origin",
		Timeout:  fmt.Sprintf("%ds", timeoutOf(p.Options.Timeout, 10)),
		TLS:      &unified.TLSConfig{Enabled: p.Options.TLSSkipVerify},
	}
	for _, b := range p.Backends {
		u.Servers = append(u.Servers, unified.UpstreamServer{
			URL: strings.TrimSpace(b.URL), Weight: b.Weight, Backup: b.Backup,
		})
	}
	if path := strings.TrimSpace(p.Options.HealthCheckPath); path != "" {
		u.HealthCheck = &unified.HealthCheck{Path: path, Interval: "10s", Timeout: "2s"}
	}
	return u
}

func compileSite(p Project, uName string, profile *unified.Profile) unified.Site {
	o := p.Options
	if o.Gzip {
		profile.Globals.Gzip = true
	}
	listen := p.Listen
	if listen == "" {
		if p.TLS.Enabled {
			listen = ":443"
		} else {
			listen = ":80"
		}
	}
	site := unified.Site{
		Name:   p.Name,
		Listen: listen,
		Hosts:  p.Domains,
		TLS: &unified.TLSConfig{
			Enabled:  p.TLS.Enabled,
			CertFile: p.TLS.CertFile,
			KeyFile:  p.TLS.KeyFile,
			Auto:     p.TLS.Auto,
		},
	}
	rw := &unified.PathRewrite{
		StripPrefix: o.StripPrefix,
		Prefix:      o.AddPrefix,
	}
	if o.BackendPath != "" {
		rw.Prefix = o.BackendPath
	}
	if rw.StripPrefix == "" && rw.Prefix == "" {
		rw = nil
	}
	rule := unified.Rule{
		Name:          "project:" + p.Name,
		Match:         unified.MatchRule{Type: firstNonEmpty(p.MatchType, "prefix"), Path: firstNonEmpty(p.PathPattern, "/")},
		Action:        unified.ActionProxy,
		Upstream:      uName,
		Rewrite:       rw,
		Timeout:       fmt.Sprintf("%ds", timeoutOf(o.Timeout, 10)),
		TLSSkipVerify: o.TLSSkipVerify,
		WebSocket:     o.WebSocket,
		Headers:       buildHeaders(o),
	}
	site.Middlewares = append(site.Middlewares, compileMiddlewares(p, profile)...)
	site.Rules = append(site.Rules, rule)
	return site
}

func buildHeaders(o Options) *unified.HeaderOps {
	if len(o.RequestHeaders) == 0 && len(o.ResponseHeaders) == 0 {
		return nil
	}
	return &unified.HeaderOps{
		Request:  o.RequestHeaders,
		Response: o.ResponseHeaders,
	}
}

func compileMiddlewares(p Project, profile *unified.Profile) []string {
	o := p.Options
	var names []string
	add := func(m unified.Middleware) {
		m.Name = uniqueName(profile.Middlewares, m.Name)
		profile.Middlewares = append(profile.Middlewares, m)
		names = append(names, m.Name)
	}
	if o.RateLimit != "" {
		add(unified.Middleware{
			Name: "rate-" + slug(p.Name), Type: "rate_limit",
			Rate: o.RateLimit, Burst: o.RateBurst, Key: "ip",
		})
	}
	if users := parseAuthUsers(o.BasicAuthUsers); len(users) > 0 {
		add(unified.Middleware{
			Name: "auth-" + slug(p.Name), Type: "basic_auth",
			Users: users, Realm: p.Name,
		})
	}
	if allow := splitList(o.IPAllow); len(allow) > 0 {
		add(unified.Middleware{Name: "allow-" + slug(p.Name), Type: "ip_allow", CIDRs: allow})
	}
	if deny := splitList(o.IPDeny); len(deny) > 0 {
		add(unified.Middleware{Name: "deny-" + slug(p.Name), Type: "ip_deny", CIDRs: deny})
	}
	return names
}

func parseAuthUsers(raw string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if u, pass, ok := strings.Cut(line, ":"); ok {
			out[strings.TrimSpace(u)] = strings.TrimSpace(pass)
		}
	}
	return out
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func timeoutOf(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func uniqueName(list []unified.Middleware, base string) string {
	used := map[string]bool{}
	for _, m := range list {
		used[m.Name] = true
	}
	if !used[base] {
		return base
	}
	for i := 2; ; i++ {
		n := fmt.Sprintf("%s-%d", base, i)
		if !used[n] {
			return n
		}
	}
}
