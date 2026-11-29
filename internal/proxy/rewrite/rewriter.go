// Package rewrite 负责「后端响应 → 网关可解析响应」的字面量改写。
//
// 拆包原则：这里只有纯函数式的字符串/字节处理与一次性的响应编排，
// 不感知服务配置、指标与熔断（那些属于路径隔离网关 engine）。
package rewrite

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gatewayhub/internal/leakguard"
)

// gwPathKey 用于把「网关侧原始请求路径」透传给 ModifyResponse（外链 CSS 相对化需要）。
type gwPathKey struct{}

// rewriter 把后端返回内容中的「根相对路径」改写为网关可解析的路径，
// 使依赖根目录的原始项目（SPA / 静态站）在 /{prefix}/... 下也能正常加载。
//
// 改写策略（「绝对改相对」）：
//   - HTML 属性 / 内联样式 / 内联脚本：根绝对路径 → 文档相对路径（"./x"），
//     配合无条件注入的 <base href="/{prefix}/">，由浏览器基于 base 解析，
//     任意深度部署 / 任意后端子路径（root）都能正确命中，不依赖网关前缀知识。
//   - 外链 CSS：url()/@import → 相对「CSS 文件自身位置」的路径（由网关侧 CSS 请求路径推算）。
//   - 外链 JS：API 前缀（/api）→ 文档相对（fetch/axios 按 document base 解析）；
//     资源前缀（/assets 等）→ 保留「前缀绝对」（import/new URL 按模块/脚本 URL 解析，相对化会错位）；
//     location 整页导航 → 保留「前缀绝对」（最稳）。
//   - Location 响应头：保留「前缀绝对」（重定向必须绝对）。
//
// Rewriter 把后端返回内容中的「根相对路径」改写为网关可解析的路径（前缀绝对/文档相对）。
//
// 改造说明（本包从 internal/proxy 拆出）：原来一个文件同时承担路径运算、HTML/CSS/JS
// 三类字面量改写、gzip 编解码与响应编排，属于典型的上帝类型；现在按职责拆成
// path.go（路径运算与判定）、html.go（HTML/CSS 字面量）、script.go（JS 字面量）、
// body.go（响应体编解码）与本文件（对外唯一的 Rewriter + 编排）。
type Rewriter struct {
	prefix string // 网关对外前缀，如 "java-order"
	root   string // 后端根路径，如 "" 或 "/api/v1"
	host   string // 后端 host，用于重写指向后端的绝对重定向
	origin string // SDK 回调回源的原站 origin（如 https://chat.deepseek.com）；空=补网关前缀
	// wxAppid 非空时，shim hook WxLogin 构造参数，把 appid 换成该官方值。
	wxAppid string
	// oauthRedirectMap 通用 OAuth 回调域名替换（JSON: {旧域名:新域名}）。
	oauthRedirectMap string
	// passthrough 为 true 时完全零改写：不注入 shim、不改前缀、不删 cookie——
	// 响应字节（除 WAF 挑战的路径补全外）原样透传，用于反爬严格站点。
	passthrough bool
	// stripHeaders 要删除的响应头名（大小写不敏感）；stripCookies 要删除的 cookie 名前缀。
	stripHeaders []string
	stripCookies []string
	// cspNonce 从上游 Content-Security-Policy 提取的 nonce，注入 shim 时复用，
	// 否则严格 CSP（strict-dynamic）会拒绝执行我们注入的脚本。
	cspNonce string
	// iframeBridge 官方域名 iframe 透传配置（JSON）。
	iframeBridge string
	// leakMode 响应泄露防护模式：off/log/block。
	leakMode string
	// onLeak 命中回调（把结果带回上层落日志），可为 nil。
	onLeak func(leakguard.Result)
}

// New 创建改写器：prefix 为网关对外前缀（如 java-order），root 为后端根路径，host 为后端 host。
func New(prefix, root, host string) *Rewriter {
	return &Rewriter{prefix: prefix, root: root, host: host}
}

// NewWithOrigin 额外指定「SDK 回调回源」的原站 origin。
// 仅当路由开启 sdk_origin_auth 时使用：第三方 OAuth 的 redirect_uri 会换成该 origin，
// 让开放平台域名白名单通过（登录在原站完成）。origin 必须是 scheme://host 形式。
func NewWithOrigin(prefix, root, host, origin string) *Rewriter {
	return &Rewriter{prefix: prefix, root: root, host: host, origin: origin}
}

