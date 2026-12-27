package unified

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"
)

// ParseTraefik 支持 Traefik 动态配置 YAML / TOML / JSON 以及 Docker Compose labels。
func ParseTraefik(src string) (Profile, ParseReport, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return Profile{}, ParseReport{}, &ParseError{Message: "空的 Traefik 配置"}
	}
	var root map[string]any
	var err error
	isLabels := strings.Contains(src, "traefik.http.") || strings.Contains(src, "traefik.tcp.")
	switch {
	case isLabels:
		root = traefikLabelsToMap(src)
	case strings.HasPrefix(src, "{"):
		err = json.Unmarshal([]byte(src), &root)
	case strings.HasPrefix(src, "[") && !strings.HasPrefix(src, "[{"):
		err = toml.Unmarshal([]byte(src), &root)
	default:
		err = yaml.Unmarshal([]byte(src), &root)
	}
	if err != nil {
		return Profile{}, ParseReport{}, &ParseError{Message: "解析 Traefik 配置失败: " + err.Error()}
	}

	p := Profile{Version: "1", Name: "从 Traefik 导入"}
	rep := ParseReport{Format: "traefik"}
	seenSup, seenUns := map[string]bool{}, map[string]bool{}
	support := func(d string) {
		if !seenSup[d] {
			seenSup[d] = true
			rep.Supported = append(rep.Supported, d)
		}
	}
	unsupported := func(d string) {
		if !seenUns[d] {
			seenUns[d] = true
			rep.Unsupported = append(rep.Unsupported, d)
		}
	}

	// entryPoints
	if eps := ciMap(root, "entrypoints"); eps != nil {
		for name, raw := range eps {
			em, _ := raw.(map[string]any)
			addr := ciString(em, "address")
			if addr == "" {
				addr = ":" + name
			}
			p.Globals.EntryPoints = append(p.Globals.EntryPoints, EntryPoint{Name: name, Address: addr, TLS: ciBool(em, "tls")})
		}
		sort.Slice(p.Globals.EntryPoints, func(i, j int) bool { return p.Globals.EntryPoints[i].Name < p.Globals.EntryPoints[j].Name })
		support("entryPoints")
	}

	http := ciMap(root, "http")
	if http == nil {
		return p, rep, nil
	}

	// services -> upstreams
	services := ciMap(http, "services")
	upstreamNames := map[string]string{}
	for name, raw := range services {
		sm, _ := raw.(map[string]any)
		lb := ciMap(sm, "loadbalancer")
		if lb == nil {
			lb = ciMap(sm, "serversloadbalancer")
		}
		if lb == nil {
			unsupported("service." + name + "（非 loadBalancer 类型）")
			continue
		}
		u := Upstream{Name: name, Strategy: "round_robin", PassHost: "origin"}
		if ciBool(lb, "passhostheader") {
			u.PassHost = "origin"
		}
		serverNodes := ciSlice(lb, "servers")
		// Docker label 形式：loadbalancer.server.url / .port（单数）
		if len(serverNodes) == 0 && ciMap(lb, "server") != nil {
			serverNodes = []any{ciMap(lb, "server")}
		}
		for _, rawSrv := range serverNodes {
			srv, _ := rawSrv.(map[string]any)
			url := ciString(srv, "url")
			if url == "" {
				host, port := ciString(srv, "host"), ciString(srv, "port")
				if host == "" {
					host = "127.0.0.1"
				}
				if port == "" {
					port = "80"
				}
				url = "http://" + host + ":" + port
			}
			if !strings.Contains(url, "://") {
				url = "http://" + url
			}
			s := UpstreamServer{URL: url, Weight: ciInt(srv, "weight")}
			u.Servers = append(u.Servers, s)
		}
		if sticky := ciMap(lb, "sticky"); sticky != nil {
			u.Strategy = "ip_hash"
		}
		if hc := ciMap(lb, "healthcheck"); hc != nil {
			u.HealthCheck = &HealthCheck{
				Path:               ciString(hc, "path"),
				Interval:           ciString(hc, "interval"),
				Timeout:            ciString(hc, "timeout"),
				Method:             ciString(hc, "method"),
				UnhealthyThreshold: ciInt(hc, "unhealthythreshold"),
				HealthyThreshold:   ciInt(hc, "healthythreshold"),
			}
		}
		p.Upstreams = append(p.Upstreams, u)
		upstreamNames[name] = name
		support("services.loadBalancer")
	}
	sort.Slice(p.Upstreams, func(i, j int) bool { return p.Upstreams[i].Name < p.Upstreams[j].Name })

	// middlewares
	mws := map[string]Middleware{}
	for name, raw := range ciMap(http, "middlewares") {
		mm, _ := raw.(map[string]any)
		mw := traefikMiddleware(name, mm, &p, &rep, support, unsupported)
		if mw != nil {
			mws[name] = *mw
		}
	}
	mwNames := make([]string, 0, len(mws))
	for k := range mws {
		mwNames = append(mwNames, k)
	}
	sort.Strings(mwNames)
	for _, k := range mwNames {
		p.Middlewares = append(p.Middlewares, mws[k])
	}

	// routers -> sites（按监听端口 + Host 分组，同站的多个 router 合并为多条规则）
	type siteKey struct {
		listen string
		hosts  string
	}
	grouped := map[siteKey]*Site{}
	var keys []siteKey
	for name, raw := range ciMap(http, "routers") {
		rm, _ := raw.(map[string]any)
		ruleExpr := ciString(rm, "rule")
		match := parseTraefikRule(ruleExpr)
		listen := ""
		if eps := ciSlice(rm, "entrypoints"); len(eps) > 0 {
			epName := fmt.Sprint(eps[0])
			for _, ep := range p.Globals.EntryPoints {
				if ep.Name == epName {
					listen = ep.Address
				}
			}
			if listen == "" {
				listen = ":" + epName
			}
		}
		hosts := append([]string{}, match.Hosts...)
		hosts = append(hosts, match.HostsRegexp...)
		hosts = uniqStrings(hosts)
		sort.Strings(hosts)
		k := siteKey{listen: listen, hosts: strings.Join(hosts, ",")}
		site, ok := grouped[k]
		if !ok {
			title := strings.Join(hosts, ", ")
			if title == "" {
				title = "catch-all"
			}
			site = &Site{Name: title, Listen: listen, Hosts: hosts}
			grouped[k] = site
			keys = append(keys, k)
		}
		r := Rule{
			Name:        "router:" + name,
			Match:       match.Match,
			Action:      ActionProxy,
			Upstream:    ciString(rm, "service"),
			Priority:    ciInt(rm, "priority"),
			Middlewares: ciStrings(rm, "middlewares"),
		}
		if tlsCfg := ciMap(rm, "tls"); tlsCfg != nil || ciBool(rm, "tls") {
			t := &TLSConfig{Enabled: true}
			if tlsCfg != nil {
				t.CertFile = ciString(tlsCfg, "certfile")
				t.KeyFile = ciString(tlsCfg, "keyfile")
				if ciString(tlsCfg, "certresolver") != "" && t.CertFile == "" {
					t.Auto = true
					rep.Warnings = append(rep.Warnings, "Traefik certResolver 依赖 ACME；离线模式不会私自申请证书，请配置 cert_file/key_file")
				}
			}
			site.TLS = t
		}
		site.Rules = append(site.Rules, r)
		support("routers")
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].hosts < keys[j].hosts })
	for _, k := range keys {
		p.Sites = append(p.Sites, *grouped[k])
	}

	rep.Warnings = uniqStrings(rep.Warnings)
	return p, rep, nil
}

