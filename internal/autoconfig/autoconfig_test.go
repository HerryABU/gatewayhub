package autoconfig

import (
	"strings"
	"testing"
)

// TestPickProductionAppid 必须从环境判定里取生产 appid，不能误取 Staging/Dev 测试值。
func TestPickProductionAppid(t *testing.T) {
	js := `let Cw="wx932d4fdaf46d5611";
  appId:(()=>{switch(env){case Staging:case Dev:return "wx58f1d4bc57bc28fd";
  case Production:return Cw;case ChatTest:return "wxd4679ecc940ea6be";}})()`
	if got := pickProductionAppid(js); got != "wx932d4fdaf46d5611" {
		t.Errorf("应取生产 appid，实际 %q", got)
	}
	// 无环境判定时，取出现频次最高的（生产常量被多处引用）
	js2 := `var a="wx1111111111111111";f("wx1111111111111111");g("wx1111111111111111");h("wx2222222222222222")`
	if got := pickProductionAppid(js2); got != "wx1111111111111111" {
		t.Errorf("频次兜底错: %q", got)
	}
	if got := pickProductionAppid("no appid here"); got != "" {
		t.Errorf("无 appid 应返回空: %q", got)
	}
}

// TestDetectStagingMap staging 域名自动映射成生产域名（JSON 对象）。
func TestDetectStagingMap(t *testing.T) {
	js := `var u="https://chat-dev.deepseek.com/api";var v="https://files-dev.deepseeksvc.com/x"`
	got := detectStagingMap(js)
	for _, want := range []string{
		`"chat-dev.deepseek.com":"chat.deepseek.com"`,
		`"files-dev.deepseeksvc.com":"files.deepseeksvc.com"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("缺映射 %q: %s", want, got)
		}
	}
	if detectStagingMap("no staging") != "" {
		t.Error("无 staging 域名应返回空")
	}
}

// TestIsSSRHostnameSensitive 该判定仍保留为识别工具（管理台诊断用），
// 但**不再**用于自动生成 iframe——iframe 需要官方域名+有效证书，自动开只会造死链。
func TestIsSSRHostnameSensitive(t *testing.T) {
	ssr := `<body><div id="app"><script>ReactDOM.hydrate(...)</script></div></body>`
	if !isSSRHostnameSensitive(ssr) {
		t.Error("SSR+hydrate 应识别为 hostname 敏感")
	}
	plain := `<body><div id="app">static content</div></body>`
	if isSSRHostnameSensitive(plain) {
		t.Error("纯静态 SSR 不应命中")
	}
}

// TestNoAutoIframe 自动探测绝不能生成 iframe_bridge：
// 没有该域名的有效证书时，iframe 必然 chrome-error（实测），
// 自动生成等于交付一个白屏死链。
func TestNoAutoIframe(t *testing.T) {
	for _, u := range []string{
		"https://fanqienovel.com/",
		"https://www.qidian.com/",
		"https://chat.deepseek.com/sign_in",
	} {
		if s := Probe(u); s.IframeBridge != "" {
			t.Errorf("%s 不应自动生成 iframe_bridge，实际 %q", u, s.IframeBridge)
		}
	}
}

// TestHostAndHat 从 target 提取 host 与 cookie 帽子前缀。
func TestHostAndHat(t *testing.T) {
	if h := hostOf("https://chat.deepseek.com/sign_in"); h != "chat.deepseek.com" {
		t.Errorf("hostOf: %q", h)
	}
	if h := hostOf(":9911"); h != "" {
		t.Errorf("纯端口应返回空: %q", h)
	}
	if hat := cookieHatFor("chat.deepseek.com"); hat != "chat__" {
		t.Errorf("cookieHatFor: %q", hat)
	}
}

// TestIsWAFChallenge 探测被 WAF 挡成挑战页时，必须识别出来（触发保守 iframe），
// 否则会把挑战页当真实页面 → "判定不需要 iframe" → 站点白屏。
func TestIsWAFChallenge(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   bool
	}{
		{202, `<body></body><script src="/probe.js"></script>`, true},
		{200, `<body></body><script src="/probe.js"></script>`, true},
		{200, `<html><div id="app">正常页面</div></html>`, false},
		{301, `<body></body>`, false},
	}
	for _, c := range cases {
		if got := isWAFChallenge(c.status, c.body); got != c.want {
			t.Errorf("status=%d body=%q got %v want %v", c.status, c.body[:min(20, len(c.body))], got, c.want)
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// TestIsExternalTarget 内外网自动分流：本机/集群反代不上 iframe/OAuth/WAF 那套。
func TestIsExternalTarget(t *testing.T) {
	cases := []struct {
		host string
		ext  bool
	}{
		{"127.0.0.1:8080", false},
		{"localhost:3000", false},
		{"192.168.1.10:5000", false},
		{"10.0.0.5:8080", false},
		{"172.16.0.1:9000", false},
		{"myservice.internal", false},
		{"printer.local", false},
		{"chat.deepseek.com", true},
		{"fanqienovel.com", true},
		{"aixyq.soul6.cn", true},
		{"8.8.8.8:443", true},
	}
	for _, c := range cases {
		if got := isExternalTarget(c.host); got != c.ext {
			t.Errorf("host=%q got %v want %v", c.host, got, c.ext)
		}
	}
}

// TestProbeInternalMinimal 内网目标只做最小配置，不触发 iframe/session/oauth。
func TestProbeInternalMinimal(t *testing.T) {
	s := Probe("http://127.0.0.1:9911")
	if !s.Probed {
		t.Error("内网探测也应标记 probed")
	}
	if s.IframeBridge != "" || s.SessionBridge != "" || s.OAuthRedirectMap != "" || s.SDKOriginAuth {
		t.Errorf("内网不应有外站专用配置: %+v", s)
	}
	if s.CookieHat == "" {
		t.Error("内网仍应有 cookie 帽子（安全隔离）")
	}
}
