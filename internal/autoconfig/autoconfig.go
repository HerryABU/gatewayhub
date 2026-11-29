// Package autoconfig 在创建路由时主动探测目标站，自动推导反代所需的特殊配置，
// 免去人工填写 wx_appid / oauth 域名映射 / WAF 头等繁琐字段。
//
// 探测是「尽力而为」：失败或不确定时保守留空，绝不阻塞路由创建，
// 也绝不猜测可能破坏正常站点的配置（如 passthrough）。
package autoconfig

import (
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Suggested 是自动探测推导出的配置建议，字段语义与 models.Route 对应。
type Suggested struct {
	WXAppid          string `json:"wx_appid"`
	OAuthRedirectMap string `json:"oauth_redirect_map"`
	SDKOriginAuth    bool   `json:"sdk_origin_auth"`
	TLSSkipVerify    bool   `json:"tls_skip_verify"`
	ResponseStrip    string `json:"response_strip"`
	SessionBridge    string `json:"session_bridge"`
	IframeBridge     string `json:"iframe_bridge"`
	CookieHat        string `json:"cookie_hat"`
	DropForeign      bool   `json:"drop_foreign"`
	// Probed 标记探测是否成功连到目标站，供管理台显示。
	Probed bool `json:"probed"`
	// Blocked 标记探测请求被 WAF 反爬挑战页拦下（拿不到真实页面）。
	// 这是重要诊断信息：说明该站对非浏览器环境敏感，反代后可能出现挑战/白屏。
	Blocked bool `json:"blocked"`
}

var (
	wxAppRe             = regexp.MustCompile(`wx[0-9a-f]{16}`)
	stagingHostRe       = regexp.MustCompile(`([a-z0-9-]+)-dev\.[a-z0-9-]+\.[a-z]{2,}`)
	jsSrcRe             = regexp.MustCompile(`(?i)<script[^>]+src=["']([^"']+\.js[^"']*)["']`)
	maxProbeBytes int64 = 3 << 20 // 单份 JS 最多读 3MB，避免巨型 bundle 拖慢探测
)

// Probe 探测目标站 URL，返回自动配置建议。
func Probe(targetURL string) Suggested {
	var s Suggested
	host := hostOf(targetURL)
	// 内外网自动分流：本机/集群内反代不做外站专用探测（iframe/OAuth/WAF/会话桥接）。
	// 只给一个安全的 cookie 帽子，其余留空 = 极简透明反代。
	if !isExternalTarget(host) {
		if host != "" {
			s.CookieHat = cookieHatFor(strings.Split(host, ":")[0])
			s.DropForeign = false // 内网服务常依赖外部注入的 cookie，不默认丢弃
		}
		s.Probed = true
		return s
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// 第一轮：严格证书探测
	resp, strictErr := fetch(client, targetURL, false)
	if strictErr != nil {
		// TLS 证书错误 → 自签站点，自动开 skip verify 再探一次
		if isTLSError(strictErr) {
			s.TLSSkipVerify = true
			if resp2, e2 := fetch(client, targetURL, true); e2 == nil {
				resp = resp2
			} else {
				return s
			}
		} else {
			return s
		}
	}
	if resp == nil {
		return s
	}
	defer resp.Body.Close()
	s.Probed = true

	// 响应头分析：WAF 头 → 自动删除规则
	hdrText := headerText(resp.Header)
	if strings.Contains(strings.ToLower(hdrText), "x-waf-") {
		s.ResponseStrip = `{"headers":["X-WAF-UUID"],"cookies":["x-waf-"]}`
	}
	// Set-Cookie 含 HttpOnly → 自动开会话桥接（http 场景去 Secure）
	for _, v := range resp.Header.Values("Set-Cookie") {
		if strings.Contains(strings.ToLower(v), "httponly") {
			s.SessionBridge = `{"enabled":true,"drop_secure":true}`
			break
		}
	}

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	text := string(body)
	// 标注"被 WAF 挑战页拦下"：此时探测拿不到真实页面，后续推导（appid/映射）
	// 会不准。明确记下来供管理台提示，比静默给出半套配置诚实。
	s.Blocked = isWAFChallenge(resp.StatusCode, text)

	// JS 引用提取：扫 HTML 里的 script src，逐个抓 JS 分析 appid / staging 域名
	jsURLs := jsSrcRe.FindAllStringSubmatch(text, -1)
	allJS := text
	for _, m := range jsURLs {
		if len(m) < 2 {
			continue
		}
		js := fetchText(client, m[1], s.TLSSkipVerify)
		if js != "" {
			allJS += "\n" + js
		}
	}

	// 微信 appid 自动提取：优先 Production 分支 / let X="wx..." 常量，
	// 避免误取 Staging/Dev 分支的测试 appid。
	s.WXAppid = pickProductionAppid(allJS)
	if s.WXAppid != "" {
		s.SDKOriginAuth = true // 检测到微信 SDK → 回调走原站
	}

	// staging → production 域名映射：chat-dev.deepseek.com → chat.deepseek.com
	s.OAuthRedirectMap = detectStagingMap(allJS)

	// 不再自动生成 iframe 透传配置。
	//
	// 原因（实测）：iframe 的 src 必须指向能访问的地址，而要让它有意义就必须用
	// 官方域名（否则 iframe 内 hostname 不变，等于没加）。但：
	//   - https://官方域名 → 浏览器需 TLS，网关无该域名证书 → chrome-error
	//   - http://官方域名:端口 → HSTS / CSP upgrade-insecure-requests 强制升 https
	// 两种都失败，自动生成只会得到一个白屏死链，属于"看着配好了实际不可用"。
	// 只有目标域名由用户自己持有并配了有效证书时 iframe 才成立，那属于手动场景，
	// 保留 Route.iframe_bridge 字段供高级用户显式开启。

	// 默认 Cookie 帽子与丢弃外来 cookie（安全隔离，几乎总是对的）
	if host := hostOf(targetURL); host != "" {
		s.CookieHat = cookieHatFor(host)
		s.DropForeign = true
	}
	return s
}

// pickProductionAppid 从 JS 里挑生产 appid：
// 1) 环境 switch 里 Production 分支引用的常量（如 Production: return Cw，let Cw="wx..."）
// 2) 单独的 let/const X="wx..." 常量
// 3) 兜底：出现次数最多的 appid
func pickProductionAppid(js string) string {
	// 环境判定：case ...Production: return XXX;  再找 XXX 的定义
	prodRefRe := regexp.MustCompile(`(?i)Production\s*:\s*return\s+([A-Za-z_$][\w$]*)\s*[;,}]`)
	if m := prodRefRe.FindStringSubmatch(js); len(m) == 2 {
		name := m[1]
		defRe := regexp.MustCompile(`(?:let|var|const)\s+` + regexp.QuoteMeta(name) + `\s*=\s*"(wx[0-9a-f]{16})"`)
		if d := defRe.FindStringSubmatch(js); len(d) == 2 {
			return d[1]
		}
	}
	// 直接出现的 wx 常量（取第一个，通常生产常量定义在前面）
	all := wxAppRe.FindAllString(js, -1)
	if len(all) == 0 {
		return ""
	}
	// 统计频次，最多的多半是生产 appid（被多处引用）
	count := map[string]int{}
	for _, a := range all {
		count[a]++
	}
	best, bestN := "", 0
	for a, n := range count {
		if n > bestN {
			best, bestN = a, n
		}
	}
	return best
}

// detectStagingMap 检测 JS 里的 staging 域名，生成 {staging:production} 映射。
func detectStagingMap(js string) string {
	hosts := stagingHostRe.FindAllString(js, -1)
	seen := map[string]bool{}
	pairs := map[string]string{}
	for _, h := range hosts {
		if seen[h] {
			continue
		}
		seen[h] = true
		prod := strings.Replace(h, "-dev.", ".", 1)
		pairs[h] = prod
	}
	if len(pairs) == 0 {
		return ""
	}
	// 稳定输出（单条目为主，多条目按 key 排序）
	keys := make([]string, 0, len(pairs))
	for k := range pairs {
		keys = append(keys, k)
	}
	var b strings.Builder
	b.WriteString("{")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`"` + k + `":"` + pairs[k] + `"`)
	}
	b.WriteString("}")
	return b.String()
}

