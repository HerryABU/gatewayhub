package handlers

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// 友链是纯跳转链接，**不经过反向代理**：网关只把它们渲染成 <a href>，
// 既不通往后端服务，也不参与路由匹配。与 routes 表里的转发项是两套东西。
//
// 存储复用 settings 表的 KV（key=friend_links，value=JSON 数组）：
// 不需要为几个链接单独建表，也不会引入新的迁移步骤。
const (
	friendLinkKey  = "friend_links"
	maxFriendLinks = 30
)

// FriendLink 是一条对外展示的友链。
type FriendLink struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description,omitempty"`
}

// DefaultFriendLinks 是首次访问时的默认友链：GWH 自己的项目主页。
// 用户说「可以是任意网站」，这里选项目 GitHub 仓库——稳定、可点击、不依赖第三方服务存活。
func DefaultFriendLinks() []FriendLink {
	return []FriendLink{{
		ID:          "gatewayhub",
		Name:        "GatewayHub",
		URL:         "https://github.com/HerryABU/gatewayhub",
		Description: "统一接入网关 · 开源项目主页（AGPL-3.0）",
	}}
}

// friendLinks 读取友链。设置缺失或损坏时回落到默认列表，绝不把坏 JSON 抛给前端。
func (h *Handler) friendLinks() []FriendLink {
	links, ok := parseFriendLinks(h.getSetting(friendLinkKey))
	if !ok {
		return DefaultFriendLinks()
	}
	return links
}

// parseFriendLinks 解析存储值；ok=false 表示「未设置/损坏」，调用方应回落到默认值。
// 注意：显式保存 "[]" 是合法的「一条都不想显示」，此时 ok=true、返回空数组。
func parseFriendLinks(raw string) ([]FriendLink, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	var links []FriendLink
	if err := json.Unmarshal([]byte(raw), &links); err != nil {
		return nil, false
	}
	if links == nil {
		return nil, false // JSON null 也是「没配过」
	}
	out := make([]FriendLink, 0, len(links))
	for i, l := range links {
		l.Name = strings.TrimSpace(l.Name)
		l.URL = strings.TrimSpace(l.URL)
		l.Description = strings.TrimSpace(l.Description)
		if !safeLinkURL(l.URL) {
			continue // 历史脏数据（javascript: 等）只在展示侧过滤，不破坏存量配置
		}
		if l.ID == "" {
			l.ID = fmt.Sprintf("link-%d", i)
		}
		out = append(out, l)
	}
	return out, true
}

// safeLinkURL 只接受 http/https 绝对地址，杜绝 javascript:/data: 这类 href 注入。
func safeLinkURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")
}

// validateFriendLink 校验管理端输入；返回空串表示通过。
func validateFriendLink(l FriendLink) string {
	l.Name = strings.TrimSpace(l.Name)
	l.URL = strings.TrimSpace(l.URL)
	if l.Name == "" || len([]rune(l.Name)) > 40 {
		return "名称不能为空且不超过 40 字"
	}
	if !safeLinkURL(l.URL) {
		return "链接必须是完整的 http:// 或 https:// 地址"
	}
	if len([]rune(l.Description)) > 120 {
		return "简介不超过 120 字"
	}
	return ""
}

// saveFriendLinks 回写存储（始终写合法 JSON，空列表写 "[]"）。
func (h *Handler) saveFriendLinks(links []FriendLink) error {
	data, err := json.Marshal(links)
	if err != nil {
		return err
	}
	return h.setSetting(friendLinkKey, string(data))
}

// newLinkID 生成稳定的短 ID（仅用于前端 key 与增删改定位，不用作安全凭据）。
func newLinkID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("link-%d", time.Now().UnixNano())
	}
	return "link-" + hex.EncodeToString(b)
}

// ListFriendLinks GET /api/friend-links（公开，供访客首页展示）
func (h *Handler) ListFriendLinks(c *gin.Context) {
	h.ok(c, h.friendLinks())
}

