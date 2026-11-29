package sessionjar

import (
	"strings"
	"testing"
	"time"
)

// TestHttpOnlyPreserved HttpOnly 在服务端响应头可见，网关直接保管并原属性重下发，
// 不需要浏览器 JS 参与（JS 读不到 HttpOnly）。
func TestHttpOnlyPreserved(t *testing.T) {
	j := New(Options{})
	raw := "session_id=abc123; Path=/; Domain=.deepseek.com; HttpOnly; Secure; SameSite=Lax"
	if !j.Put("userA", "dps", raw) {
		t.Fatal("Put 失败")
	}
	got := j.Snapshot("userA", "dps")
	if len(got) != 1 {
		t.Fatalf("snapshot 数量 %d", len(got))
	}
	c := got[0]
	if c.Name != "session_id" || c.Value != "abc123" {
		t.Errorf("name/value 错: %+v", c)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != "Lax" {
		t.Errorf("属性丢失: %+v", c)
	}
	if c.Domain != ".deepseek.com" {
		t.Errorf("domain 错: %q", c.Domain)
	}
	// 重下发保留 HttpOnly（http 场景去 Secure）
	h := c.SetCookieHeader(true)
	for _, want := range []string{"HttpOnly", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(h, want) {
			t.Errorf("重下发缺 %q: %s", want, h)
		}
	}
	if strings.Contains(h, "Secure") {
		t.Errorf("dropSecure=true 时不应有 Secure: %s", h)
	}
	if strings.Contains(h, "Domain=") {
		t.Errorf("重下发必须删 Domain（否则浏览器因域不匹配拒收）: %s", h)
	}
}

// TestSessionIsolation 会话键隔离：userA 拿不到 userB 的 cookie（多用户越权防护）。
func TestSessionIsolation(t *testing.T) {
	j := New(Options{})
	j.Put("userA", "dps", "sid=A_TOKEN; Path=/; HttpOnly")
	j.Put("userB", "dps", "sid=B_TOKEN; Path=/; HttpOnly")
	a := j.RequestCookieHeader("userA", "dps", "chat.deepseek.com")
	b := j.RequestCookieHeader("userB", "dps", "chat.deepseek.com")
	if !strings.Contains(a, "A_TOKEN") || strings.Contains(a, "B_TOKEN") {
		t.Errorf("userA 注入错: %q", a)
	}
	if !strings.Contains(b, "B_TOKEN") || strings.Contains(b, "A_TOKEN") {
		t.Errorf("userB 注入错: %q", b)
	}
	// 不同前缀（路由）也隔离
	other := j.RequestCookieHeader("userA", "other", "chat.deepseek.com")
	if other != "" {
		t.Errorf("不同前缀不应串号: %q", other)
	}
}

// TestRequestCookieHeaderDomain 注入下游时按 Domain 匹配，host-only 不跨站。
func TestRequestCookieHeaderDomain(t *testing.T) {
	j := New(Options{})
	j.Put("u", "dps", "a=1; Domain=.deepseek.com; Path=/")
	j.Put("u", "dps", "b=2; Path=/") // host-only
	got := j.RequestCookieHeader("u", "dps", "chat.deepseek.com")
	if !strings.Contains(got, "a=1") {
		t.Errorf("子域应匹配 domain cookie: %q", got)
	}
	got2 := j.RequestCookieHeader("u", "dps", "other.com")
	if strings.Contains(got2, "a=1") {
		t.Errorf("不相关域不应带 domain cookie: %q", got2)
	}
}

// TestTTLExpire 过期条目不再注入，Purge 清理。
func TestTTLExpire(t *testing.T) {
	j := New(Options{TTL: 1 * time.Millisecond})
	j.Put("u", "dps", "sid=x; Path=/")
	time.Sleep(5 * time.Millisecond)
	if got := j.RequestCookieHeader("u", "dps", "x.com"); got != "" {
		t.Errorf("过期不应注入: %q", got)
	}
	if n := j.Purge(); n != 1 {
		t.Errorf("Purge 应清 1 条, got %d", n)
	}
}

// TestQuotedSemicolon 引号内分号不切错（cookie 值可能带 ;）。
func TestQuotedSemicolon(t *testing.T) {
	j := New(Options{})
	if !j.Put("u", "x", `v="a;b"; Path=/; HttpOnly`) {
		t.Fatal("Put 失败")
	}
	c := j.Snapshot("u", "x")[0]
	if c.Value != `"a;b"` {
		t.Errorf("引号分号解析错: %q", c.Value)
	}
}
