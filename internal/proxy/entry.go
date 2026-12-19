package proxy

import (
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"time"

	"gatewayhub/internal/isolation/cookie"
	"gatewayhub/internal/models"
	"gatewayhub/internal/proxy/rewrite"
	"gatewayhub/internal/reversesec"
	"gatewayhub/internal/target"
)

// bufferPool 复用 io.Copy 缓冲区，减少高并发下的内存分配与 GC 压力。
var bufferPool = sync.Pool{
	New: func() any {
		b := make([]byte, 32*1024)
		return &b
	},
}

type poolBuffer struct{}

func (poolBuffer) Get() []byte  { return *bufferPool.Get().(*[]byte) }
func (poolBuffer) Put(b []byte) { bufferPool.Put(&b) }

// Entry 路由表条目：同一后端地址共享一个 Transport 连接池，
// 路径模式（Proxy，剥离前缀 + 响应重写）与子域名模式（SubProxy，零重写纯透明）各自独立的 ReverseProxy。
type Entry struct {
	Route    models.Route
	Parsed   target.Parsed
	Proxy    *httputil.ReverseProxy // 路径模式
	SubProxy *httputil.ReverseProxy // 子域名模式
	// Self 表示 target 指向网关自身（自指路由）。仅用于告警与日志，
	// 不改变转发行为：合法性由 hopguard 的跳数上限保证。
	Self bool
}