// CreateFriendLink POST /api/friend-links（管理员）
func (h *Handler) CreateFriendLink(c *gin.Context) {
	var req FriendLink
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	if msg := validateFriendLink(req); msg != "" {
		h.fail(c, 1002, msg)
		return
	}
	links := h.friendLinks()
	if len(links) >= maxFriendLinks {
		h.fail(c, 1003, fmt.Sprintf("最多配置 %d 条友链", maxFriendLinks))
		return
	}
	req.ID = newLinkID()
	req.Name = strings.TrimSpace(req.Name)
	req.URL = strings.TrimSpace(req.URL)
	req.Description = strings.TrimSpace(req.Description)
	links = append(links, req)
	if err := h.saveFriendLinks(links); err != nil {
		h.fail(c, 1004, "保存失败")
		return
	}
	h.ok(c, req)
}

// UpdateFriendLink PUT /api/friend-links/:id（管理员）
func (h *Handler) UpdateFriendLink(c *gin.Context) {
	id := c.Param("id")
	var req FriendLink
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, 1001, "参数校验失败")
		return
	}
	if msg := validateFriendLink(req); msg != "" {
		h.fail(c, 1002, msg)
		return
	}
	links := h.friendLinks()
	found := false
	for i := range links {
		if links[i].ID == id {
			links[i].Name = strings.TrimSpace(req.Name)
			links[i].URL = strings.TrimSpace(req.URL)
			links[i].Description = strings.TrimSpace(req.Description)
			found = true
			break
		}
	}
	if !found {
		h.fail(c, 1005, "友链不存在")
		return
	}
	if err := h.saveFriendLinks(links); err != nil {
		h.fail(c, 1004, "保存失败")
		return
	}
	h.okMsg(c, "friend link updated")
}

// DeleteFriendLink DELETE /api/friend-links/:id（管理员）
func (h *Handler) DeleteFriendLink(c *gin.Context) {
	id := c.Param("id")
	links := h.friendLinks()
	kept := links[:0]
	found := false
	for _, l := range links {
		if l.ID == id {
			found = true
			continue
		}
		kept = append(kept, l)
	}
	if !found {
		h.fail(c, 1005, "友链不存在")
		return
	}
	if err := h.saveFriendLinks(kept); err != nil {
		h.fail(c, 1004, "保存失败")
		return
	}
	h.okMsg(c, "friend link deleted")
}

// friendLinkProbe 是单条友链的探测结果。
type friendLinkProbe struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Status  int    `json:"status"`
	Latency int64  `json:"latency_ms"`
	// ViaProxy 表示直连不可达、但经环境代理可达。
	// 这种机器（如走代理上网的开发机）若只报"不通"会误导管理员。
	ViaProxy bool `json:"via_proxy,omitempty"`
	// ProbeMode 记录最终采用哪一轮探测结果：default / browser / light / proxy。
	ProbeMode string `json:"probe_mode,omitempty"`
	Error     string `json:"error,omitempty"`

	// TLS 证书信息（仅 https 有效）。友链是外站，证书过期会让访客看到
	// 浏览器警告页，属于必须提前发现的可用性问题。
	TLS        bool   `json:"tls"`                  // 是否 https
	HasCert    bool   `json:"has_cert"`             // 是否成功取得证书
	CertIssuer string `json:"cert_issuer"`          // 签发者（CN/O）
	CertExpiry string `json:"cert_expiry"`          // 到期日 YYYY-MM-DD
	CertDays   int    `json:"cert_days"`            // 剩余天数（负数=已过期）
	CertError  string `json:"cert_error,omitempty"` // 证书校验失败原因
}

// 探测缓存：友链是可展示的外站链接，频繁刷新不该反复打对方站点。
var (
	flProbeMu    sync.Mutex
	flProbeCache = map[string]flProbeEntry{} // url -> 结果
	flProbeTTL   = 60 * time.Second
)

type flProbeEntry struct {
	probe friendLinkProbe
	at    time.Time
}