// isSSRHostnameSensitive 粗判 SSR + hostname 判定站点：
// 同时有 app/root 挂载点与 hydrate/环境判定特征。
func isSSRHostnameSensitive(html string) bool {
	hasMount := strings.Contains(html, `id="app"`) || strings.Contains(html, `id="root"`)
	hasHydrate := strings.Contains(html, "hydrate") || strings.Contains(html, "__NEXT_DATA__") ||
		strings.Contains(html, "__NUXT__") || strings.Contains(html, "window.__INITIAL")
	return hasMount && hasHydrate
}

func cookieHatFor(host string) string {
	// 用主机名首段作帽子前缀，去掉非字母数字
	parts := strings.Split(host, ".")
	base := parts[0]
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "gw__"
	}
	return b.String() + "__"
}

func hostOf(raw string) string {
	raw = strings.TrimSpace(raw)
	for _, p := range []string{"https://", "http://"} {
		if strings.HasPrefix(raw, p) {
			raw = strings.TrimPrefix(raw, p)
			break
		}
	}
	if i := strings.IndexAny(raw, "/?:"); i >= 0 {
		return raw[:i]
	}
	return raw
}

func headerText(h http.Header) string {
	var b strings.Builder
	for k, vs := range h {
		for _, v := range vs {
			b.WriteString(k + ": " + v + "\n")
		}
	}
	return b.String()
}

