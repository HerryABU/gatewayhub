package unified

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type nginxToken struct {
	text string
	kind byte // 'w' word, '{', '}', ';'
	line int
}

type nginxNode struct {
	Directive string
	Args      []string
	Children  []*nginxNode
	Line      int
}

// lexNginx 把 nginx.conf 切成词法单元，正确处理引号、注释、转义与花括号。
func lexNginx(src string) ([]nginxToken, error) {
	var toks []nginxToken
	line := 1
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if c == '\n' {
			line++
			i++
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if c == '#' {
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '{' || c == '}' || c == ';' {
			toks = append(toks, nginxToken{kind: c, text: string(c), line: line})
			i++
			continue
		}
		var b strings.Builder
		for i < n {
			c = src[i]
			if c == '\n' || c == ' ' || c == '\t' || c == '\r' || c == '#' || c == '{' || c == '}' || c == ';' {
				break
			}
			if c == '"' || c == '\'' {
				quote := c
				i++
				for i < n && src[i] != quote {
					if src[i] == '\\' && i+1 < n {
						i++
						b.WriteByte(src[i])
						i++
						continue
					}
					if src[i] == '\n' {
						line++
					}
					b.WriteByte(src[i])
					i++
				}
				if i < n && src[i] == quote {
					i++
				}
				continue
			}
			if c == '\\' && i+1 < n {
				i++
				b.WriteByte(src[i])
				i++
				continue
			}
			b.WriteByte(c)
			i++
		}
		if b.Len() > 0 {
			toks = append(toks, nginxToken{kind: 'w', text: b.String(), line: line})
		}
	}
	return toks, nil
}

func parseNginxNodes(toks []nginxToken, pos *int, block bool) ([]*nginxNode, error) {
	var out []*nginxNode
	for *pos < len(toks) {
		t := toks[*pos]
		if block && t.kind == '}' {
			return out, nil
		}
		if t.kind == '}' {
			return nil, &ParseError{Message: "多余的右花括号 }", Line: t.line}
		}
		if t.kind != 'w' {
			return nil, &ParseError{Message: "意外的符号 " + t.text, Line: t.line}
		}
		node := &nginxNode{Directive: t.text, Line: t.line}
		*pos++
		for *pos < len(toks) && toks[*pos].kind == 'w' {
			node.Args = append(node.Args, toks[*pos].text)
			*pos++
		}
		if *pos >= len(toks) {
			return nil, &ParseError{Message: "指令 " + node.Directive + " 缺少结尾 ; 或 {", Line: node.Line}
		}
		switch toks[*pos].kind {
		case ';':
			*pos++
		case '{':
			*pos++
			children, err := parseNginxNodes(toks, pos, true)
			if err != nil {
				return nil, err
			}
			node.Children = children
			if *pos >= len(toks) || toks[*pos].kind != '}' {
				return nil, &ParseError{Message: "指令 " + node.Directive + " 的块未闭合", Line: node.Line}
			}
			*pos++
		}
		out = append(out, node)
	}
	if block {
		return nil, &ParseError{Message: "块缺少闭合的 }"}
	}
	return out, nil
}

// ParseNginx 把 nginx.conf 翻译成统一配置。
func ParseNginx(src string) (Profile, ParseReport, error) {
	toks, err := lexNginx(src)
	if err != nil {
		return Profile{}, ParseReport{}, err
	}
	pos := 0
	root, err := parseNginxNodes(toks, &pos, false)
	if err != nil {
		return Profile{}, ParseReport{}, err
	}

	p := Profile{Version: "1", Name: "从 nginx.conf 导入"}
	rep := ParseReport{Format: "nginx"}
	seenSup := map[string]bool{}
	seenUns := map[string]bool{}
	support := func(d string) {
		if !seenSup[d] {
			seenSup[d] = true
			rep.Supported = append(rep.Supported, d)
		}
	}
	unsupported := func(d string, line int) {
		key := d
		if !seenUns[key] {
			seenUns[key] = true
			rep.Unsupported = append(rep.Unsupported, fmt.Sprintf("%s（第 %d 行）", d, line))
		}
	}

	// 收集 http{} 下的节点（也兼容直接贴 server{} / upstream{} 片段）
	var httpNodes []*nginxNode
	for _, n := range root {
		switch n.Directive {
		case "http":
			httpNodes = append(httpNodes, n.Children...)
		case "events", "worker_processes", "pid", "error_log", "user", "daemon", "worker_connections":
			if n.Directive == "error_log" && len(n.Args) > 0 {
				p.Globals.ErrorLog = n.Args[0]
			}
			support(n.Directive)
		case "stream":
			unsupported("stream（TCP/UDP 四层代理暂不支持）", n.Line)
		default:
			httpNodes = append(httpNodes, n)
		}
	}

	upstreams := map[string]*Upstream{}
	zoneRates := map[string]string{}
	var servers []*nginxNode
	var globalBodyLimit string

	for _, n := range httpNodes {
		switch n.Directive {
		case "upstream":
			if len(n.Args) == 0 {
				continue
			}
			u := &Upstream{Name: strings.Trim(n.Args[0], `"'`), Strategy: "round_robin"}
			for _, c := range n.Children {
				switch c.Directive {
				case "server":
					if len(c.Args) == 0 {
						continue
					}
					addr := normalizeUpstreamURL(c.Args[0])
					s := UpstreamServer{URL: addr}
					for _, kv := range c.Args[1:] {
						k, v, _ := strings.Cut(kv, "=")
						switch k {
						case "weight":
							s.Weight, _ = strconv.Atoi(v)
						case "backup":
							s.Backup = true
						case "down":
							s.Down = true
						case "max_fails":
							s.MaxFails, _ = strconv.Atoi(v)
						case "fail_timeout":
							s.FailTimeout = v
						}
					}
					u.Servers = append(u.Servers, s)
				case "least_conn":
					u.Strategy = "least_conn"
				case "ip_hash":
					u.Strategy = "ip_hash"
				case "hash":
					u.Strategy = "ip_hash"
				case "keepalive":
					if len(c.Args) > 0 {
						u.KeepAlive, _ = strconv.Atoi(c.Args[0])
					}
				case "server_name", "check", "health_check":
					if c.Directive == "health_check" {
						hc := &HealthCheck{}
						for _, kv := range c.Args {
							k, v, _ := strings.Cut(kv, "=")
							switch k {
							case "uri", "path":
								hc.Path = v
							case "interval":
								hc.Interval = v
							case "fails":
								hc.UnhealthyThreshold, _ = strconv.Atoi(v)
							case "passes":
								hc.HealthyThreshold, _ = strconv.Atoi(v)
							}
						}
						u.HealthCheck = hc
					}
				default:
					unsupported("upstream."+c.Directive, c.Line)
				}
			}
			upstreams[u.Name] = u
			p.Upstreams = append(p.Upstreams, *u)
			support("upstream")
		case "server":
			servers = append(servers, n)
			support("server")
		case "limit_req_zone":
			// limit_req_zone $binary_remote_addr zone=one:10m rate=10r/s;
			zone, rate := "", ""
			for _, a := range n.Args {
				if strings.HasPrefix(a, "zone=") {
					z := strings.TrimPrefix(a, "zone=")
					zone = strings.SplitN(z, ":", 2)[0]
				}
				if strings.HasPrefix(a, "rate=") {
					rate = strings.TrimPrefix(a, "rate=")
				}
			}
			if zone != "" {
				zoneRates[zone] = rate
			}
			support("limit_req_zone")
		case "gzip":
			if len(n.Args) > 0 && n.Args[0] == "on" {
				p.Globals.Gzip = true
			}
			support("gzip")
		case "client_max_body_size":
			if len(n.Args) > 0 {
				p.Globals.ClientMaxBodySize = n.Args[0]
				globalBodyLimit = n.Args[0]
			}
			support("client_max_body_size")
		case "keepalive_timeout":
			if len(n.Args) > 0 {
				p.Globals.KeepAliveTimeout = n.Args[0]
			}
			support("keepalive_timeout")
		case "access_log":
			if len(n.Args) > 0 {
				p.Globals.AccessLog = n.Args[0]
			}
			support("access_log")
		case "error_log":
			if len(n.Args) > 0 {
				p.Globals.ErrorLog = n.Args[0]
			}
			support("error_log")
		case "include", "map", "geo", "types", "default_type", "sendfile", "tcp_nopush", "tcp_nodelay", "gzip_types", "server_tokens", "resolver", "ssl_protocols", "ssl_ciphers", "log_format":
			support(n.Directive)
		default:
			unsupported(n.Directive, n.Line)
		}
	}

	for _, sn := range servers {
		site := Site{Name: "server", Rules: []Rule{}}
		siteTLS := false
		for _, n := range sn.Children {
			switch n.Directive {
			case "listen":
				addr, tls := parseNginxListen(n.Args)
				if site.Listen == "" {
					site.Listen = addr
				}
				if tls {
					siteTLS = true
				}
				support("listen")
			case "server_name":
				for _, h := range n.Args {
					if h != "_" && h != "" {
						site.Hosts = append(site.Hosts, h)
					}
				}
				support("server_name")
			case "ssl_certificate":
				if len(n.Args) > 0 {
					if site.TLS == nil {
						site.TLS = &TLSConfig{}
					}
					site.TLS.Enabled = true
					site.TLS.CertFile = n.Args[0]
				}
				support("ssl_certificate")
			case "ssl_certificate_key":
				if len(n.Args) > 0 {
					if site.TLS == nil {
						site.TLS = &TLSConfig{}
					}
					site.TLS.Enabled = true
					site.TLS.KeyFile = n.Args[0]
				}
				support("ssl_certificate_key")
			case "root":
				if len(n.Args) > 0 {
					site.Root = n.Args[0]
				}
				support("root")
			case "index":
				site.Index = append(site.Index, n.Args...)
				support("index")
			case "location":
				var created []Middleware
				r, mws := translateNginxLocation(n, upstreams, zoneRates, globalBodyLimit, &rep.Warnings, &created)
				p.Middlewares = append(p.Middlewares, created...)
				site.Rules = append(site.Rules, r)
				site.Middlewares = appendUnique(site.Middlewares, mws...)
				support("location")
			case "return", "rewrite", "try_files", "error_page":
				var created []Middleware
				r := Rule{Match: MatchRule{Type: "prefix", Path: "/"}, Action: ActionProxy}
				mws := applyNginxDirective(&r, n, upstreams, zoneRates, globalBodyLimit, &rep.Warnings, &created)
				p.Middlewares = append(p.Middlewares, created...)
				if r.Action != ActionProxy || len(r.TryFiles) > 0 || r.Rewrite != nil {
					r.Action = inferAction(r)
					site.Rules = append(site.Rules, r)
					site.Middlewares = appendUnique(site.Middlewares, mws...)
				}
				support(n.Directive)
			case "allow", "deny":
				// server 级黑白名单挂到站点默认规则上
				mw := nginxACLFromNodes(sn.Children)
				if mw != nil {
					mw.Name = uniqueMiddlewareName(p.Middlewares, mw.Name)
					p.Middlewares = append(p.Middlewares, *mw)
					site.Middlewares = appendUnique(site.Middlewares, mw.Name)
				}
				support("allow/deny")
			case "limit_req":
				if mw := nginxRateLimit(n, zoneRates); mw != nil {
					mw.Name = uniqueMiddlewareName(p.Middlewares, mw.Name)
					p.Middlewares = append(p.Middlewares, *mw)
					site.Middlewares = appendUnique(site.Middlewares, mw.Name)
				}
				support("limit_req")
			case "auth_basic":
				if mw := nginxBasicAuth(n, sn.Children); mw != nil {
					mw.Name = uniqueMiddlewareName(p.Middlewares, mw.Name)
					p.Middlewares = append(p.Middlewares, *mw)
					site.Middlewares = appendUnique(site.Middlewares, mw.Name)
				}
				support("auth_basic")
			case "client_max_body_size":
				if len(n.Args) > 0 {
					mw := Middleware{Name: uniqueMiddlewareName(p.Middlewares, "body-limit"), Type: "body_limit", MaxBody: n.Args[0]}
					p.Middlewares = append(p.Middlewares, mw)
					site.Middlewares = appendUnique(site.Middlewares, mw.Name)
				}
				support("client_max_body_size")
			case "add_header":
				if len(n.Args) >= 2 {
					base := siteRulesOrNew(&site)
					if base.Headers == nil {
						base.Headers = &HeaderOps{}
					}
					if base.Headers.Response == nil {
						base.Headers.Response = map[string]string{}
					}
					base.Headers.Response[n.Args[0]] = strings.Join(n.Args[1:], " ")
				}
				support("add_header")
			case "include", "if", "set", "access_log", "gzip", "expires", "proxy_set_header", "proxy_read_timeout":
				support(n.Directive)
			default:
				unsupported("server."+n.Directive, n.Line)
			}
		}
		if siteTLS && site.TLS == nil {
			site.TLS = &TLSConfig{Enabled: true}
		}
		if len(site.Hosts) > 0 {
			site.Name = strings.Join(site.Hosts, ", ")
		} else {
			site.Name = "catch-all"
		}
		p.Sites = append(p.Sites, site)
	}
	rep.Warnings = uniqStrings(rep.Warnings)
	return p, rep, nil
}

func siteRulesOrNew(s *Site) *Rule {
	if len(s.Rules) == 0 {
		s.Rules = []Rule{{Match: MatchRule{Type: "prefix", Path: "/"}, Action: ActionProxy}}
	}
	return &s.Rules[len(s.Rules)-1]
}

func translateNginxLocation(n *nginxNode, upstreams map[string]*Upstream, zones map[string]string, bodyLimit string, warnings *[]string, created *[]Middleware) (Rule, []string) {
	r := Rule{Name: n.Directive + " " + strings.Join(n.Args, " ")}
	if len(n.Args) > 0 {
		mod := n.Args[0]
		path := ""
		if len(n.Args) > 1 {
			path = n.Args[1]
		}
		switch mod {
		case "=":
			r.Match.Type, r.Match.Path = "exact", path
		case "~", "~*":
			r.Match.Type, r.Match.Path = "regex", path
			if mod == "~*" {
				r.Match.Path = "(?i)" + path
			}
		case "^~":
			r.Match.Type, r.Match.Path, r.Priority = "prefix", path, 1
		case "@":
			r.Match.Type, r.Match.Path = "all", "/"
		default:
			r.Match.Type, r.Match.Path = "prefix", mod
		}
	} else {
		r.Match.Type, r.Match.Path = "prefix", "/"
	}
	var mws []string
	for _, c := range n.Children {
		mws = appendUnique(mws, applyNginxDirective(&r, c, upstreams, zones, bodyLimit, warnings, created)...)
	}
	r.Action = inferAction(r)
	return r, mws
}

func inferAction(r Rule) string {
	if r.Action == ActionRedirect || r.Action == ActionDeny || r.Action == ActionRespond || r.Action == ActionStatic {
		return r.Action
	}
	if r.Redirect != nil {
		return ActionRedirect
	}
	if r.Status >= 400 || len(r.TryFiles) > 0 || r.Root != "" {
		return ActionStatic
	}
	return ActionProxy
}

// applyNginxDirective 把单条 location 内指令映射到 Rule，返回需要挂到 Rule 的中间件名。
func applyNginxDirective(r *Rule, n *nginxNode, upstreams map[string]*Upstream, zones map[string]string, bodyLimit string, warnings *[]string, created *[]Middleware) []string {
	var mws []string
	switch n.Directive {
	case "proxy_pass":
		if len(n.Args) == 0 {
			break
		}
		raw := n.Args[0]
		if strings.Contains(raw, "$") {
			*warnings = append(*warnings, "nginx proxy_pass 含变量 "+raw+"：无法静态翻译，请手动配置上游")
			break
		}
		u, err := parseURL(raw)
		if err != nil {
			*warnings = append(*warnings, "无法解析 proxy_pass "+raw)
			break
		}
		// 上游名匹配：http://backend -> upstream "backend"
		if u.Name != "" && upstreams[u.Name] != nil {
			r.Upstream = u.Name
		} else {
			r.Upstream = u.Name
			r.Target = u.Base
		}
		if u.Path != "" && u.Path != "/" {
			strip := r.Match.Path
			if r.Match.Type == "prefix" && strip != "" && strip != "/" {
				r.Rewrite = &PathRewrite{StripPrefix: strip, Prefix: u.Path}
			} else {
				r.Rewrite = &PathRewrite{Prefix: u.Path}
			}
		}
	case "proxy_set_header":
		if len(n.Args) >= 2 {
			if r.Headers == nil {
				r.Headers = &HeaderOps{}
			}
			if r.Headers.Request == nil {
				r.Headers.Request = map[string]string{}
			}
			r.Headers.Request[n.Args[0]] = strings.Join(n.Args[1:], " ")
		}
	case "proxy_hide_header", "proxy_ignore_headers":
		if len(n.Args) > 0 {
			if r.Headers == nil {
				r.Headers = &HeaderOps{}
			}
			r.Headers.ResponseRemove = append(r.Headers.ResponseRemove, n.Args...)
		}
	case "add_header":
		if len(n.Args) >= 2 {
			if r.Headers == nil {
				r.Headers = &HeaderOps{}
			}
			if r.Headers.Response == nil {
				r.Headers.Response = map[string]string{}
			}
			r.Headers.Response[n.Args[0]] = strings.Join(n.Args[1:], " ")
		}
	case "expires":
		if len(n.Args) > 0 {
			if r.Headers == nil {
				r.Headers = &HeaderOps{}
			}
			if r.Headers.Response == nil {
				r.Headers.Response = map[string]string{}
			}
			if n.Args[0] == "off" {
				r.Headers.Response["Cache-Control"] = "no-cache"
			} else if d, err := ParseDuration(n.Args[0]); err == nil {
				r.Headers.Response["Cache-Control"] = fmt.Sprintf("public, max-age=%d", int(d.Seconds()))
			}
		}
	case "proxy_read_timeout", "proxy_connect_timeout", "proxy_send_timeout":
		if len(n.Args) > 0 {
			r.Timeout = n.Args[0]
		}
	case "proxy_ssl_verify":
		if len(n.Args) > 0 && n.Args[0] == "off" {
			r.TLSSkipVerify = true
		}
	case "proxy_http_version", "upgrade":
		r.WebSocket = true
	case "return":
		if len(n.Args) >= 2 {
			code, _ := strconv.Atoi(n.Args[0])
			switch {
			case code >= 300 && code < 400:
				r.Action = ActionRedirect
				r.Status = code
				r.Redirect = &Redirect{URL: strings.Join(n.Args[1:], " "), Code: code}
			case code >= 400:
				r.Action = ActionDeny
				r.Status = code
			default:
				r.Action = ActionRespond
				r.Status = code
				r.Body = strings.Join(n.Args[1:], " ")
			}
		} else if len(n.Args) == 1 {
			code, _ := strconv.Atoi(n.Args[0])
			r.Action = ActionDeny
			r.Status = code
		}
	case "rewrite":
		if len(n.Args) >= 2 {
			r.Rewrite = &PathRewrite{Pattern: n.Args[0], Replace: n.Args[1]}
			flag := ""
			if len(n.Args) > 2 {
				flag = n.Args[2]
			}
			if flag == "permanent" || flag == "redirect" || flag == "301" || flag == "302" {
				code := 302
				if flag == "permanent" || flag == "301" {
					code = 301
				}
				r.Action = ActionRedirect
				r.Status = code
				r.Redirect = &Redirect{URL: n.Args[1], Code: code, Regex: true}
			} else {
				r.Rewrite.Last = flag == "last"
			}
		}
	case "try_files":
		r.TryFiles = append(r.TryFiles, n.Args...)
	case "root":
		if len(n.Args) > 0 {
			r.Root = n.Args[0]
			r.Action = ActionStatic
		}
	case "index":
		r.Index = append(r.Index, n.Args...)
	case "alias":
		if len(n.Args) > 0 {
			r.Root = n.Args[0]
			r.Action = ActionStatic
		}
	case "client_max_body_size":
		if len(n.Args) > 0 {
			base := "body-limit-" + strings.ReplaceAll(strings.Trim(r.Match.Path, "/"), "/", "-")
			if base == "body-limit-" {
				base = "body-limit-root"
			}
			mw := Middleware{Name: uniqueMiddlewareName(*created, base), Type: "body_limit", MaxBody: n.Args[0]}
			*created = append(*created, mw)
			mws = append(mws, mw.Name)
		}
	}
	return mws
}

func nginxACLFromNodes(nodes []*nginxNode) *Middleware {
	mw := &Middleware{Name: "nginx-acl"}
	for _, n := range nodes {
		if n.Directive != "allow" && n.Directive != "deny" {
			continue
		}
		if len(n.Args) == 0 {
			continue
		}
		cidr := n.Args[0]
		if n.Directive == "allow" && cidr == "all" {
			mw.Type = "ip_allow"
		} else if n.Directive == "deny" && cidr == "all" {
			mw.Type = "ip_deny"
		}
		mw.CIDRs = append(mw.CIDRs, cidr)
	}
	if len(mw.CIDRs) == 0 {
		return nil
	}
	if mw.Type == "" {
		mw.Type = "ip_allow"
	}
	return mw
}

func nginxRateLimit(n *nginxNode, zones map[string]string) *Middleware {
	zone := ""
	burst := 5
	for _, a := range n.Args {
		if strings.HasPrefix(a, "zone=") {
			zone = strings.TrimPrefix(a, "zone=")
		}
		if strings.HasPrefix(a, "burst=") {
			burst, _ = strconv.Atoi(strings.TrimPrefix(a, "burst="))
		}
	}
	return &Middleware{
		Name: "rate-limit-" + firstNonEmpty(zone, "default"),
		Type: "rate_limit",
		Rate: zones[zone],
		Burst: burst,
		Key:  "ip",
	}
}

func nginxBasicAuth(n *nginxNode, siblings []*nginxNode) *Middleware {
	realm := ""
	if len(n.Args) > 0 {
		realm = strings.Trim(n.Args[0], `"'`)
	}
	file := ""
	for _, s := range siblings {
		if s.Directive == "auth_basic_user_file" && len(s.Args) > 0 {
			file = s.Args[0]
		}
	}
	mw := &Middleware{Name: "basic-auth", Type: "basic_auth", Realm: realm, Users: map[string]string{}}
	if file != "" {
		if users, err := readHtpasswd(file); err == nil {
			mw.Users = users
		}
	}
	return mw
}

func readHtpasswd(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, p, ok := strings.Cut(line, ":")
		if ok {
			out[u] = p
		}
	}
	return out, nil
}

