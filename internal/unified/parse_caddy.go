package unified

import (
	"fmt"
	"strconv"
	"strings"
)

type caddyLine struct {
	Tokens   []string
	Children []*caddyLine
	Line     int
}

// splitCaddyLine 按空白切分，保留引号内的空格
func splitCaddyLine(s string) []string {
	var out []string
	var b strings.Builder
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
				continue
			}
			if c == quote {
				quote = 0
				continue
			}
			b.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == ' ' || c == '\t' {
			if b.Len() > 0 {
				out = append(out, b.String())
				b.Reset()
			}
			continue
		}
		b.WriteByte(c)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

func stripCaddyComment(s string) string {
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' {
			return s[:i]
		}
	}
	return s
}

func parseCaddyLines(src string) ([]*caddyLine, error) {
	var roots []*caddyLine
	var stack []*caddyLine
	for idx, raw := range strings.Split(src, "\n") {
		lineNo := idx + 1
		s := strings.TrimSpace(stripCaddyComment(raw))
		if s == "" {
			continue
		}
		if s == "}" {
			if len(stack) == 0 {
				return nil, &ParseError{Message: "多余的右花括号 }", Line: lineNo}
			}
			stack = stack[:len(stack)-1]
			continue
		}
		hasOpen := strings.HasSuffix(s, "{")
		if hasOpen {
			s = strings.TrimSpace(strings.TrimSuffix(s, "{"))
		}
		node := &caddyLine{Tokens: splitCaddyLine(s), Line: lineNo}
		if len(stack) == 0 {
			roots = append(roots, node)
		} else {
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, node)
		}
		if hasOpen {
			stack = append(stack, node)
		}
	}
	if len(stack) > 0 {
		return nil, &ParseError{Message: "Caddyfile 存在未闭合的 {", Line: stack[len(stack)-1].Line}
	}
	return roots, nil
}

// ParseCaddyfile 把 Caddyfile 翻译成统一配置。
func ParseCaddyfile(src string) (Profile, ParseReport, error) {
	lines, err := parseCaddyLines(src)
	if err != nil {
		return Profile{}, ParseReport{}, err
	}
	p := Profile{Version: "1", Name: "从 Caddyfile 导入"}
	rep := ParseReport{Format: "caddy"}
	seenSup, seenUns := map[string]bool{}, map[string]bool{}
	support := func(d string) {
		if !seenSup[d] {
			seenSup[d] = true
			rep.Supported = append(rep.Supported, d)
		}
	}
	unsupported := func(d string, line int) {
		if !seenUns[d] {
			seenUns[d] = true
			rep.Unsupported = append(rep.Unsupported, fmt.Sprintf("%s（第 %d 行）", d, line))
		}
	}

	for _, top := range lines {
		if len(top.Tokens) == 0 {
			continue
		}
		// 全局选项块：{ ... }
		if top.Tokens[0] == "{" {
			for _, c := range top.Children {
				if len(c.Tokens) == 0 {
					continue
				}
				switch c.Tokens[0] {
				case "debug", "log", "admin", "servers", "auto_https", "email":
					support(c.Tokens[0])
				default:
					unsupported("global."+c.Tokens[0], c.Line)
				}
			}
			continue
		}
		site := Site{Name: strings.Join(top.Tokens, " ")}
		// 解析站点地址（可能逗号分隔多个）
		var addrs []string
		for _, tok := range top.Tokens {
			for _, a := range strings.Split(tok, ",") {
				if a = strings.TrimSpace(a); a != "" {
					addrs = append(addrs, a)
				}
			}
		}
		site.Listen, site.Hosts, site.TLS = caddyAddresses(addrs, &rep)
		matchers := map[string]MatchRule{}
		ctx := &caddyContext{p: &p, site: &site, rep: &rep, support: support, unsupported: unsupported, matchers: matchers}
		for _, c := range top.Children {
			if len(c.Tokens) == 0 {
				continue
			}
			ctx.emit(c, MatchRule{}, "")
		}
		p.Sites = append(p.Sites, site)
	}
	rep.Warnings = uniqStrings(rep.Warnings)
	return p, rep, nil
}