func (m *Manager) buildEntry(r models.Route) (*Entry, error) {
	p, err := target.Parse(r.Target)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(r.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	// 两个代理共享同一 Transport，复用后端连接池。
	//
	// TLSClientConfig 只在路由显式开启 TLSSkipVerify 时设置：宝塔面板 / WSL 内网服务
	// 用自签名证书，默认校验会直接 502（而健康检查的 TCP 兜底还会误报 healthy）。
	// 注意这是「网关→后端」这一段，浏览器→网关的 TLS 不受影响；
	// 默认仍严格校验，避免把正常外站降级成可被中间人攻击。
	// 上游代理：网关→目标站这一段走中转代理（浏览器连不通目标站时）。
	// 用 http.ProxyURL 对 http/https(CONNECT) 都生效；解析失败视为直连。
	// 默认 nil（直连）——刻意不用 ProxyFromEnvironment，避免环境里的系统代理
	// 悄悄改变所有路由的出口行为。
	var proxyFn func(*http.Request) (*url.URL, error)
	if r.UpstreamProxy != "" {
		if pu, uerr := url.Parse(r.UpstreamProxy); uerr == nil && pu.Host != "" {
			proxyFn = http.ProxyURL(pu)
		}
	}
	transport := &http.Transport{
		Proxy: proxyFn,
		TLSClientConfig: func() *tls.Config {
			if !r.TLSSkipVerify {
				return nil
			}
			return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
		}(),
		DialContext:           (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		ForceAttemptHTTP2:     true,
	}
	entry := &Entry{Route: r, Parsed: p}
	entry.Self = target.IsSelf(p, m.self.Port, m.baseDomain)

	// 路径模式：剥离 /prefix 前缀 + 响应内容重写（加回前缀、注入 <base>）
	// 开启 SDKOriginAuth 时把原站 origin 交给 shim：第三方 OAuth 回调（redirect_uri）
	// 换成原站域名，让微信/Apple 开放平台的白名单通过；登录在原站完成。
	rw := rewrite.New(r.Prefix, p.Root, p.Host)
	if r.SDKOriginAuth && p.Scheme != "" && p.Host != "" {
		rw = rewrite.NewWithOrigin(r.Prefix, p.Root, p.Host, p.Scheme+"://"+p.Host)
	}
	if r.WXAppid != "" {
		rw.SetWXAppid(r.WXAppid)
	}
	// 通用 OAuth 回调域名映射：校验为合法 JSON 对象后才注入 shim。
	if r.OAuthRedirectMap != "" && json.Valid([]byte(r.OAuthRedirectMap)) {
		rw.SetOAuthRedirectMap(r.OAuthRedirectMap)
	}
	// 完全透传：关闭所有改写/注入。
	if r.Passthrough {
		rw.SetPassthrough(true)
	}
	// iframe 透传：用官方域名 iframe 承载，hostname 判定天然正确。
	if r.IframeBridge != "" && json.Valid([]byte(r.IframeBridge)) {
		var ib struct {
			Origin  string `json:"origin"`
			Host    string `json:"host"`
			Timeout int    `json:"timeout"`
			Mode    string `json:"mode"`
		}
		if json.Unmarshal([]byte(r.IframeBridge), &ib) == nil && ib.Origin != "" {
			if ib.Host == "" {
				if u, err := url.Parse(ib.Origin); err == nil {
					ib.Host = u.Hostname()
				}
			}
			if ib.Timeout <= 0 {
				ib.Timeout = 8000
			}
			if canonical, err := json.Marshal(ib); err == nil {
				rw.SetIframeBridge(string(canonical))
			}
		}
	}
	// 会话桥接：网关侧保管后端 Set-Cookie（含 HttpOnly），请求时注入会话。
	sbCfg := parseSessionBridge(r.SessionBridge)
	// 响应泄露防护：检测后端误发的内部信息（密钥/堆栈/内网地址/调试页）。
	if m.leakMode != "" && m.leakMode != "off" {
		rw.SetLeakGuard(m.leakMode, nil)
	}
	// 通用删除规则：解析 {"headers":[...],"cookies":[...]}。
	if r.ResponseStrip != "" {
		var strip struct {
			Headers []string `json:"headers"`
			Cookies []string `json:"cookies"`
		}
		if json.Unmarshal([]byte(r.ResponseStrip), &strip) == nil {
			rw.SetStripRules(strip.Headers, strip.Cookies)
		}
	}
	entry.Proxy = &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			// CVE-2026-39825 加固：把 query 解析后重编码，确保 Director 看到的
			// 与真正转发的参数一致；超限/非法转义整串丢弃，杜绝参数走私。
			req.URL.RawQuery = reversesec.CleanQuery(req.URL.RawQuery)
			// 记录网关侧原始路径（外链 CSS 相对化需要推算基准目录）
			req = rewrite.WithGWPath(req, req.URL.Path)
			// 嵌套链：把对外前缀逐跳累加，最内层据此算出完整链
			// （/a → /b → /c 三层时，后端资源必须落在 /a/b/c/ 下）。
			inbound := rewrite.SanitizeChain(rewrite.TrustedChain(req))
			rewrite.WithInboundChain(req, inbound)
			req.Header.Set(rewrite.PrefixChainHeader, rewrite.JoinChain(inbound, r.Prefix))
			rest := sanitizeRest(req.URL.Path, r.Prefix)
			applyForwardHeaders(req, p)
			req.URL.Path = target.JoinPath(p.Root, rest)
			// 完整 cookie 隔离：请求侧只脱本服务帽，别家帽子按策略丢弃/保留。
			if r.CookieHat != "" {
				cookie.RewriteRequest(req.Header, r.CookieHat, r.DropForeign)
			}
			// 会话桥接：把仓库中该会话的目标站 cookie 注入下游请求。
			// 只补仓库里保管、且浏览器本次没带上的 cookie（避免覆盖浏览器直传值）。
			if sbCfg.Enabled {
				sk := sessionKeyFor(req, sbCfg)
				host := p.Host
				if h, _, err := net.SplitHostPort(host); err == nil {
					host = h
				}
				if bridged := m.sessionJar.RequestCookieHeader(sk, r.Prefix, host); bridged != "" {
					existing := req.Header.Get("Cookie")
					if existing != "" {
						req.Header.Set("Cookie", existing+"; "+bridged)
					} else {
						req.Header.Set("Cookie", bridged)
					}
				}
			}
			// 仅接受 gzip，便于在 ModifyResponse 中解压重写后再压缩
			req.Header.Set("Accept-Encoding", "gzip")
		},
		Transport: transport,
		ModifyResponse: func(resp *http.Response) error {
			// CVE-2026-78660 / 97047 加固：先清掉上游畸形 framing 头与过量 trailer，
			// 再做业务改写（改写逻辑随后会重设正确的 Content-Length）。
			reversesec.SanitizeResponse(resp)
			var cookies []string
			if r.CookieHat != "" || sbCfg.Enabled {
				cookies = resp.Header.Values("Set-Cookie")
				resp.Header.Del("Set-Cookie")
			}
			// 会话桥接：先看后端下发了什么 cookie（含 HttpOnly/Secure），
			// 从响应里截走、存进仓库；随后用网关域名重新下发给浏览器。
			var bridged []string
			if sbCfg.Enabled && len(cookies) > 0 && resp.Request != nil {
				sk := sessionKeyFor(resp.Request, sbCfg)
				for _, raw := range cookies {
					if m.sessionJar.Put(sk, r.Prefix, raw) {
						// 重下发：从 jar 再取一次拿到解析后的完整属性（保留 HttpOnly）。
						name := cookieNameOf(raw)
						for _, c := range m.sessionJar.Snapshot(sk, r.Prefix) {
							if c.Name == name {
								bridged = append(bridged, c.SetCookieHeader(sbCfg.DropSecure))
								break
							}
						}
					}
				}
			}
			if err := rw.Modify(resp); err != nil {
				return err
			}
			if len(cookies) == 0 {
				return nil
			}
			if r.CookieHat != "" {
				res := cookie.RewriteSetCookies(cookies, cookie.SetCookieOptions{
					Hat: r.CookieHat, Prefix: "/" + r.Prefix, BackendRoot: p.Root,
				})
				for _, v := range res.Values {
					resp.Header.Add("Set-Cookie", v)
				}
			} else {
				for _, v := range bridged {
					resp.Header.Add("Set-Cookie", v)
				}
			}
			return nil
		},
		FlushInterval: -1,
		BufferPool:    poolBuffer{},
		ErrorHandler:  m.errorHandler,
	}

	// 子域名模式：前缀在 Host 头里，路径即后端根路径，零重写、零解压，纯透明转发（速度=源站）
	entry.SubProxy = &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			// 同上：query 走私与「零业务重写」无关，协议层必须统一拦截。
			req.URL.RawQuery = reversesec.CleanQuery(req.URL.RawQuery)
			applyForwardHeaders(req, p)
			req.URL.Path = target.JoinPath(p.Root, req.URL.Path)
			// 会话桥接：官方域名 iframe 入口走这里（零重写），但仍需注入仓库会话。
			if sbCfg.Enabled {
				sk := sessionKeyFor(req, sbCfg)
				host := p.Host
				if h, _, err := net.SplitHostPort(host); err == nil {
					host = h
				}
				if bridged := m.sessionJar.RequestCookieHeader(sk, r.Prefix, host); bridged != "" {
					existing := req.Header.Get("Cookie")
					if existing != "" {
						req.Header.Set("Cookie", existing+"; "+bridged)
					} else {
						req.Header.Set("Cookie", bridged)
					}
				}
			}
			// 不设置 Accept-Encoding：保留原始值，让后端按需 gzip/br，网关零解压透传
		},
		Transport: transport,
		// 会话桥接响应侧：只拦 Set-Cookie 存仓库 + 网关域名重下发，不碰 body（零重写不变）。
		ModifyResponse: func(resp *http.Response) error {
			// 协议层加固与「零业务重写」不冲突：只清畸形头/过量 trailer。
			reversesec.SanitizeResponse(resp)
			if !sbCfg.Enabled {
				return nil
			}
			cookies := resp.Header.Values("Set-Cookie")
			if len(cookies) == 0 || resp.Request == nil {
				return nil
			}
			resp.Header.Del("Set-Cookie")
			sk := sessionKeyFor(resp.Request, sbCfg)
			for _, raw := range cookies {
				if !m.sessionJar.Put(sk, r.Prefix, raw) {
					continue
				}
				name := cookieNameOf(raw)
				for _, c := range m.sessionJar.Snapshot(sk, r.Prefix) {
					if c.Name == name {
						resp.Header.Add("Set-Cookie", c.SetCookieHeader(sbCfg.DropSecure))
						break
					}
				}
			}
			return nil
		},
		FlushInterval: -1,
		BufferPool:    poolBuffer{},
		ErrorHandler:  m.errorHandler,
	}
	return entry, nil
}