// NewWithSpoofHost 在创建改写器时指定「分层欺骗」使用的后端 host。
// 仅当路由开启 spoof_hostname 时调用；它让前端环境判定以为自己跑在官方域名。
// SetWXAppid 设置微信登录欺骗用的官方 appid（分层欺骗的一部分）。
func (rw *Rewriter) SetWXAppid(appid string) { rw.wxAppid = appid }

// SetOAuthRedirectMap 设置通用 OAuth 回调域名映射。
func (rw *Rewriter) SetOAuthRedirectMap(m string) { rw.oauthRedirectMap = m }

// SetStripRules 设置响应头/cookie 删除规则。
func (rw *Rewriter) SetStripRules(headers, cookies []string) {
	rw.stripHeaders, rw.stripCookies = headers, cookies
}

// SetPassthrough 开启完全透传（零改写、零注入）。
func (rw *Rewriter) SetPassthrough(v bool) { rw.passthrough = v }

// SetIframeBridge 设置 iframe 透传配置。
func (rw *Rewriter) SetIframeBridge(m string) { rw.iframeBridge = m }

// SetLeakGuard 设置响应泄露防护模式与命中回调。
func (rw *Rewriter) SetLeakGuard(mode string, onLeak func(leakguard.Result)) {
	rw.leakMode, rw.onLeak = mode, onLeak
}

func (rw *Rewriter) gatewayPath() string {
	return "/" + rw.prefix
}

// rewritePath 把「以 / 开头」的根相对路径改写为网关子路径（前缀绝对形式）。
// 用于 Location 响应头、JS 资源引用（import / new URL / img.src 等，按模块/脚本 URL 解析）。