// traefikMiddleware 翻译一个 Traefik 中间件定义，可能同时改写规则（stripPrefix/redirect 等）
func traefikMiddleware(name string, mm map[string]any, p *Profile, rep *ParseReport, support, unsupported func(string)) *Middleware {
	mw := &Middleware{Name: name}
	switch {
	case ciMap(mm, "basicauth") != nil:
		ba := ciMap(mm, "basicauth")
		mw.Type = "basic_auth"
		mw.Realm = ciString(ba, "realm")
		mw.Users = map[string]string{}
		for _, u := range ciStrings(ba, "users") {
			if user, pass, ok := strings.Cut(u, ":"); ok {
				mw.Users[user] = pass
			}
		}
		support("middlewares.basicAuth")
	case ciMap(mm, "ratelimit") != nil:
		rl := ciMap(mm, "ratelimit")
		mw.Type = "rate_limit"
		mw.Rate = fmt.Sprintf("%.4fr/s", ciFloat(rl, "average"))
		mw.Burst = ciInt(rl, "burst")
		if ciMap(rl, "sourcecriterion") != nil {
			mw.Key = "ip"
		}
		support("middlewares.rateLimit")
	case ciMap(mm, "ipallowlist") != nil || ciMap(mm, "ipwhitelist") != nil:
		cfg := ciMap(mm, "ipallowlist")
		if cfg == nil {
			cfg = ciMap(mm, "ipwhitelist")
		}
		mw.Type = "ip_allow"
		mw.CIDRs = ciStrings(cfg, "sourcerange")
		support("middlewares.ipAllowList")
	case ciMap(mm, "ipdenylist") != nil || ciMap(mm, "ipblacklist") != nil:
		cfg := ciMap(mm, "ipdenylist")
		if cfg == nil {
			cfg = ciMap(mm, "ipblacklist")
		}
		mw.Type = "ip_deny"
		mw.CIDRs = ciStrings(cfg, "sourcerange")
		support("middlewares.ipDenyList")
	case ciMap(mm, "headers") != nil:
		h := ciMap(mm, "headers")
		mw.Type = "headers"
		mw.Headers = &HeaderOps{Request: map[string]string{}, Response: map[string]string{}}
		for k, v := range ciMap(h, "customrequestheaders") {
			mw.Headers.Request[k] = fmt.Sprint(v)
		}
		for k, v := range ciMap(h, "customresponseheaders") {
			mw.Headers.Response[k] = fmt.Sprint(v)
		}
		if f := ciMap(h, "framesoptions"); f != nil {
			mw.Headers.Response["X-Frame-Options"] = ciString(f, "deny")
		}
		support("middlewares.headers")
	case ciMap(mm, "compress") != nil:
		mw.Type = "gzip"
		p.Globals.Gzip = true
		support("middlewares.compress")
	case ciMap(mm, "buffering") != nil:
		b := ciMap(mm, "buffering")
		mw.Type = "body_limit"
		if n := ciInt(b, "maxrequestbodybytes"); n > 0 {
			mw.MaxBody = strconv.Itoa(n)
		}
		support("middlewares.buffering")
	case ciMap(mm, "stripprefix") != nil:
		sp := ciMap(mm, "stripprefix")
		prefixes := ciStrings(sp, "prefixes")
		if len(prefixes) > 0 {
			repl := &PathRewrite{StripPrefix: prefixes[0]}
			applyRewriteToRouters(p, name, repl)
		}
		support("middlewares.stripPrefix")
	case ciMap(mm, "addprefix") != nil:
		repl := &PathRewrite{Prefix: ciString(ciMap(mm, "addprefix"), "prefix")}
		applyRewriteToRouters(p, name, repl)
		support("middlewares.addPrefix")
	case ciMap(mm, "replacepath") != nil:
		repl := &PathRewrite{Prefix: ciString(ciMap(mm, "replacepath"), "path")}
		applyRewriteToRouters(p, name, repl)
		support("middlewares.replacePath")
	case ciMap(mm, "replacepathregex") != nil:
		rp := ciMap(mm, "replacepathregex")
		repl := &PathRewrite{Pattern: ciString(rp, "regex"), Replace: ciString(rp, "replacement")}
		applyRewriteToRouters(p, name, repl)
		support("middlewares.replacePathRegex")
	case ciMap(mm, "redirectscheme") != nil:
		rs := ciMap(mm, "redirectscheme")
		code := 302
		if ciBool(rs, "permanent") {
			code = 301
		}
		applyRedirectToRouters(p, name, &Redirect{URL: ciString(rs, "scheme") + "://{host}{path}", Code: code, KeepPath: true})
		support("middlewares.redirectScheme")
	case ciMap(mm, "redirectregex") != nil:
		rr := ciMap(mm, "redirectregex")
		code := 302
		if ciBool(rr, "permanent") {
			code = 301
		}
		applyRedirectToRouters(p, name, &Redirect{URL: ciString(rr, "replacement"), Code: code, Regex: true})
		support("middlewares.redirectRegex")
	case ciMap(mm, "chain") != nil:
		rep.Warnings = append(rep.Warnings, "Traefik chain 中间件 "+name+" 已展开为独立中间件，请按需引用")
		support("middlewares.chain")
	default:
		for k := range mm {
			unsupported("middlewares." + k)
		}
		return nil
	}
	return mw
}