// probeFriendLink 探测单个 URL 是否可访问。
//
// 外链经常反向探测客户端：默认 Go UA 会被 403/406/429 打回，或返回 "Just a moment"
// 这类挑战页。直接判"不通"是误报，所以按 default → browser → light → proxy 分级重试，
// 任一轮成功即返回。每轮只读前 4KB 判状态/挑战页，不抓页面内容。
func probeFriendLink(rawURL string) friendLinkProbe {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return friendLinkProbe{Error: "URL 非法（仅支持 http/https）"}
	}

	client := newProbeClient(5*time.Second, nil)
	out := probeAttempt(client, u, nil)
	out.ProbeMode = "default"
	if out.OK {
		return out
	}

	// 只有"被站点打回"才换请求头重试；DNS/TLS 这类网络错误换 UA 没意义。
	if needHeaderRetry(out) {
		for _, profile := range probeHeaderProfiles {
			candidate := probeAttempt(client, u, profile.headers(u))
			candidate.ProbeMode = profile.name
			if candidate.OK {
				return candidate
			}
		}
	}

	// 直连不通：若环境配了代理（HTTPS_PROXY 等），用浏览器头再经代理试一次。
	// 开发机只有代理能出网时，直连失败直接报"不通"同样是误导。
	if pu, perr := http.ProxyFromEnvironment(&http.Request{URL: u}); perr == nil && pu != nil {
		pc := newProbeClient(6*time.Second, pu)
		candidate := probeAttempt(pc, u, browserProbeHeaders(u))
		candidate.ProbeMode = "proxy"
		candidate.ViaProxy = true
		if candidate.OK {
			return candidate
		}
		// 直连完全没拿到响应、代理拿到了状态码时，至少把状态显示出来。
		if out.Status == 0 && candidate.Status != 0 {
			out.Status = candidate.Status
			out.Error = "HTTP " + strconv.Itoa(candidate.Status)
		}
	}
	return out
}

func newProbeClient(timeout time.Duration, proxyURL *url.URL) *http.Client {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment}
	if proxyURL != nil {
		transport.Proxy = http.ProxyURL(proxyURL)
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// probeHeaderProfile 是一组可重试的请求头。只保留两档，避免对外站造成探测压力。
type probeHeaderProfile struct {
	name    string
	headers func(*url.URL) http.Header
}

var probeHeaderProfiles = []probeHeaderProfile{
	{name: "browser", headers: browserProbeHeaders},
	{name: "light", headers: lightProbeHeaders},
}

// browserProbeHeaders 模拟一次普通浏览器导航（含同源 Referer）。
func browserProbeHeaders(u *url.URL) http.Header {
	h := make(http.Header)
	h.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	h.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	h.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	h.Set("Upgrade-Insecure-Requests", "1")
	h.Set("Sec-Fetch-Dest", "document")
	h.Set("Sec-Fetch-Mode", "navigate")
	h.Set("Sec-Fetch-Site", "none")
	h.Set("Sec-Fetch-User", "?1")
	h.Set("Referer", u.Scheme+"://"+u.Host+"/")
	return h
}

// lightProbeHeaders 是更保守的一档：只声明普通 UA 和通配 Accept。
func lightProbeHeaders(u *url.URL) http.Header {
	h := make(http.Header)
	h.Set("User-Agent", "Mozilla/5.0")
	h.Set("Accept", "*/*")
	h.Set("Accept-Language", "zh-CN,en;q=0.8")
	h.Set("Referer", u.Scheme+"://"+u.Host+"/")
	return h
}

// needHeaderRetry 只针对"被站点主动打回"的情形；网络层错误换请求头没用。
func needHeaderRetry(p friendLinkProbe) bool {
	if p.OK {
		return false
	}
	if p.Error == "安全验证/挑战页" {
		return true
	}
	switch p.Status {
	case http.StatusForbidden, http.StatusNotAcceptable, http.StatusTooManyRequests:
		return true
	}
	return p.Status >= 500
}

// probeAttempt 执行一轮探测，并把响应元数据写进结果。
func probeAttempt(client *http.Client, u *url.URL, hdr http.Header) friendLinkProbe {
	out := friendLinkProbe{}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		out.Error = shortenErr(err)
		return out
	}
	for k, values := range hdr {
		for _, v := range values {
			req.Header.Add(k, v)
		}
	}

	start := time.Now()
	resp, err := client.Do(req)
	out.Latency = time.Since(start).Milliseconds()
	if err != nil {
		// 证书校验失败时 Go 直接报错、拿不到 resp.TLS；用 InsecureSkipVerify
		// 只取证书元数据，但不把证书无效当作可达。
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "certificate") || strings.Contains(lower, "x509") {
			out.TLS = true
			out.CertError = shortenErr(err)
			if cert := peekCert(u.Host); cert != nil {
				fillCertFrom(&out, cert)
			}
		}
		out.Error = shortenErr(err)
		return out
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	out.Status = resp.StatusCode
	// 2xx/3xx 视为可达；但如果正文是安全验证页，说明浏览器打开仍会被拦。
	challenge := looksLikeChallenge(body)
	out.OK = resp.StatusCode < 400 && !challenge
	if !out.OK {
		if challenge {
			out.Error = "安全验证/挑战页"
		} else {
			out.Error = "HTTP " + strconv.Itoa(resp.StatusCode)
		}
	}
	fillCert(&out, resp)
	return out
}