func (rw *Rewriter) Modify(resp *http.Response) error {
	// 嵌套链的完整对外前缀：优先用最内层写在响应头里的链；
	// 最内层自己则用「本跳收到的人站链 + 本跳前缀」拼出来。
	// 只有最外层（入站无链）才把内部头摘掉，不能让它漏给浏览器。
	inbound := SanitizeChain(InboundChain(resp.Request))
	full := SanitizeChain(resp.Header.Get(PrefixChainHeader))
	if full == "" {
		full = JoinChain(inbound, rw.prefix)
	}
	outermost := inbound == ""
	if outermost {
		defer resp.Header.Del(PrefixChainHeader) // 任何分支都不能把内部头漏给浏览器
	}
	audit := AuditOf(resp.Request)
	if audit != nil {
		audit.Chain = full
		audit.Status = resp.StatusCode
		defer func() { audit.Status = resp.StatusCode }()
	}
	// 注意：必须带上 origin（SDK 回源）与 spoofHost（分层欺骗），否则嵌套链/链首重建会丢开关。
	rw = &Rewriter{prefix: full, root: rw.root, host: rw.host, origin: rw.origin, wxAppid: rw.wxAppid, oauthRedirectMap: rw.oauthRedirectMap, passthrough: rw.passthrough, stripHeaders: rw.stripHeaders, stripCookies: rw.stripCookies, cspNonce: extractCSPNonce(resp.Header), iframeBridge: rw.iframeBridge, leakMode: rw.leakMode, onLeak: rw.onLeak}

	// passthrough：路由级完全透传——删除所有改写/注入动作，字节原样回浏览器。
	// 用于反爬严格、或自身已处理子路径的站点；此时 Still 执行 strip 规则（见函数末尾）。
	if rw.passthrough {
		rw.applyStripRules(resp) // 只删响应头/cookie，不碰 body
		return nil
	}

	// WAF 反爬挑战页：只补资源路径前缀，绝不注入 shim/改探针内容。
	// 起点对可疑客户端返回 202 + X-WAF-UUID + 极短 HTML，里面有
	// <script src="/C2WF946J0/probe.js">。浏览器必须执行这个原样探针才能过挑战：
	//   - 完全不改 → src 是根相对，解析到网关根 → 404，挑战永远过不了；
	//   - 注入 shim / 改写脚本内容 → WAF 校验失败 → 白屏。
	// 所以挑战页只走「HTML 属性路径补前缀」这一个最小动作，其余字节原样。
	if isWAFChallenge(resp) {
		if audit != nil {
			audit.MarkSkip("waf_challenge_minimal_rewrite")
		}
		mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if mt == "text/html" || mt == "application/xhtml+xml" {
			if _, ok := encodingOf(resp.Header.Get("Content-Encoding")); !ok {
				return nil // 未知编码：一个字节都不碰
			}
			decoded, raw, enc, err := readBody(resp)
			if err != nil {
				if !errors.Is(err, ErrBodyTooLarge) && len(raw) > 0 {
					resp.Body = io.NopCloser(bytes.NewReader(raw))
				}
				return nil
			}
			// 只补 src/href 的根相对路径前缀，不碰脚本内容、不注入 shim。
			out := rewriteChallengePaths(decoded, rw.prefix)
			if bytes.Equal(out, decoded) {
				return nil
			}
			writeBody(resp, out, enc)
		}
		return nil
	}

	// 重定向 Location（无需读 body）
	if loc := resp.Header.Get("Location"); loc != "" {
		resp.Header.Set("Location", rw.rewriteLocation(loc))
	}

	// Set-Cookie 的 Path 必须收紧到本服务前缀：同源下 Path=/ 的凭据会被
	// 发给兄弟前缀、并在对方页面的 DevTools 里可见（详见 cookie.go）。
	// 放在 MIME 判断之前：登录接口返回的 JSON 恰恰是下发 cookie 的地方。
	rw.tightenSetCookies(resp)

	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	isHTML := mt == "text/html" || mt == "application/xhtml+xml"
	isCSS := mt == "text/css"
	isJS := mt == "application/javascript" || mt == "text/javascript" ||
		mt == "application/x-javascript" || mt == "application/ecmascript" || mt == "text/ecmascript"

	// 响应泄露防护：JSON / 纯文本先扫（这些不会被改写，需独立处理）。
	// 检测的是"后端误把内部信息发给公网"（密钥/堆栈/内网地址/调试页），
	// 不是内容审查——只匹配高置信安全模式，正常业务内容一律放行。
	if rw.leakMode != "off" && !isCSS && !isJS &&
		(strings.Contains(mt, "json") || strings.HasPrefix(mt, "text/")) {
		if rw.scanLeak(resp) {
			return nil
		}
	}
	if !isHTML && !isCSS && !isJS {
		return nil // 二进制 / JSON / 其他：直接透传
	}

	// 解不开的编码（br / zstd / 多段编码）必须一个字节都不碰：
	// 后面 writeBody 会按 enc 重打包，若 enc 判断错就会把压缩字节当明文发给浏览器。
	if _, ok := encodingOf(resp.Header.Get("Content-Encoding")); !ok {
		audit.MarkSkip("unsupported_encoding")
		return nil
	}

	// 读全量判断：静态 import / 动态 import / fetch 路径声明可能位于文件任意位置，
	// 不能用有限窗口预检，否则 SPA 的路由懒加载 chunk（import 在文件中部）会被漏判导致 404。
	decoded, raw, enc, err := readBody(resp)
	if err != nil {
		// 超限分支已在 readBody 里拼回「已读字节 + 剩余流」，
		// 这里再覆盖成 raw 会把 chunked 尾包丢掉 —— 绝不能这么做。
		if !errors.Is(err, ErrBodyTooLarge) && len(raw) > 0 {
			resp.Body = io.NopCloser(bytes.NewReader(raw))
		}
		if errors.Is(err, ErrBodyTooLarge) {
			audit.MarkSkip("too_large")
		} else {
			audit.MarkSkip("decode_failed")
		}
		return nil // 超限 / 解压失败：原样透传，不改写
	}

	switch {
	case isHTML:
		// HTML 总是重写（至少注入 <base> 欺骗前端路由）
		out := rw.rewriteHTML(decoded)
		audit.MarkHit("html", 1)
		decoded = out
	case isCSS:
		if !needsCSSRewrite(decoded) {
			audit.MarkSkip("no_hit")
			resp.Body = io.NopCloser(bytes.NewReader(raw))
			return nil
		}
		audit.MarkHit("css", 1)
		// 外链 CSS：url()/@import 相对「CSS 文件自身位置」解析，需要网关侧 CSS 请求路径
		cssPath := ""
		if resp.Request != nil {
			cssPath, _ = resp.Request.Context().Value(gwPathKey{}).(string)
		}
		if cssPath != "" {
			decoded = rw.rewriteCSSFile(decoded, cssPath)
		} else {
			decoded = rw.rewriteCSS(decoded)
		}
	default: // JS
		if !needsJSRewrite(decoded) {
			audit.MarkSkip("no_hit")
			resp.Body = io.NopCloser(bytes.NewReader(raw))
			return nil
		}
		audit.MarkHit("js", 1)
		decoded = rw.rewriteJS(decoded)
	}
	// 完整前缀链写回响应头，供外层继续改写（最外层由上面的 defer 摘掉）。
	if !outermost {
		resp.Header.Set(PrefixChainHeader, full)
	}

	// 体已改写：换成本网关自算的 ETag（no-cache 再验证），否则客户端可能长期复用旧副本。
	// 指纹必须带本跳前缀：嵌套链里每一跳都会改写同一份内容，ETag 若只取内容 hash，
	// 浏览器拿外层 ETag 去内层校验就会误命中 304，拿到外层已过时的一份字节。
	// 通用删除规则：删指定响应头/cookie（不碰 body）。
	rw.applyStripRules(resp)
	if MarkRewrittenScope(resp.Request, resp, decoded, rw.prefix) {
		return nil
	}
	writeBody(resp, decoded, enc)
	return nil
}