type parsedProxyURL struct {
	Name string // upstream 名称（无路径且无域名点号时取主机名）
	Base string // 完整 http(s)://host:port
	Path string // 路径部分
}

func parseRawURL(raw string) (*url.URL, error) {
	return url.Parse(raw)
}

func uniqueMiddlewareName(existing []Middleware, base string) string {
	used := map[string]bool{}
	for _, m := range existing {
		used[m.Name] = true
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

func parseURL(raw string) (parsedProxyURL, error) {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := parseRawURL(raw)
	if err != nil {
		return parsedProxyURL{}, err
	}
	base := u.Scheme + "://" + u.Host
	name := u.Host
	// http://backend 视为 upstream 名称（nginx 常见写法）
	if u.Path == "" || u.Path == "/" {
		if !strings.Contains(u.Host, ".") && !strings.Contains(u.Host, ":") {
			name = u.Host
		} else {
			name = ""
		}
	}
	return parsedProxyURL{Name: name, Base: base, Path: strings.TrimSuffix(u.Path, "/")}, nil
}

func normalizeUpstreamURL(addr string) string {
	if strings.Contains(addr, "://") {
		return addr
	}
	if strings.HasPrefix(addr, "unix:") {
		return "http://" + addr
	}
	return "http://" + addr
}

func parseNginxListen(args []string) (string, bool) {
	if len(args) == 0 {
		return ":80", false
	}
	addr := args[0]
	tls := false
	for _, a := range args[1:] {
		if a == "ssl" || a == "http2" && strings.Contains(strings.Join(args, " "), "ssl") {
			tls = true
		}
	}
	if strings.HasPrefix(addr, "unix:") {
		return ":80", tls
	}
	if !strings.Contains(addr, ":") {
		return ":" + addr, tls
	}
	// 0.0.0.0:80 / [::]:443 / *:8080
	idx := strings.LastIndex(addr, ":")
	host := strings.Trim(addr[:idx], "[]")
	if host == "" || host == "*" || host == "0.0.0.0" || host == "::" {
		return addr[idx:], tls
	}
	return ":" + addr[idx+1:], tls
}

func appendUnique(dst []string, vals ...string) []string {
	for _, v := range vals {
		if v == "" {
			continue
		}
		found := false
		for _, d := range dst {
			if d == v {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, v)
		}
	}
	return dst
}