// looksLikeChallenge 识别常见 WAF/JS 挑战页；仅用于触发换头重试，不通用作内容审查。
func looksLikeChallenge(body []byte) bool {
	lower := strings.ToLower(string(body))
	for _, marker := range []string{
		"cf-challenge", "cf-browser-verification", "just a moment",
		"checking your browser", "enable javascript and cookies",
		"access denied", "安全验证", "访问验证", "请开启 javascript",
		"captcha verification",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func shortenErr(err error) string {
	s := err.Error()
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

// CheckFriendLinks GET /api/friend-links/check（公开只读）
// 并发探测所有友链的连通性（带 60s 缓存），返回每条的通断、状态码、耗时、证书信息。
// URL 来自管理员已配置的友链，不接受调用方传入地址，杜绝开放代理/SSRF。
func (h *Handler) CheckFriendLinks(c *gin.Context) {
	links := h.friendLinks()
	results := make([]friendLinkProbe, len(links))

	// 缓存命中直接复用，未命中的并发探测（限 8 并发，避免打爆本机连接与对方站点）。
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, l := range links {
		flProbeMu.Lock()
		ent, hit := flProbeCache[l.URL]
		flProbeMu.Unlock()
		if hit && time.Since(ent.at) < flProbeTTL {
			r := ent.probe
			r.ID = l.ID
			results[i] = r
			continue
		}
		wg.Add(1)
		go func(i int, l FriendLink) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r := probeFriendLink(l.URL)
			r.ID = l.ID
			results[i] = r
			flProbeMu.Lock()
			flProbeCache[l.URL] = flProbeEntry{probe: r, at: time.Now()}
			flProbeMu.Unlock()
		}(i, l)
	}
	wg.Wait()

	up := 0
	for _, r := range results {
		if r.OK {
			up++
		}
	}
	h.ok(c, gin.H{
		"items": results,
		"total": len(results),
		"up":    up,
		"down":  len(results) - up,
	})
}

// fillCert 从已建立连接的响应里取 TLS 证书信息。
// 证书校验失败（过期/自签/域名不符）时 Go 会直接返回 error 拿不到 resp.TLS，
// 那种情况在 probeFriendLink 的 error 分支里已经体现为"不通"。
func fillCert(out *friendLinkProbe, resp *http.Response) {
	if resp == nil || resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return
	}
	out.TLS = true
	leaf := resp.TLS.PeerCertificates[0]
	// 剩余天数按整天算：到期当天算 0 天
	fillCertFrom(out, leaf)
}

// peekCert 在证书校验失败时，用 InsecureSkipVerify 拨一次 TLS 仅取对端证书。
// 只做握手、不发 HTTP 请求；失败返回 nil。
func peekCert(host string) *x509.Certificate {
	if host == "" {
		return nil
	}
	addr := host
	if !strings.Contains(addr, ":") {
		addr += ":443"
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 4 * time.Second}, "tcp", addr,
		&tls.Config{InsecureSkipVerify: true, ServerName: host})
	if err != nil {
		return nil
	}
	defer conn.Close()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return nil
	}
	return certs[0]
}

// fillCertFrom 从证书对象填充元数据（与 fillCert 共用）。
func fillCertFrom(out *friendLinkProbe, leaf *x509.Certificate) {
	out.HasCert = true
	if leaf.Issuer.CommonName != "" {
		out.CertIssuer = leaf.Issuer.CommonName
	} else if len(leaf.Issuer.Organization) > 0 {
		out.CertIssuer = leaf.Issuer.Organization[0]
	}
	out.CertExpiry = leaf.NotAfter.Format("2006-01-02")
	out.CertDays = int(time.Until(leaf.NotAfter).Hours() / 24)
}