func (rw *Rewriter) rewriteLocation(loc string) string {
	// 后端被攻陷或配置错误时可能回 javascript:/data: 的 Location；
	// 网关不能替它把这种跳转透给浏览器（响应头注入 / XSS）。
	if s := strings.ToLower(strings.TrimSpace(loc)); strings.HasPrefix(s, "javascript:") ||
		strings.HasPrefix(s, "data:") || strings.HasPrefix(s, "vbscript:") {
		return "/"
	}
	if strings.HasPrefix(loc, "//") {
		return loc
	}
	if u, err := url.Parse(loc); err == nil && u.IsAbs() {
		scheme := strings.ToLower(u.Scheme)
		if scheme != "http" && scheme != "https" {
			return "/"
		}
		if strings.EqualFold(u.Host, rw.host) {
			// 指向后端自身的绝对重定向，转为网关路径
			p := u.Path
			if u.RawQuery != "" {
				p += "?" + u.RawQuery
			}
			return rw.rewritePath(p)
		}
		return loc
	}
	if strings.HasPrefix(loc, "/") {
		return rw.rewritePath(loc)
	}
	return loc
}

// WithGWPath 在转发请求上记录网关侧原始路径（供外链 CSS 相对化推算基准目录）。
func WithGWPath(req *http.Request, gwPath string) *http.Request {
	ctx := context.WithValue(req.Context(), gwPathKey{}, gwPath)
	*req = *req.WithContext(ctx)
	return req
}

// isWAFChallenge 判断响应是否为 WAF 反爬挑战页，需原样透传给浏览器。
// 特征（起点实测）：HTTP 202 + X-WAF-UUID / X-WAF-* 头，或 Server: Lego Server。
// 这类页面的探针 JS（probe.js）必须原样执行才能通过挑战，网关不能注入 shim
// 或改写任何字节，否则校验失败 → 白屏。
func isWAFChallenge(resp *http.Response) bool {
	if resp == nil || resp.StatusCode != http.StatusAccepted {
		return false
	}
	if resp.Header.Get("X-WAF-UUID") != "" {
		return true
	}
	if strings.Contains(strings.ToLower(resp.Header.Get("Server")), "lego server") {
		return true
	}
	for k := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "x-waf-") {
			return true
		}
	}
	return false
}

// scanLeak 扫描响应体是否泄露内部信息；mode=block 时替换为安全提示页。
// 返回 true 表示已阻断（调用方应直接 return，不再改写）。
func (rw *Rewriter) scanLeak(resp *http.Response) bool {
	if _, ok := encodingOf(resp.Header.Get("Content-Encoding")); !ok {
		return false // 未知编码：不解压，跳过（宁漏不误）
	}
	decoded, raw, enc, err := readBody(resp)
	if err != nil {
		if !errors.Is(err, ErrBodyTooLarge) && len(raw) > 0 {
			resp.Body = io.NopCloser(bytes.NewReader(raw))
		}
		return false
	}
	res := leakguard.Scan(decoded, resp.Header.Get("Content-Type"))
	if !res.Hit {
		// 未命中：还原【原始字节】（保留 Content-Encoding），交给后续正常处理。
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return false
	}
	if rw.onLeak != nil {
		rw.onLeak(res)
	}
	// 写入审计载体，供上层落日志（serve 里读）。
	if a := AuditOf(resp.Request); a != nil {
		a.LeakKind = string(res.Worst)
		if rw.leakMode == "block" {
			a.LeakAction = "block"
		} else {
			a.LeakAction = "log"
		}
	}
	if rw.leakMode != "block" {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return false
	}
	// 阻断：替换为不含任何内部信息的安全页，并清掉可能带敏感内容的头。
	page := leakguard.BlockPage(res.Worst)
	resp.StatusCode = http.StatusForbidden
	resp.Status = "403 Forbidden"
	resp.Header.Del("Content-Encoding")
	resp.Header.Set("Content-Type", "text/html; charset=utf-8")
	resp.Header.Set("Content-Length", strconv.Itoa(len(page)))
	resp.ContentLength = int64(len(page))
	resp.Body = io.NopCloser(bytes.NewReader(page))
	_ = enc
	return true
}
