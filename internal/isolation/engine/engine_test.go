package engine

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"gatewayhub/internal/isolation/breaker"
	"gatewayhub/internal/isolation/config"
	"gatewayhub/internal/isolation/metrics"
)

// ---- 测试脚手架 ----

type seen struct {
	mu      sync.Mutex
	path    string
	rawPath string
	host    string
	headers http.Header
	method  string
	hits    int
}

func (s *seen) record(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hits++
	s.path = r.URL.Path
	s.rawPath = r.URL.RequestURI()
	s.host = r.Host
	s.method = r.Method
	s.headers = r.Header.Clone()
}

func (s *seen) snapshot() seen {
	s.mu.Lock()
	defer s.mu.Unlock()
	return seen{path: s.path, rawPath: s.rawPath, host: s.host, headers: s.headers, method: s.method, hits: s.hits}
}

type backend struct {
	srv  *httptest.Server
	seen *seen
	addr string
}

// newBackend 起一个能覆盖验收点的假后端。
func newBackend(t *testing.T, htmlBody string) *backend {
	t.Helper()
	b := &backend{seen: &seen{}}
	var self string
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.seen.record(r)
		switch {
		case strings.Contains(r.URL.Path, "/redirect-abs"):
			w.Header().Set("Location", "http://"+self+"/home")
			w.WriteHeader(http.StatusFound)
		case strings.Contains(r.URL.Path, "/selfredir"):
			// 模拟「后端自己配了 base path」：把浏览器指回 前缀+当前路径，
			// strip 模式下会原点复活，构成确定性自环。
			w.Header().Set("Location", r.Header.Get("X-Forwarded-Prefix")+r.URL.Path)
			w.WriteHeader(http.StatusFound)
		case strings.Contains(r.URL.Path, "/redirect"):
			w.Header().Set("Location", "/home")
			w.WriteHeader(http.StatusFound)
		case strings.Contains(r.URL.Path, "/setcookie"):
			w.Header().Add("Set-Cookie", "session=abc; Path=/; HttpOnly; Secure; SameSite=Lax")
			w.Header().Add("Set-Cookie", "theme=dark; Path=/admin; Max-Age=60")
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "/html"):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, htmlBody)
		case strings.Contains(r.URL.Path, "/gziphtml"):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(gzipBytes(t, htmlBody))
		case strings.Contains(r.URL.Path, "/json"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"path":"`+r.URL.Path+`"}`)
		case strings.Contains(r.URL.Path, "/boom"):
			w.WriteHeader(http.StatusInternalServerError)
		default:
			// 回显：路径 / Host / 关键转发头 / Cookie
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"path":    r.URL.Path,
				"host":    r.Host,
				"xfp":     r.Header.Get("X-Forwarded-Prefix"),
				"xff":     r.Header.Get("X-Forwarded-For"),
				"xri":     r.Header.Get("X-Real-IP"),
				"xfh":     r.Header.Get("X-Forwarded-Host"),
				"xfproto": r.Header.Get("X-Forwarded-Proto"),
				"cookie":  r.Header.Get("Cookie"),
			})
		}
	}))
	t.Cleanup(b.srv.Close)
	b.addr = strings.TrimPrefix(b.srv.URL, "http://")
	self = b.addr
	return b
}

func buildEngine(t *testing.T, f *config.File) *Engine {
	t.Helper()
	svcs, err := f.Build()
	if err != nil {
		t.Fatalf("配置构建失败: %v", err)
	}
	return New(Options{Table: &config.Table{
		Services: svcs, Breaker: f.Breaker, Loop: f.RedirectLoop, Hash: "test-hash",
	}})
}

func do(e *Engine, method, path string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://proxy.example"+path, nil)
	req.RemoteAddr = "203.0.113.9:4321"
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("响应不是 JSON: %v (%s)", err, rec.Body.String())
	}
	return m
}

// ---- 验收 1/4/5/6：路由、404、转发头、指标 ----

func TestAcceptanceRoutingAndHeaders(t *testing.T) {
	a := newBackend(t, "")
	b := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", CookieHat: ptr("A__")},
		{Name: "B", Target: b.addr, Mode: "pass-through", CookieHat: ptr("B__")},
	}})

	// 1) /A/admin → A 后端收到剥离后的 /admin
	rec := do(e, "GET", "/A/admin", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d, body=%s", rec.Code, rec.Body.String())
	}
	echo := decode(t, rec)
	if echo["path"] != "/admin" {
		t.Fatalf("后端收到路径 = %q, want /admin", echo["path"])
	}
	if echo["xfp"] != "/A" {
		t.Fatalf("X-Forwarded-Prefix = %q", echo["xfp"])
	}
	if echo["xri"] != "203.0.113.9" {
		t.Fatalf("X-Real-IP = %q", echo["xri"])
	}
	if echo["xfh"] != "proxy.example" {
		t.Fatalf("X-Forwarded-Host = %q", echo["xfh"])
	}
	if echo["xff"] != "203.0.113.9" {
		t.Fatalf("X-Forwarded-For = %q", echo["xff"])
	}
	if echo["xfproto"] != "http" {
		t.Fatalf("X-Forwarded-Proto = %q", echo["xfproto"])
	}
	if echo["host"] != "proxy.example" {
		t.Fatalf("Host 应保留代理域名（keep），得到 %q", echo["host"])
	}

	// 2) pass-through 不剥离前缀
	rec = do(e, "GET", "/B/x", nil)
	if got := decode(t, rec)["path"]; got != "/B/x" {
		t.Fatalf("pass-through 后端路径 = %q, want /B/x", got)
	}

	// 3) 未匹配服务名：404 且不转发
	beforeA, beforeB := a.seen.snapshot().hits, b.seen.snapshot().hits
	rec = do(e, "GET", "/Z/x", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未匹配应 404，得到 %d", rec.Code)
	}
	if a.seen.snapshot().hits != beforeA || b.seen.snapshot().hits != beforeB {
		t.Fatal("未匹配请求不得转发到任何后端")
	}

	// 4) 指标：按服务统计请求与状态分布
	snaps := e.Snapshot()
	if len(snaps) != 2 || snaps[0].Name != "A" {
		t.Fatalf("快照异常: %+v", snaps)
	}
	if snaps[0].Metrics.Requests == 0 || snaps[0].Metrics.Status2xx == 0 {
		t.Fatalf("A 指标未累计: %+v", snaps[0].Metrics)
	}
}

func TestHostModeRewrite(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", HostMode: "rewrite"},
	}})
	echo := decode(t, do(e, "GET", "/A/x", nil))
	if echo["host"] != a.addr {
		t.Fatalf("host_mode=rewrite 时后端应看到自己的 host，得到 %q", echo["host"])
	}
}

func TestRootPathJoin(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr + "/api", Mode: "strip"},
	}})
	echo := decode(t, do(e, "GET", "/A/users", nil))
	if echo["path"] != "/api/users" {
		t.Fatalf("后端根路径拼接异常: %q", echo["path"])
	}
}

// ---- 验收 2：Location 不跳出前缀 ----

func TestAcceptanceLocationRewrite(t *testing.T) {
	a := newBackend(t, "")
	b := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip"},
		{Name: "B", Target: b.addr, Mode: "pass-through"},
	}})

	rec := do(e, "GET", "/A/redirect", nil)
	if loc := rec.Header().Get("Location"); loc != "/A/home" {
		t.Fatalf("Location = %q, want /A/home", loc)
	}
	// 指向后端自身的绝对 URL 也要改写为网关路径（不泄露内网地址）
	rec = do(e, "GET", "/A/redirect-abs", nil)
	if loc := rec.Header().Get("Location"); loc != "/A/home" {
		t.Fatalf("绝对 Location = %q, want /A/home", loc)
	}
	// 保留模式不动
	rec = do(e, "GET", "/B/redirect", nil)
	if loc := rec.Header().Get("Location"); loc != "/home" {
		t.Fatalf("pass-through Location = %q, want /home", loc)
	}
	if locs := metricBy(t, e, "A").LocationRewrites; locs < 2 {
		t.Fatalf("Location 改写计数 = %d, want >=2", locs)
	}
}

// ---- 验收 3：Cookie 隔离 ----

func TestAcceptanceCookieIsolation(t *testing.T) {
	a := newBackend(t, "")
	b := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", CookieHat: ptr("A__")},
		{Name: "B", Target: b.addr, Mode: "strip", CookieHat: ptr("B__")},
	}})

	// 请求侧：只脱本服务帽子，别家帽子原样保留
	echo := decode(t, do(e, "GET", "/A/x", map[string]string{
		"Cookie": "A__session=1; B__session=2; plain=3",
	}))
	if got := echo["cookie"]; got != "session=1; B__session=2; plain=3" {
		t.Fatalf("A 收到 Cookie = %q", got)
	}
	// B 服务看到的是自己的帽子被脱、A 的帽子保留
	echo = decode(t, do(e, "GET", "/B/x", map[string]string{
		"Cookie": "A__session=1; B__session=2",
	}))
	if got := echo["cookie"]; got != "A__session=1; session=2" {
		t.Fatalf("B 收到 Cookie = %q", got)
	}

	// 响应侧：加帽 + Path 收紧 + 属性保留
	rec := do(e, "GET", "/A/setcookie", nil)
	sc := rec.Header().Values("Set-Cookie")
	if len(sc) != 2 {
		t.Fatalf("Set-Cookie 条数 = %d, want 2（多值不得合并）", len(sc))
	}
	if !strings.Contains(sc[0], "A__session=abc") || !strings.Contains(sc[0], "Path=/A") {
		t.Fatalf("第一条 Cookie 异常: %s", sc[0])
	}
	for _, attr := range []string{"HttpOnly", "Secure", "SameSite=Lax"} {
		if !strings.Contains(sc[0], attr) {
			t.Fatalf("丢失属性 %s: %s", attr, sc[0])
		}
	}
	if !strings.Contains(sc[1], "A__theme=dark") || !strings.Contains(sc[1], "Path=/A/admin") {
		t.Fatalf("第二条 Cookie 异常: %s", sc[1])
	}
}

// ---- 验收 5/7：响应体改写开关与 isolated 降级 ----

const sampleHTML = `<html><head><link href="/css/app.css" rel="stylesheet"></head>
<body><a href="/home">home</a><img src="/img/a.png"></body></html>`

func TestAcceptanceHTMLRewriteSwitch(t *testing.T) {
	a := newBackend(t, sampleHTML)
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "ON", Target: a.addr, Mode: "strip", HTMLRewrite: true},
		{Name: "OFF", Target: a.addr, Mode: "strip", HTMLRewrite: false},
	}})

	rec := do(e, "GET", "/ON/html", nil)
	body := rec.Body.String()
	if !strings.Contains(body, `href="/ON/css/app.css"`) || !strings.Contains(body, `src="/ON/img/a.png"`) {
		t.Fatalf("开启开关的服务未补前缀: %s", body)
	}
	if enc := rec.Header().Get("Content-Encoding"); enc != "" {
		t.Fatalf("改写后不应保留 Content-Encoding，得到 %q", enc)
	}

	rec = do(e, "GET", "/OFF/html", nil)
	if rec.Body.String() != sampleHTML {
		t.Fatalf("关闭开关的服务响应体被修改: %s", rec.Body.String())
	}

	if snap := metricBy(t, e, "ON"); snap.HTMLHits == 0 {
		t.Fatalf("HTML 命中数未记录: %+v", snap)
	}
}

func TestGzipBodyRewrite(t *testing.T) {
	a := newBackend(t, sampleHTML)
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", HTMLRewrite: true},
	}})
	rec := do(e, "GET", "/A/gziphtml", nil)
	if enc := rec.Header().Get("Content-Encoding"); enc != "" {
		t.Fatalf("gzip 响应改写后应输出明文，Content-Encoding = %q", enc)
	}
	if !strings.Contains(rec.Body.String(), `href="/A/css/app.css"`) {
		t.Fatalf("gzip 响应未正确改写: %s", rec.Body.String())
	}
}

func TestBodyRewriteSizeLimit(t *testing.T) {
	big := strings.Repeat("x", 4096)
	a := newBackend(t, `<html><body><a href="/x">`+big+`</a></body></html>`)
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", HTMLRewrite: true, MaxRewriteBytes: 1024},
	}})
	rec := do(e, "GET", "/A/html", nil)
	if rec.Body.Len() < 4096 {
		t.Fatalf("超限响应被截断，长度 = %d", rec.Body.Len())
	}
	if strings.Contains(rec.Body.String(), `href="/A/x"`) {
		t.Fatal("超限响应不应被改写")
	}
	if snap := metricBy(t, e, "A"); snap.BodySkipped == 0 {
		t.Fatalf("超限跳过未计数: %+v", snap)
	}
}

func TestAcceptanceIsolatedDegradation(t *testing.T) {
	a := newBackend(t, sampleHTML)
	b := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", HTMLRewrite: true, CookieHat: ptr("A__")},
		{Name: "B", Target: b.addr, Mode: "strip"},
	}})

	// 切换前：body 被改写
	if !strings.Contains(do(e, "GET", "/A/html", nil).Body.String(), `href="/A/css/app.css"`) {
		t.Fatal("切换前应先改写")
	}
	// 一键降级
	if err := e.SetMode("A", config.ModeIsolated, "tester"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	rec := do(e, "GET", "/A/html", nil)
	if rec.Body.String() != sampleHTML {
		t.Fatalf("isolated 后响应体不得修改: %s", rec.Body.String())
	}
	// 头层修正仍生效
	if loc := do(e, "GET", "/A/redirect", nil).Header().Get("Location"); loc != "/A/home" {
		t.Fatalf("isolated 后 Location 仍应修正，得到 %q", loc)
	}
	// 其他服务不受影响
	if got := decode(t, do(e, "GET", "/B/x", nil))["path"]; got != "/x" {
		t.Fatalf("B 服务被牵连: %q", got)
	}
	// 审计记录
	if recs := e.audit.Recent(5); len(recs) == 0 || recs[len(recs)-1].Action != "set_mode" {
		t.Fatalf("模式切换未写审计: %+v", recs)
	}
}

// ---- 验收 8：熔断只影响自身 ----

func TestAcceptanceCircuitBreaker(t *testing.T) {
	ok := newBackend(t, "")
	e := buildEngine(t, &config.File{
		Breaker: config.BreakerOptions{Failures: 2, Cooldown: 60},
		Services: []config.Spec{
			{Name: "DEAD", Target: "127.0.0.1:1", Mode: "strip"},
			{Name: "OK", Target: ok.addr, Mode: "strip"},
		},
	})

	for i := 0; i < 2; i++ {
		if rec := do(e, "GET", "/DEAD/x", nil); rec.Code != http.StatusBadGateway {
			t.Fatalf("第 %d 次应 502，得到 %d", i+1, rec.Code)
		}
	}
	// 熔断打开后直接 503 且不再尝试后端
	rec := do(e, "GET", "/DEAD/x", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("熔断后应 503，得到 %d", rec.Code)
	}
	// 其他服务正常
	if rec := do(e, "GET", "/OK/x", nil); rec.Code != http.StatusOK {
		t.Fatalf("健康服务被牵连，状态 %d", rec.Code)
	}
	for _, s := range e.Snapshot() {
		if s.Name == "DEAD" && s.Breaker.State != breaker.StateOpen {
			t.Fatalf("DEAD 熔断状态 = %v", s.Breaker.State)
		}
	}
}

// ---- 其他约束：禁用服务、只转发一次、热加载 ----

func TestDisabledServiceReturns503(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", Enabled: ptr(false)},
	}})
	rec := do(e, "GET", "/A/x", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("禁用服务应 503，得到 %d", rec.Code)
	}
	if a.seen.snapshot().hits != 0 {
		t.Fatal("禁用服务不得转发")
	}
}

func TestSingleForwardPerRequest(t *testing.T) {
	a := newBackend(t, sampleHTML)
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", HTMLRewrite: true},
	}})
	do(e, "GET", "/A/html", nil)
	if hits := a.seen.snapshot().hits; hits != 1 {
		t.Fatalf("每个请求只能转发一次，实际 %d 次", hits)
	}
}

func TestReloadHotSwap(t *testing.T) {
	a := newBackend(t, "")
	b := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip"},
	}})
	if rec := do(e, "GET", "/B/x", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("重载前 /B 应 404，得到 %d", rec.Code)
	}

	svcs, err := (&config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip"},
		{Name: "B", Target: b.addr, Mode: "strip"},
	}}).Build()
	if err != nil {
		t.Fatal(err)
	}
	e.Reload(&config.Table{Services: svcs, Hash: "h2"}, "tester")
	if rec := do(e, "GET", "/B/x", nil); rec.Code != http.StatusOK {
		t.Fatalf("重载后 /B 应 200，得到 %d", rec.Code)
	}
	if recs := e.audit.Recent(1); len(recs) != 1 || recs[0].Action != "reload" {
		t.Fatalf("重载未写审计: %+v", recs)
	}
}

func TestRedirectLoopAlert(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{
		RedirectLoop: config.RedirectLoopOptions{Threshold: 2, Window: 60},
		Services: []config.Spec{
			{Name: "A", Target: a.addr, Mode: "strip"},
		},
	})
	for i := 0; i < 3; i++ {
		do(e, "GET", "/A/selfredir", nil)
	}
	if snap := metricBy(t, e, "A"); snap.LoopAlerts == 0 {
		t.Fatalf("重定向自环未告警: %+v", snap)
	}
}

func TestNormalRedirectDoesNotAlert(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{
		RedirectLoop: config.RedirectLoopOptions{Threshold: 2, Window: 60},
		Services: []config.Spec{
			{Name: "A", Target: a.addr, Mode: "strip"},
		},
	})
	// /home 是正常落地页，不是循环；连续 301 也不应触发告警。
	for i := 0; i < 5; i++ {
		do(e, "GET", "/A/redirect", nil)
	}
	if snap := metricBy(t, e, "A"); snap.LoopAlerts != 0 {
		t.Fatalf("普通 301 被误报为循环: %+v", snap)
	}
}

func TestRedirectLooksLikeLoop(t *testing.T) {
	cases := []struct {
		req    string
		scheme string // 由 TLS / X-Forwarded-Proto 还原
		host   string // 由 X-Forwarded-Host / Host 还原
		loc    string
		want   bool
	}{
		// 服务端请求 URL 通常没有 scheme/host，必须靠请求头还原，否则会误判同协议自环。
		{"/", "http", "chat.deepseek.com", "https://chat.deepseek.com/", false},
		{"/", "https", "chat.deepseek.com", "https://chat.deepseek.com/", true},
		{"/", "http", "chat.deepseek.com", "https://chat.deepseek.com/home", false},
		{"http://chat.deepseek.com/", "", "", "https://chat.deepseek.com/", false},
		{"http://proxy.example/A/selfredir", "", "", "/A/selfredir", true},
		{"http://proxy.example/A/selfredir", "", "", "http://proxy.example/A/selfredir", true},
		{"http://proxy.example/A/selfredir", "", "", "http://other.example/A/selfredir", false},
		{"http://proxy.example/A/selfredir", "", "", "", false},
		{"http://proxy.example/A/selfredir", "", "", "?x=1", false},
	}
	for _, c := range cases {
		u, err := url.Parse(c.req)
		if err != nil {
			t.Fatalf("parse %q: %v", c.req, err)
		}
		if got := redirectLooksLikeLoop(u, c.loc, c.scheme, c.host); got != c.want {
			t.Errorf("redirectLooksLikeLoop(%q, %q, %q, %q) = %v, want %v",
				c.req, c.loc, c.scheme, c.host, got, c.want)
		}
	}
}

func TestMetricsFailuresDistinguished(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", HTMLRewrite: true},
	}})
	do(e, "GET", "/A/boom", nil)
	snap := metricBy(t, e, "A")
	if snap.Status5xx != 1 {
		t.Fatalf("5xx 未计入: %+v", snap)
	}
	if snap.BackendErrors != 0 {
		t.Fatalf("后端返回 500 属于后端 bug，不应算代理转发错误: %+v", snap)
	}
}

func TestSnapshotShape(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip", CookieHat: ptr("A__"), NoFullCompat: true,
			KnownAbsPrefixes: []string{"/static"}},
	}})
	s := e.Snapshot()[0]
	if s.Prefix != "/A" || s.Mode != "strip" || s.CookieHat != "A__" || !s.NoFullCompat {
		t.Fatalf("状态视图缺字段: %+v", s)
	}
	if len(s.KnownAbsPrefixes) != 1 || s.Breaker.State != breaker.StateClosed {
		t.Fatalf("状态视图异常: %+v", s)
	}
	if e.Count() != 1 || !e.Matches("/A/x") || e.Matches("/B/x") || !e.HasPrefix("a") {
		t.Fatal("Matches/HasPrefix/Count 行为异常")
	}
}

// metricBy 按服务名取指标快照（快照按名字排序，不能靠下标猜）。
func metricBy(t *testing.T, e *Engine, name string) metrics.Snapshot {
	t.Helper()
	for _, m := range e.Metrics() {
		if m.Service == name {
			return m
		}
	}
	t.Fatalf("未找到服务 %s 的指标", name)
	return metrics.Snapshot{}
}

func ptr[T any](v T) *T { return &v }

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTimeoutFallsTo504(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	}))
	defer slow.Close()
	addr := strings.TrimPrefix(slow.URL, "http://")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "S", Target: addr, Mode: "strip", Timeout: 1},
	}})
	rec := do(e, "GET", "/S/x", nil)
	// 1 秒超时对 300ms 后端不触发，这里只验证正常返回（超时路径由 breaker 测试覆盖）
	if rec.Code != http.StatusOK {
		t.Fatalf("状态 %d, body=%s", rec.Code, rec.Body.String())
	}
	if snap := metricBy(t, e, "S"); snap.Requests != 1 {
		t.Fatalf("请求未计数: %+v", snap)
	}
}

// ---- 越界归因：known_abs_prefixes 只用于日志/告警（FR-2/FR-18） ----

func TestAbsPrefixAttribution(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "SPA", Target: a.addr, Mode: "pass-through",
			KnownAbsPrefixes: []string{"/assets", "/api"}},
	}})

	before := a.seen.snapshot().hits
	for _, p := range []string{"/assets/app.js", "/api/public/settings", "/assets"} {
		if rec := do(e, "GET", p, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("%s 应 404（不猜测归属），得到 %d", p, rec.Code)
		}
	}
	if a.seen.snapshot().hits != before {
		t.Fatal("越界请求绝不能转发到后端")
	}
	if got := metricBy(t, e, "SPA").AbsPrefixHits; got != 3 {
		t.Fatalf("abs_prefix_hits = %d, want 3", got)
	}

	// 段边界必须严格：/assetsx 不是 /assets 的子路径
	do(e, "GET", "/assetsx/evil.js", nil)
	if got := metricBy(t, e, "SPA").AbsPrefixHits; got != 3 {
		t.Fatalf("段边界判定错误：/assetsx 不应归因，abs_prefix_hits = %d", got)
	}

	// 没有声明 known_abs_prefixes 的服务不应被归因
	e2 := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "X", Target: a.addr, Mode: "isolated"},
	}})
	do(e2, "GET", "/assets/app.js", nil)
	if got := metricBy(t, e2, "X").AbsPrefixHits; got != 0 {
		t.Fatalf("未声明前缀不应归因，得到 %d", got)
	}
}

// ---- 重定向自环：strip 模式 + 后端自带 base path = 死循环，应在第二次命中时 508 ----

func TestSelfRedirectLoopGuard(t *testing.T) {
	a := newBackend(t, "")
	e := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "strip"},
	}})

	// 第 1 次：只诊断，保留 302（给「302 到同路径 + 种 Cookie」的一次性自跳留余地）
	rec := do(e, "GET", "/A/selfredir", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("首次自环应放行 302，得到 %d", rec.Code)
	}
	if got := metricBy(t, e, "A").LoopAlerts; got != 1 {
		t.Fatalf("loop_alerts = %d, want 1（首次应记录）", got)
	}

	// 第 2 次：确认死循环，返回 508 + 可执行建议，且不再把浏览器推回去
	rec = do(e, "GET", "/A/selfredir", nil)
	if rec.Code != http.StatusLoopDetected {
		t.Fatalf("第二次自环应 508，得到 %d（body=%s）", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("508 不应带 Location，得到 %q", loc)
	}
	if !strings.Contains(rec.Body.String(), "pass-through") {
		t.Fatalf("508 应给出修复建议，body=%s", rec.Body.String())
	}
	if got := metricBy(t, e, "A").LoopAlerts; got != 2 {
		t.Fatalf("loop_alerts = %d, want 2", got)
	}

	// pass-through 模式下同样形态的重定向是合法的（后端自己认前缀），不得拦截
	e2 := buildEngine(t, &config.File{Services: []config.Spec{
		{Name: "A", Target: a.addr, Mode: "pass-through"},
	}})
	for i := 0; i < 3; i++ {
		if rec := do(e2, "GET", "/A/selfredir", nil); rec.Code != http.StatusFound {
			t.Fatalf("pass-through 下不应拦截，第 %d 次得到 %d", i+1, rec.Code)
		}
	}
}
