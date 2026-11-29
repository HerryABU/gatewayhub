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
	js2 := `var a="wx1111111111111111";f(a);g(a);h("wx2222222222222222")`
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

// TestIsSSRHostnameSensitive SSR + hydrate 特征才触发 iframe 透传，普通 SSR 不误伤。
func TestIsSSRHostnameSensitive(t *testing.T) {
	ssr := `<body><div id="app"><script>ReactDOM.hydrate(...)</script></div></body>`
	if !isSSRHostnameSensitive(ssr) {
		t.Error("SSR+hydrate 应识别为 hostname 敏感")
	}
	plain := `<body><div id="app">static content</div></body>`
	if isSSRHostnameSensitive(plain) {
		t.Error("纯静态 SSR 不应触发 iframe 透传")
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