func applyRewriteToRouters(p *Profile, mwName string, repl *PathRewrite) {
	for i := range p.Sites {
		for j := range p.Sites[i].Rules {
			r := &p.Sites[i].Rules[j]
			if r.Name == "router:"+mwName || contains(r.Middlewares, mwName) {
				r.Rewrite = repl
				r.Middlewares = removeString(r.Middlewares, mwName)
			}
		}
	}
}

func applyRedirectToRouters(p *Profile, mwName string, red *Redirect) {
	for i := range p.Sites {
		for j := range p.Sites[i].Rules {
			r := &p.Sites[i].Rules[j]
			if r.Name == "router:"+mwName || contains(r.Middlewares, mwName) {
				r.Action = ActionRedirect
				r.Redirect = red
				r.Status = red.Code
				r.Middlewares = removeString(r.Middlewares, mwName)
			}
		}
	}
}

func removeString(list []string, s string) []string {
	out := make([]string, 0, len(list))
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}

type traefikMatch struct {
	Match        MatchRule
	Hosts        []string
	HostsRegexp  []string
}

var traefikFuncRe = regexp.MustCompile(`([A-Za-z0-9_]+)\s*\(([^)]*)\)`)

// parseTraefikRule 解析 Traefik 路由规则表达式（支持 Host/PathPrefix/Path/PathRegexp/Method/Headers/Query/ClientIP）。
func parseTraefikRule(expr string) traefikMatch {
	m := MatchRule{Type: "prefix", Path: "/"}
	out := traefikMatch{}
	// 按 && 拆分（简化：不支持 || 与括号嵌套）
	parts := strings.Split(expr, "&&")
	for _, part := range parts {
		for _, fn := range traefikFuncRe.FindAllStringSubmatch(part, -1) {
			name := strings.ToLower(fn[1])
			rawArgs := splitTraefikArgs(fn[2])
			switch name {
			case "host", "hostregexp":
				for _, a := range rawArgs {
					a = strings.Trim(a, "`\"'")
					if a == "" {
						continue
					}
					if name == "hostregexp" {
						out.HostsRegexp = append(out.HostsRegexp, a)
						m.Hosts = append(m.Hosts, a)
					} else {
						out.Hosts = append(out.Hosts, a)
						m.Hosts = append(m.Hosts, a)
					}
				}
			case "pathprefix", "path", "pathregexp":
				if len(rawArgs) > 0 {
					path := strings.Trim(rawArgs[0], "`\"'")
					m.Path = path
					switch name {
					case "pathprefix":
						m.Type = "prefix"
					case "path":
						m.Type = "exact"
					case "pathregexp":
						m.Type = "regex"
					}
				}
			case "method":
				for _, a := range rawArgs {
					m.Methods = append(m.Methods, strings.Trim(a, "`\"'"))
				}
			case "headers", "headersregexp":
				if len(rawArgs) >= 2 {
					if m.Headers == nil {
						m.Headers = map[string]string{}
					}
					m.Headers[strings.Trim(rawArgs[0], "`\"'")] = strings.Trim(rawArgs[1], "`\"'")
				}
			case "query":
				if len(rawArgs) >= 2 {
					if m.Query == nil {
						m.Query = map[string]string{}
					}
					m.Query[strings.Trim(rawArgs[0], "`\"'")] = strings.Trim(rawArgs[1], "`\"'")
				}
			case "clientip":
				for _, a := range rawArgs {
					m.ClientIPs = append(m.ClientIPs, strings.Trim(a, "`\"'"))
				}
			}
		}
	}
	out.Match = m
	return out
}