type caddyContext struct {
	p          *Profile
	site       *Site
	rep        *ParseReport
	support    func(string)
	unsupported func(string, int)
	matchers   map[string]MatchRule
}

func caddyAddresses(addrs []string, rep *ParseReport) (listen string, hosts []string, tls *TLSConfig) {
	listen = ":443"
	for _, a := range addrs {
		scheme := ""
		if strings.Contains(a, "://") {
			parts := strings.SplitN(a, "://", 2)
			scheme, a = parts[0], parts[1]
		}
		host, port := splitHostPortCaddy(a)
		if host != "" && host != "localhost" && !isIPLiteral(host) && !strings.HasPrefix(host, "*.") {
			if scheme == "https" || scheme == "" {
				if tls == nil {
					tls = &TLSConfig{Enabled: true, Auto: true}
				}
				rep.Warnings = append(rep.Warnings, "Caddy 自动 HTTPS 需要公网域名与 ACME 证书；单文件离线模式不会私自申请证书，请配置 cert_file/key_file 或由前置代理终止 TLS")
			}
			hosts = append(hosts, host)
		} else if host != "" {
			hosts = append(hosts, host)
		}
		if port == "" {
			if scheme == "http" {
				port = "80"
			} else if tls != nil && tls.Auto {
				port = "443"
			} else {
				port = "2019"
			}
		}
		listen = ":" + port
		if scheme == "http" {
			tls = nil
		}
	}
	return listen, uniqStrings(hosts), tls
}

func splitHostPortCaddy(a string) (string, string) {
	a = strings.TrimSuffix(a, "/")
	if strings.HasPrefix(a, "[") {
		if idx := strings.Index(a, "]"); idx > 0 {
			host := a[1:idx]
			rest := strings.TrimPrefix(a[idx+1:], ":")
			return host, rest
		}
	}
	if idx := strings.LastIndex(a, ":"); idx > 0 {
		return a[:idx], a[idx+1:]
	}
	return a, ""
}

