// Package sessionjar 实现网关侧「会话仓库」：把后端站点的 Set-Cookie 在服务端
// 拦截并保管，再用网关自己的域名重新下发给浏览器；请求下游时从仓库取出会话
// 注入到后端请求。这是反向代理的会话桥接标准做法。
//
// 关键点：HttpOnly / Secure / SameSite 属性在服务端响应头里完全可见，网关直接
// 拦截即可，**不需要浏览器 JS 参与**（JS 读不到 HttpOnly，这正是它的意义）。
// 所以所谓「HttpOnly 分流」在网关侧不存在——所有 cookie 都走服务端通道。
package sessionjar

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// Cookie 是一条被保管的会话 cookie，保留完整属性供重下发使用。
type Cookie struct {
	Name     string
	Value    string
	Domain   string
	Path     string
	Secure   bool
	HttpOnly bool
	SameSite string
	Expires  string
	MaxAge   int
	StoredAt time.Time
}

// MatchDomain 判断该 cookie 是否适用于请求目标主机名。
// Domain 为空 = host-only，仅匹配精确主机；否则按后缀匹配（.example.com 匹配子域）。
func (c *Cookie) MatchDomain(host string) bool {
	h := strings.ToLower(host)
	if h == "" {
		return false
	}
	d := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
	if d == "" {
		return true // host-only 或未知域：注入时不严格拒绝
	}
	return h == d || strings.HasSuffix(h, "."+d)
}

// Options 是 Jar 的行为配置。
type Options struct {
	TTL time.Duration // 会话条目有效期；<=0 用默认 24h
}

// Jar 是按会话键隔离的 cookie 仓库。session key 由调用方从请求派生
// （单用户自用可用固定 key；多用户用每访问者的会话 ID）。
type Jar struct {
	mu   sync.RWMutex
	data map[string]map[string]*Cookie // sessionKey -> "prefix|name" -> cookie
	ttl  time.Duration
}

// New 创建会话仓库。
func New(opt Options) *Jar {
	ttl := opt.TTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &Jar{data: make(map[string]map[string]*Cookie), ttl: ttl}
}

func jarKey(prefix, name string) string { return prefix + "|" + name }

// Put 保管一条 Set-Cookie（解析失败返回 false，原样透交由调用方决定）。
func (j *Jar) Put(sessionKey, prefix, raw string) bool {
	name, value, attrs, ok := parseSetCookie(raw)
	if !ok || name == "" {
		return false
	}
	c := &Cookie{Name: name, Value: value, Path: "/", StoredAt: time.Now()}
	for _, a := range attrs {
		key, val := attrKV(a)
		switch key {
		case "domain":
			c.Domain = val
		case "path":
			if val != "" {
				c.Path = val
			}
		case "secure":
			c.Secure = true
		case "httponly":
			c.HttpOnly = true
		case "samesite":
			c.SameSite = val
		case "expires":
			c.Expires = val
		case "max-age":
			if n, err := strconv.Atoi(val); err == nil {
				c.MaxAge = n
			}
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	bucket, ok := j.data[sessionKey]
	if !ok {
		bucket = make(map[string]*Cookie)
		j.data[sessionKey] = bucket
	}
	bucket[jarKey(prefix, c.Name)] = c
	return true
}

// Snapshot 返回该会话、该前缀下所有未过期 cookie 的副本（供注入下游请求）。
func (j *Jar) Snapshot(sessionKey, prefix string) []*Cookie {
	j.mu.RLock()
	defer j.mu.RUnlock()
	bucket := j.data[sessionKey]
	out := make([]*Cookie, 0, len(bucket))
	now := time.Now()
	p := prefix + "|"
	for k, c := range bucket {
		if !strings.HasPrefix(k, p) || now.Sub(c.StoredAt) > j.ttl {
			continue
		}
		cp := *c
		out = append(out, &cp)
	}
	return out
}

// RequestCookieHeader 生成该会话注入到下游请求的 Cookie 头值。
// 只输出 name=value，不含属性——属性只对浏览器有意义。
func (j *Jar) RequestCookieHeader(sessionKey, prefix, host string) string {
	cookies := j.Snapshot(sessionKey, prefix)
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		if c.MatchDomain(host) {
			parts = append(parts, c.Name+"="+c.Value)
		}
	}
	return strings.Join(parts, "; ")
}

// SetCookieHeader 把保管的 cookie 重下发给浏览器，用网关域名（删 Domain）、
// 可配置去 Secure（http 场景）、保留 HttpOnly/SameSite/Expires。
func (c *Cookie) SetCookieHeader(dropSecure bool) string {
	var b strings.Builder
	b.WriteString(c.Name + "=" + c.Value + "; Path=" + c.Path)
	// 网关域名与后端域名不同，必须删掉 Domain 让浏览器按网关 host-only 存储，
	// 否则浏览器拒绝接受（Domain 不匹配当前站点）。
	if c.Secure && !dropSecure {
		b.WriteString("; Secure")
	}
	if c.HttpOnly {
		b.WriteString("; HttpOnly")
	}
	if c.SameSite != "" {
		b.WriteString("; SameSite=" + c.SameSite)
	}
	if c.Expires != "" {
		b.WriteString("; Expires=" + c.Expires)
	}
	if c.MaxAge > 0 {
		b.WriteString("; Max-Age=" + strconv.Itoa(c.MaxAge))
	}
	return b.String()
}

// Purge 清理所有会话的过期条目（可定期调用）。
func (j *Jar) Purge() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	removed := 0
	for sk, bucket := range j.data {
		for k, c := range bucket {
			if now.Sub(c.StoredAt) > j.ttl {
				delete(bucket, k)
				removed++
			}
		}
		if len(bucket) == 0 {
			delete(j.data, sk)
		}
	}
	return removed
}

// parseSetCookie 解析 Set-Cookie 为 name/value/attrs，正确处理引号内分号。
func parseSetCookie(raw string) (name, value string, attrs []string, ok bool) {
	segs := splitSemi(raw)
	if len(segs) == 0 {
		return "", "", nil, false
	}
	first := strings.TrimSpace(segs[0])
	i := strings.IndexByte(first, '=')
	if i <= 0 {
		return "", "", nil, false
	}
	name = strings.TrimSpace(first[:i])
	value = strings.TrimSpace(first[i+1:])
	attrs = make([]string, 0, len(segs)-1)
	for _, s := range segs[1:] {
		if t := strings.TrimSpace(s); t != "" {
			attrs = append(attrs, t)
		}
	}
	return name, value, attrs, true
}

func splitSemi(raw string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == '"':
			inQuote = !inQuote
			cur.WriteByte(c)
		case c == ';' && !inQuote:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	out = append(out, cur.String())
	return out
}

// attrKV 拆 "Path=/" → ("path", "/")；布尔属性 → ("httponly", "")。
func attrKV(attr string) (key, val string) {
	if i := strings.IndexByte(attr, '='); i >= 0 {
		return strings.ToLower(strings.TrimSpace(attr[:i])), strings.TrimSpace(attr[i+1:])
	}
	return strings.ToLower(strings.TrimSpace(attr)), ""
}
