package unified

import (
	"crypto/tls"
	"fmt"
	"hash/fnv"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"gatewayhub/internal/reversesec"
)

type transportKey struct {
	timeoutSeconds int
	skipTLS        bool
}

func (e *Engine) transport(timeout time.Duration, skipTLS bool) *http.Transport {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	key := transportKey{timeoutSeconds: int(timeout.Seconds()), skipTLS: skipTLS}
	if v, ok := e.transports.Load(key); ok {
		return v.(*http.Transport)
	}
	tr := &http.Transport{
		DialContext: (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig: func() *tls.Config {
			if skipTLS {
				return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
			}
			return nil
		}(),
		MaxIdleConns:          512,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		ForceAttemptHTTP2:     true,
	}
	actual, _ := e.transports.LoadOrStore(key, tr)
	return actual.(*http.Transport)
}

func (e *Engine) serveProxy(w http.ResponseWriter, req *http.Request, cp *compiledProfile, site *compiledSite, rule *Rule) {
	up := cp.upstreams[rule.Upstream]
	if up == nil && rule.Target != "" {
		up = &compiledUpstream{spec: Upstream{Name: "inline", Strategy: "round_robin"}, servers: []*ServerState{{URL: rule.Target, Weight: 1}}}
	}
	if up == nil || len(up.servers) == 0 {
		http.Error(w, "no available upstream", http.StatusBadGateway)
		e.stats.Errors.Add(1)
		return
	}
	timeout, err := ParseDuration(firstNonEmpty(rule.Timeout, up.spec.Timeout, "10s"))
	if err != nil || timeout <= 0 {
		timeout = 10 * time.Second
	}
	tr := e.transport(timeout, rule.TLSSkipVerify || (up.spec.TLS != nil && up.spec.TLS.Enabled && up.spec.TLS.CertFile == ""))

	rp := &httputil.ReverseProxy{
		Transport:     &upstreamTransport{engine: e, up: up, base: tr, rule: rule},
		FlushInterval: -1,
		BufferPool:    poolBuffer{},
		Director: func(r *http.Request) {
			r.URL.RawQuery = reversesec.CleanQuery(r.URL.RawQuery)
			applyPathRewrite(r, rule.Rewrite)
			// 请求头改写
			for k, v := range rule.Headers.requestHeaders() {
				r.Header.Set(k, expandTemplate(v, r))
			}
			for _, k := range rule.Headers.requestRemove() {
				r.Header.Del(k)
			}
			// 转发头
			ip := clientIP(r)
			if prior := r.Header.Get("X-Forwarded-For"); prior != "" {
				ip = prior + ", " + ip
			}
			r.Header.Set("X-Forwarded-For", ip)
			r.Header.Set("X-Forwarded-Proto", func() string {
				if r.TLS != nil {
					return "https"
				}
				return "http"
			}())
			if r.Header.Get("X-Forwarded-Host") == "" {
				r.Header.Set("X-Forwarded-Host", r.Host)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode != http.StatusSwitchingProtocols {
				reversesec.SanitizeResponse(resp)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			e.stats.Errors.Add(1)
			log.Printf("[unified] 转发失败 %s %s: %v", r.Method, r.URL.Path, err)
			http.Error(w, "bad gateway", http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, req)
}

// upstreamTransport 负责负载均衡、被动健康标记与上游请求
type upstreamTransport struct {
	engine *Engine
	up     *compiledUpstream
	base   http.RoundTripper
	rule   *Rule
}

func (t *upstreamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	srv := t.pick(req)
	if srv == nil {
		return nil, fmt.Errorf("no healthy server in upstream %s", t.up.spec.Name)
	}
	u, err := url.Parse(srv.URL)
	if err != nil {
		return nil, err
	}
	req.URL.Scheme = u.Scheme
	req.URL.Host = u.Host
	if u.Path != "" && u.Path != "/" {
		req.URL.Path = strings.TrimSuffix(u.Path, "/") + req.URL.Path
	}
	switch t.up.spec.PassHost {
	case "upstream":
		req.Host = u.Host
	case "origin", "":
		// 默认保留浏览器原始 Host（对应 Nginx proxy_set_header Host $host / Traefik passHostHeader）
	default:
		if strings.HasPrefix(t.up.spec.PassHost, "rewrite:") {
			req.Host = strings.TrimPrefix(t.up.spec.PassHost, "rewrite:")
		}
	}
	srv.Active.Add(1)
	srv.Hits.Add(1)
	defer srv.Active.Add(-1)

	resp, err := t.base.RoundTrip(req)
	if err != nil || (resp != nil && resp.StatusCode >= 500) {
		t.markFail(srv)
	} else {
		srv.FailCount = 0
		srv.Unhealthy = false
	}
	return resp, err
}

func (t *upstreamTransport) markFail(srv *ServerState) {
	hc := t.up.spec.HealthCheck
	maxFails := 1
	ft := 10 * time.Second
	if hc != nil && hc.UnhealthyThreshold > 0 {
		maxFails = hc.UnhealthyThreshold
	}
	for _, s := range t.up.spec.Servers {
		if s.URL == srv.URL {
			if s.MaxFails > 0 {
				maxFails = s.MaxFails
			}
			if d, err := ParseDuration(s.FailTimeout); err == nil && d > 0 {
				ft = d
			}
			break
		}
	}
	srv.FailCount++
	if srv.FailCount >= maxFails {
		srv.Unhealthy = true
		srv.Until = time.Now().Add(ft)
	}
}

func (t *upstreamTransport) pick(req *http.Request) *ServerState {
	up := t.up
	// 按策略排序候选；被动熔断/unhealthy 的节点跳过，全部不可用时回退到 backup
	primary, backup := t.healthyServers(req)
	if len(primary) == 0 && len(backup) == 0 {
		// 全部熔断时做一次半开探测：放开所有节点
		for _, s := range up.servers {
			s.Until = time.Time{}
			s.Unhealthy = false
			s.FailCount = 0
		}
		primary, backup = t.healthyServers(req)
	}
	pool := primary
	if len(pool) == 0 {
		pool = backup
	}
	if len(pool) == 0 {
		return nil
	}
	switch up.spec.Strategy {
	case "least_conn":
		best := pool[0]
		for _, s := range pool[1:] {
			if s.Active.Load() < best.Active.Load() {
				best = s
			}
		}
		return best
	case "ip_hash":
		h := fnv.New32a()
		_, _ = h.Write([]byte(clientIP(req)))
		return pool[int(h.Sum32())%len(pool)]
	case "weighted":
		if len(up.weighted) > 0 {
			idx := up.rr.Add(1) - 1
			return up.weighted[idx%uint64(len(up.weighted))]
		}
	}
	idx := up.rr.Add(1) - 1
	return pool[idx%uint64(len(pool))]
}

func (t *upstreamTransport) healthyServers(req *http.Request) ([]*ServerState, []*ServerState) {
	now := time.Now()
	var primary, backup []*ServerState
	for _, s := range t.up.servers {
		if s.Down {
			continue
		}
		if s.Until.After(now) {
			continue
		}
		if s.Backup {
			backup = append(backup, s)
		} else {
			primary = append(primary, s)
		}
	}
	return primary, backup
}

func applyPathRewrite(req *http.Request, rw *PathRewrite) {
	if rw == nil {
		return
	}
	p := req.URL.Path
	if rw.Pattern != "" {
		re, err := compiledRegex(rw.Pattern)
		if err == nil {
			p = re.ReplaceAllString(p, rw.Replace)
		}
	}
	if rw.StripPrefix != "" {
		p = strings.TrimPrefix(p, rw.StripPrefix)
		if p == "" {
			p = "/"
		}
	}
	if rw.Prefix != "" {
		p = strings.TrimSuffix(rw.Prefix, "/") + "/" + strings.TrimPrefix(p, "/")
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	req.URL.Path = p
	req.URL.RawPath = ""
}

func (h *HeaderOps) requestHeaders() map[string]string {
	if h == nil {
		return nil
	}
	return h.Request
}

func (h *HeaderOps) requestRemove() []string {
	if h == nil {
		return nil
	}
	return h.RequestRemove
}

type poolBuffer struct{}

var proxyBufferPool = sync.Pool{New: func() any {
	b := make([]byte, 32*1024)
	return &b
}}

func (poolBuffer) Get() []byte  { return *proxyBufferPool.Get().(*[]byte) }
func (poolBuffer) Put(b []byte) { proxyBufferPool.Put(&b) }