func isIPLiteral(h string) bool {
	return strings.Count(h, ".") == 3 && !strings.ContainsAny(h, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
}

// emit 处理一条 Caddyfile 指令，可继承路径前缀（handle_path）与匹配条件
func (ctx *caddyContext) emit(line *caddyLine, inherited MatchRule, stripPrefix string) {
	toks := line.Tokens
	dir := toks[0]
	args := toks[1:]
	// 具名匹配器 @foo
	if strings.HasPrefix(dir, "@") {
		ctx.matchers[dir] = parseCaddyMatcher(args, line.Children)
		ctx.support("named_matcher")
		return
	}
	// 提取行内匹配器（@name 或 path /x / method POST 等）
	match := cloneMatch(inherited)
	rest := args
	if len(rest) > 0 && strings.HasPrefix(rest[0], "@") {
		if m, ok := ctx.matchers[rest[0]]; ok {
			match = mergeMatch(match, m)
			rest = rest[1:]
		}
	} else if len(rest) > 0 && (strings.HasPrefix(rest[0], "/") || strings.HasPrefix(rest[0], "*")) && dir != "root" && dir != "tls" {
		// Caddyfile 允许直接以路径作为 matcher：respond /ping 200 "pong"、redir /old /new
		path := strings.TrimSuffix(rest[0], "*")
		if path == "" {
			path = "/"
		}
		match.Path = path
		match.Type = "prefix"
		rest = rest[1:]
	} else if len(rest) > 0 && isCaddyInlineMatcher(rest[0]) {
		m, consumed := parseCaddyInlineMatcher(rest)
		match = mergeMatch(match, m)
		rest = rest[consumed:]
	}

	switch dir {
	case "handle", "handle_path", "route", "group":
		prefix := stripPrefix
		inner := match
		if dir == "handle_path" {
			path := ""
			if len(rest) > 0 {
				path = strings.TrimSuffix(rest[0], "*")
				if inner.Path == "" || inner.Path == "/" {
					inner.Path = path
				}
			} else if inner.Path != "" && inner.Path != "/" {
				path = inner.Path
			}
			prefix += path
		}
		for _, c := range line.Children {
			ctx.emit(c, inner, prefix)
		}
		ctx.support(dir)
	case "reverse_proxy":
		if len(rest) == 0 {
			return
		}
		var servers []UpstreamServer
		for _, a := range rest {
			servers = append(servers, UpstreamServer{URL: normalizeUpstreamURL(a)})
		}
		u := Upstream{Name: uniqueUpstreamName(ctx.p.Upstreams, "caddy-upstream"), Servers: servers}
		ctx.parseProxyBlock(&u, line.Children)
		ctx.p.Upstreams = append(ctx.p.Upstreams, u)
		r := Rule{
			Name:     "reverse_proxy " + strings.Join(rest, " "),
			Match:    ensureMatch(match, "/"),
			Action:   ActionProxy,
			Upstream: u.Name,
		}
		if stripPrefix != "" {
			r.Rewrite = &PathRewrite{StripPrefix: stripPrefix}
		}
		ctx.appendRule(r, line.Line)
		ctx.support("reverse_proxy")
	case "redir":
		code := 302
		target := ""
		if len(rest) >= 2 {
			if n, err := strconv.Atoi(rest[0]); err == nil && n >= 300 && n < 400 {
				code, target = n, strings.Join(rest[1:], " ")
			} else {
				target = strings.Join(rest, " ")
				if len(rest) >= 2 && (rest[len(rest)-1] == "301" || rest[len(rest)-1] == "302") {
					code, _ = strconv.Atoi(rest[len(rest)-1])
					target = strings.Join(rest[:len(rest)-1], " ")
				}
			}
		} else if len(rest) == 1 {
			target = rest[0]
		}
		// 块形式：redir 301 { /old /new }
		if target == "" {
			for _, c := range line.Children {
				if len(c.Tokens) >= 2 {
					cm := mergeMatch(match, MatchRule{Type: "prefix", Path: c.Tokens[0]})
					ctx.appendRule(Rule{Name: "redir", Match: cm, Action: ActionRedirect, Status: code,
						Redirect: &Redirect{URL: c.Tokens[1], Code: code, KeepPath: true}}, line.Line)
				}
			}
		} else {
			ctx.appendRule(Rule{Name: "redir", Match: ensureMatch(match, "/"), Action: ActionRedirect, Status: code,
				Redirect: &Redirect{URL: target, Code: code, KeepPath: true}}, line.Line)
		}
		ctx.support("redir")
	case "respond":
		code, body := 200, ""
		if len(rest) > 0 {
			if n, err := strconv.Atoi(rest[0]); err == nil {
				code = n
				body = strings.Join(rest[1:], " ")
			} else {
				body = strings.Join(rest, " ")
			}
		}
		act := ActionRespond
		if code >= 400 {
			act = ActionDeny
		}
		ctx.appendRule(Rule{Name: "respond", Match: ensureMatch(match, "/"), Action: act, Status: code, Body: body}, line.Line)
		ctx.support("respond")
	case "root", "file_server":
		root := ""
		if dir == "root" && len(rest) > 0 {
			root = rest[0]
		} else if dir == "file_server" {
			for _, c := range line.Children {
				if c.Tokens[0] == "root" && len(c.Tokens) > 1 {
					root = c.Tokens[1]
				}
			}
		}
		ctx.appendRule(Rule{Name: dir, Match: ensureMatch(match, "/"), Action: ActionStatic, Root: root}, line.Line)
		ctx.support(dir)
	case "rewrite":
		if len(rest) == 0 {
			return
		}
		rw := &PathRewrite{}
		if len(rest) >= 2 {
			rw.Pattern, rw.Replace = rest[0], rest[1]
		} else if strings.HasPrefix(rest[0], "/") {
			rw.Prefix = rest[0]
		}
		ctx.appendRule(Rule{Name: "rewrite", Match: ensureMatch(match, "/"), Action: ActionProxy, Rewrite: rw}, line.Line)
		ctx.support("rewrite")
	case "tls":
		if ctx.site.TLS == nil {
			ctx.site.TLS = &TLSConfig{Enabled: true}
		}
		if len(rest) >= 2 {
			ctx.site.TLS.CertFile, ctx.site.TLS.KeyFile = rest[0], rest[1]
			ctx.site.TLS.Auto = false
		} else if len(rest) == 1 {
			if rest[0] == "internal" || rest[0] == "self_signed" {
				ctx.site.TLS.Auto = false
				ctx.rep.Warnings = append(ctx.rep.Warnings, "Caddy tls internal 使用自签证书，离线模式需自行提供 cert_file/key_file")
			}
		}
		ctx.support("tls")
	case "encode":
		if len(rest) == 0 || contains(rest, "gzip") {
			ctx.p.Globals.Gzip = true
		}
		ctx.support("encode")
	case "header", "header_up", "header_down":
		ctx.applyHeader(dir, rest)
		ctx.support(dir)
	case "basic_auth":
		mw := Middleware{Name: uniqueMiddlewareName(ctx.p.Middlewares, "basic-auth"), Type: "basic_auth", Users: map[string]string{}}
		for _, c := range line.Children {
			if len(c.Tokens) >= 2 {
				mw.Users[c.Tokens[0]] = c.Tokens[1]
			}
		}
		ctx.p.Middlewares = append(ctx.p.Middlewares, mw)
		ctx.site.Middlewares = appendUnique(ctx.site.Middlewares, mw.Name)
		ctx.support("basic_auth")
	case "rate_limit":
		mw := parseCaddyRateLimit(line)
		ctx.p.Middlewares = append(ctx.p.Middlewares, mw)
		ctx.site.Middlewares = appendUnique(ctx.site.Middlewares, mw.Name)
		ctx.support("rate_limit")
	case "request_body":
		for _, c := range line.Children {
			if len(c.Tokens) >= 2 && c.Tokens[0] == "max_size" {
				mw := Middleware{Name: uniqueMiddlewareName(ctx.p.Middlewares, "body-limit"), Type: "body_limit", MaxBody: c.Tokens[1]}
				ctx.p.Middlewares = append(ctx.p.Middlewares, mw)
				ctx.site.Middlewares = appendUnique(ctx.site.Middlewares, mw.Name)
			}
		}
		ctx.support("request_body")
	case "abort":
		ctx.appendRule(Rule{Name: "abort", Match: ensureMatch(match, "/"), Action: ActionDeny, Status: 403}, line.Line)
		ctx.support("abort")
	case "log", "log_skip", "error", "php_server", "import", "templates", "metrics":
		ctx.support(dir)
	default:
		ctx.unsupported(dir, line.Line)
	}
}

func (ctx *caddyContext) appendRule(r Rule, line int) {
	if r.Match.Type == "" {
		r.Match.Type = "prefix"
	}
	if r.Match.Path == "" {
		r.Match.Path = "/"
	}
	// 如果站点已有 proxy 规则且新规则是 header/root 等只设置头，不额外生成空转发
	ctx.site.Rules = append(ctx.site.Rules, r)
}

func (ctx *caddyContext) parseProxyBlock(u *Upstream, children []*caddyLine) {
	for _, c := range children {
		if len(c.Tokens) == 0 {
			continue
		}
		switch c.Tokens[0] {
		case "lb_policy":
			if len(c.Tokens) > 1 {
				switch c.Tokens[1] {
				case "least_conn", "first":
					u.Strategy = "least_conn"
				case "ip_hash", "client_ip_hash":
					u.Strategy = "ip_hash"
				default:
					u.Strategy = "round_robin"
				}
			}
		case "health_uri", "health_path":
			if len(c.Tokens) > 1 {
				if u.HealthCheck == nil {
					u.HealthCheck = &HealthCheck{}
				}
				u.HealthCheck.Path = c.Tokens[1]
			}
		case "health_interval":
			if len(c.Tokens) > 1 {
				if u.HealthCheck == nil {
					u.HealthCheck = &HealthCheck{}
				}
				u.HealthCheck.Interval = c.Tokens[1]
			}
		case "header_up":
			// 记录在 upstream 的注释里，具体头由 header_up 顶层指令处理
		case "transport":
			for _, sub := range c.Children {
				if len(sub.Tokens) > 0 && (sub.Tokens[0] == "tls_insecure_skip_verify" || sub.Tokens[0] == "tls") {
					u.TLS = &TLSConfig{Enabled: true}
				}
			}
		case "flush_interval":
			// WebSocket / SSE 默认即开启流式转发
		}
	}
}

func (ctx *caddyContext) applyHeader(dir string, args []string) {
	if len(args) < 2 {
		return
	}
	ops := &HeaderOps{}
	if len(ctx.site.Rules) > 0 {
		last := &ctx.site.Rules[len(ctx.site.Rules)-1]
		if last.Headers != nil {
			ops = last.Headers
		} else {
			last.Headers = ops
		}
	} else {
		mw := Middleware{Name: uniqueMiddlewareName(ctx.p.Middlewares, "headers"), Type: "headers", Headers: ops}
		ctx.p.Middlewares = append(ctx.p.Middlewares, mw)
		ctx.site.Middlewares = appendUnique(ctx.site.Middlewares, mw.Name)
	}
	name, val := args[0], strings.Join(args[1:], " ")
	switch dir {
	case "header_up":
		if strings.HasPrefix(name, "-") {
			ops.RequestRemove = append(ops.RequestRemove, strings.TrimPrefix(name, "-"))
		} else {
			if ops.Request == nil {
				ops.Request = map[string]string{}
			}
			ops.Request[strings.TrimPrefix(name, "+")] = val
		}
	case "header_down":
		fallthrough
	default:
		if strings.HasPrefix(name, "-") {
			ops.ResponseRemove = append(ops.ResponseRemove, strings.TrimPrefix(name, "-"))
		} else {
			if ops.Response == nil {
				ops.Response = map[string]string{}
			}
			ops.Response[strings.TrimPrefix(name, "+")] = val
		}
	}
}

func parseCaddyRateLimit(line *caddyLine) Middleware {
	mw := Middleware{Name: "caddy-rate-limit", Type: "rate_limit", Key: "ip", Burst: 5}
	window, requests := "10s", 20
	for _, c := range line.Children {
		if len(c.Tokens) >= 2 {
			switch c.Tokens[0] {
			case "window", "window_duration":
				window = c.Tokens[1]
			case "requests", "requests_per_window":
				requests, _ = strconv.Atoi(c.Tokens[1])
			case "burst":
				mw.Burst, _ = strconv.Atoi(c.Tokens[1])
			case "key":
				mw.Key = c.Tokens[1]
			}
		}
	}
	if d, err := ParseDuration(window); err == nil && d.Seconds() > 0 {
		mw.Rate = fmt.Sprintf("%.4fr/s", float64(requests)/d.Seconds())
	}
	return mw
}

func parseCaddyMatcher(args []string, children []*caddyLine) MatchRule {
	m := MatchRule{Type: "prefix", Path: "/"}
	apply := func(toks []string) {
		if len(toks) == 0 {
			return
		}
		switch toks[0] {
		case "path":
			if len(toks) > 1 {
				m.Type, m.Path = "prefix", toks[1]
			}
		case "path_regexp":
			if len(toks) > 2 {
				m.Type, m.Path = "regex", toks[2]
			} else if len(toks) > 1 {
				m.Type, m.Path = "regex", toks[1]
			}
		case "method":
			m.Methods = append(m.Methods, toks[1:]...)
		case "host":
			m.Hosts = append(m.Hosts, toks[1:]...)
		case "header":
			if len(toks) >= 3 {
				if m.Headers == nil {
					m.Headers = map[string]string{}
				}
				m.Headers[toks[1]] = toks[2]
			}
		case "query":
			if len(toks) >= 3 {
				if m.Query == nil {
					m.Query = map[string]string{}
				}
				m.Query[toks[1]] = toks[2]
			}
		case "remote_ip":
			m.ClientIPs = append(m.ClientIPs, toks[1:]...)
		}
	}
	apply(args)
	for _, c := range children {
		apply(c.Tokens)
	}
	return m
}

var caddyInlineMatchers = map[string]bool{
	"path": true, "path_regexp": true, "method": true, "host": true,
	"header": true, "header_regexp": true, "query": true, "remote_ip": true,
}

func isCaddyInlineMatcher(tok string) bool {
	return caddyInlineMatchers[tok]
}

func parseCaddyInlineMatcher(args []string) (MatchRule, int) {
	key := args[0]
	switch key {
	case "path", "method", "host", "remote_ip":
		i := 1
		for i < len(args) && !isCaddyInlineMatcher(args[i]) && !strings.HasPrefix(args[i], "@") {
			i++
		}
		if i == 1 {
			i = 2
		}
		if i > len(args) {
			i = len(args)
		}
		return parseCaddyMatcher(args[:i], nil), i
	case "header", "query", "path_regexp", "header_regexp":
		n := 3
		if len(args) < n {
			n = len(args)
		}
		return parseCaddyMatcher(args[:n], nil), n
	}
	return MatchRule{}, 0
}

func cloneMatch(m MatchRule) MatchRule {
	out := m
	out.Hosts = append([]string{}, m.Hosts...)
	out.Methods = append([]string{}, m.Methods...)
	out.ClientIPs = append([]string{}, m.ClientIPs...)
	if m.Headers != nil {
		out.Headers = map[string]string{}
		for k, v := range m.Headers {
			out.Headers[k] = v
		}
	}
	if m.Query != nil {
		out.Query = map[string]string{}
		for k, v := range m.Query {
			out.Query[k] = v
		}
	}
	return out
}

func mergeMatch(base, extra MatchRule) MatchRule {
	out := cloneMatch(base)
	if extra.Path != "" && extra.Path != "/" {
		out.Path = extra.Path
		out.Type = extra.Type
	}
	out.Hosts = appendUnique(out.Hosts, extra.Hosts...)
	out.Methods = appendUnique(out.Methods, extra.Methods...)
	out.ClientIPs = appendUnique(out.ClientIPs, extra.ClientIPs...)
	for k, v := range extra.Headers {
		if out.Headers == nil {
			out.Headers = map[string]string{}
		}
		out.Headers[k] = v
	}
	for k, v := range extra.Query {
		if out.Query == nil {
			out.Query = map[string]string{}
		}
		out.Query[k] = v
	}
	return out
}

func ensureMatch(m MatchRule, defPath string) MatchRule {
	if m.Type == "" {
		m.Type = "prefix"
	}
	if m.Path == "" {
		m.Path = defPath
	}
	return m
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func uniqueUpstreamName(existing []Upstream, base string) string {
	used := map[string]bool{}
	for _, u := range existing {
		used[u.Name] = true
	}
	if !used[base] {
		return base
	}
	for i := 2; ; i++ {
		name := base + "-" + itoa(i)
		if !used[name] {
			return name
		}
	}
}