func splitTraefikArgs(s string) []string {
	var out []string
	var b strings.Builder
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			} else {
				b.WriteByte(c)
			}
			continue
		}
		if c == '`' || c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == ',' {
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
			continue
		}
		b.WriteByte(c)
	}
	if strings.TrimSpace(b.String()) != "" {
		out = append(out, strings.TrimSpace(b.String()))
	}
	return out
}

// traefikLabelsToMap 把 Docker labels 转成等价于动态配置文件的嵌套 map
func traefikLabelsToMap(src string) map[string]any {
	root := map[string]any{}
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// 兼容 compose 里的 "- traefik.http...=..." 形式
		line = strings.TrimPrefix(line, "- ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), "\"'")
		parts := strings.Split(strings.TrimPrefix(k, "traefik."), ".")
		cur := root
		for i, part := range parts {
			key := lowerKey(part)
			if i == len(parts)-1 {
				cur[key] = v
				break
			}
			next, ok := cur[key].(map[string]any)
			if !ok {
				next = map[string]any{}
				cur[key] = next
			}
			cur = next
		}
	}
	// 已知列表字段统一转成 []any
	normalizeTraefikLists(root)
	return root
}

func normalizeTraefikLists(m map[string]any) {
	listKeys := map[string]bool{
		"entrypoints": true, "middlewares": true, "servers": true,
		"prefixes": true, "sourcerange": true, "users": true,
	}
	for k, v := range m {
		if sub, ok := v.(map[string]any); ok {
			normalizeTraefikLists(sub)
			continue
		}
		if s, ok := v.(string); ok && listKeys[k] && strings.Contains(s, ",") {
			parts := strings.Split(s, ",")
			arr := make([]any, 0, len(parts))
			for _, p := range parts {
				arr = append(arr, strings.TrimSpace(p))
			}
			m[k] = arr
		} else if s, ok := v.(string); ok && listKeys[k] && s != "" {
			m[k] = []any{s}
		}
	}
}