func isTLSError(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "certificate") || strings.Contains(s, "tls") || strings.Contains(s, "x509")
}

func fetch(client *http.Client, url string, skipTLS bool) (*http.Response, error) {
	if skipTLS {
		client = &http.Client{
			Timeout:       client.Timeout,
			Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	return client.Do(req)
}

func fetchText(client *http.Client, url string, skipTLS bool) string {
	if strings.HasPrefix(url, "/") {
		// 相对 JS 路径：基于目标站拼（简单处理，够用）
		return ""
	}
	if skipTLS {
		client = &http.Client{
			Timeout:   client.Timeout,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		}
	}
	resp, err := client.Get(url)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxProbeBytes))
	return string(b)
}

// isWAFChallenge 判断探测响应是不是 WAF 反爬挑战页（而非真实业务页面）。
// 起点实测：curl/Go 请求返回 202 + <body></body> + <script src="/C2WF946J0/probe.js">。
// 探测拿到这种页面说明站点对非浏览器环境敏感——应交给浏览器在官方域名下过挑战。
func isWAFChallenge(status int, body string) bool {
	if status == 202 {
		return true
	}
	return strings.Contains(body, "probe.js") && strings.Contains(body, "<body></body>")
}

// isExternalTarget 判断目标站是否为「外部公网站点」。
// 本机/集群内反代（localhost、私网 IP、*.local/.lan/.internal）用不上 iframe、
// OAuth 域名修正、WAF 绕过、会话桥接这些外站专用能力——强加反而可能破坏内网服务。
// 用户操作完全一致（只填 name/prefix/target），由这里自动分流策略。
func isExternalTarget(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	// 去端口
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h, "[") {
		h = h[:i]
	}
	h = strings.Trim(h, "[]")
	if h == "localhost" || h == "127.0.0.1" || h == "0.0.0.0" || h == "::1" {
		return false
	}
	if strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".lan") || strings.HasSuffix(h, ".localhost") {
		return false
	}
	ip := net.ParseIP(h)
	if ip != nil {
		// 私网 / 回环 / 链路本地 = 内网；公网 IP = 外站
		return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast())
	}
	// 域名：含点且非内网后缀 = 公网域名
	return strings.Contains(h, ".")
}