// 以下 helper 做大小写不敏感访问，兼容 YAML(camelCase) 与 TOML(小写) 差异
func lowerKey(k string) string { return strings.ToLower(k) }

func ciMap(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key]; ok {
		if sub, ok := v.(map[string]any); ok {
			return sub
		}
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			if sub, ok := v.(map[string]any); ok {
				return sub
			}
		}
	}
	return nil
}

func ciValue(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	if v, ok := m[key]; ok {
		return v
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

func ciString(m map[string]any, key string) string {
	v := ciValue(m, key)
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func ciBool(m map[string]any, key string) bool {
	v := ciValue(m, key)
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return strings.EqualFold(b, "true") || b == "1"
	}
	return false
}

func ciInt(m map[string]any, key string) int {
	v := ciValue(m, key)
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		i, _ := strconv.Atoi(strings.TrimSpace(n))
		return i
	}
	return 0
}

func ciFloat(m map[string]any, key string) float64 {
	v := ciValue(m, key)
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f
	}
	return 0
}

func ciSlice(m map[string]any, key string) []any {
	v := ciValue(m, key)
	switch s := v.(type) {
	case []any:
		return s
	case []string:
		out := make([]any, 0, len(s))
		for _, x := range s {
			out = append(out, x)
		}
		return out
	case string:
		parts := strings.Split(s, ",")
		out := make([]any, 0, len(parts))
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return nil
}

func ciStrings(m map[string]any, key string) []string {
	var out []string
	for _, v := range ciSlice(m, key) {
		if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
			out = append(out, s)
		}
	}
	return out
}
