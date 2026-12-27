package unified

import (
	"bufio"
	"compress/gzip"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// headerWriter 延迟应用响应头改写，保证 middleware / 反向代理 / 静态文件都能生效
type headerWriter struct {
	http.ResponseWriter
	headers map[string]string
	removed map[string]bool
	wrote   bool
}

func (h *headerWriter) WriteHeader(code int) {
	if h.wrote {
		return
	}
	h.wrote = true
	for k := range h.removed {
		h.ResponseWriter.Header().Del(k)
	}
	for k, v := range h.headers {
		h.ResponseWriter.Header().Set(k, v)
	}
	h.ResponseWriter.WriteHeader(code)
}

func (h *headerWriter) Write(b []byte) (int, error) {
	if !h.wrote {
		h.WriteHeader(http.StatusOK)
	}
	return h.ResponseWriter.Write(b)
}

func (h *headerWriter) Flush() {
	if !h.wrote {
		h.WriteHeader(http.StatusOK)
	}
	if f, ok := h.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (h *headerWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := h.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

// gzipWriter 按需压缩响应（跳过 WebSocket 101 / SSE）
type gzipWriter struct {
	http.ResponseWriter
	gz      *gzip.Writer
	enabled bool
	wrote   bool
}

func newGzipWriter(w http.ResponseWriter) *gzipWriter {
	return &gzipWriter{ResponseWriter: w, gz: gzip.NewWriter(w)}
}

func (g *gzipWriter) WriteHeader(code int) {
	if g.wrote {
		return
	}
	g.wrote = true
	if g.enabled && code != http.StatusSwitchingProtocols && code < 300 {
		g.ResponseWriter.Header().Set("Content-Encoding", "gzip")
		g.ResponseWriter.Header().Del("Content-Length")
		g.ResponseWriter.Header().Add("Vary", "Accept-Encoding")
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipWriter) Write(b []byte) (int, error) {
	if !g.wrote {
		g.WriteHeader(http.StatusOK)
	}
	if g.enabled {
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipWriter) Flush() {
	if !g.wrote {
		g.WriteHeader(http.StatusOK)
	}
	if g.enabled {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipWriter) Close() error {
	if g.wrote && g.enabled {
		return g.gz.Close()
	}
	return nil
}

func (g *gzipWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	g.enabled = false
	if hj, ok := g.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

func shouldGzip(req *http.Request, cp *compiledProfile, names []string) bool {
	if !cp.profile.Globals.Gzip {
		return false
	}
	if strings.EqualFold(req.Header.Get("Upgrade"), "websocket") {
		return false
	}
	accept := req.Header.Get("Accept-Encoding")
	return strings.Contains(accept, "gzip")
}

// tokenBucket 按 IP/Host 维度的令牌桶限流
type tokenBucket struct {
	rate   float64
	burst  float64
	mu     sync.Mutex
	tokens map[string]float64
	last   map[string]time.Time
}

func newTokenBucket(rate float64, burst int) *tokenBucket {
	if rate <= 0 {
		rate = 10
	}
	if burst <= 0 {
		burst = 5
	}
	return &tokenBucket{rate: rate, burst: float64(burst), tokens: map[string]float64{}, last: map[string]time.Time{}}
}

func (tb *tokenBucket) Allow(key string) bool {
	tb.mu.Lock()
	defer tb.mu.Unlock()
	now := time.Now()
	last, ok := tb.last[key]
	if !ok {
		tb.tokens[key] = tb.burst - 1
		tb.last[key] = now
		return true
	}
	tokens := tb.tokens[key] + now.Sub(last).Seconds()*tb.rate
	if tokens > tb.burst {
		tokens = tb.burst
	}
	tb.last[key] = now
	if tokens < 1 {
		tb.tokens[key] = tokens
		return false
	}
	tb.tokens[key] = tokens - 1
	return true
}

// applyMiddleware 执行单条中间件；返回 false 表示已直接响应并终止请求
func (e *Engine) applyMiddleware(w *headerWriter, req *http.Request, rule *Rule, cp *compiledProfile, name string, m Middleware) bool {
	switch m.Type {
	case "body_limit":
		limitStr := firstNonEmpty(m.MaxBody, cp.profile.Globals.ClientMaxBodySize)
		limit, err := ParseSize(limitStr)
		if err != nil || limit <= 0 {
			return true
		}
		if req.ContentLength > limit {
			http.Error(w, "request entity too large", http.StatusRequestEntityTooLarge)
			return false
		}
		req.Body = http.MaxBytesReader(w, req.Body, limit)
	case "ip_allow":
		if !ipMatches(clientIP(req), m.CIDRs) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return false
		}
	case "ip_deny":
		if ipMatches(clientIP(req), m.CIDRs) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return false
		}
	case "basic_auth":
		if !checkBasicAuth(req, m.Users) {
			realm := firstNonEmpty(m.Realm, "Restricted")
			w.Header().Set("WWW-Authenticate", `Basic realm="`+strings.ReplaceAll(realm, `"`, "")+`"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return false
		}
	case "rate_limit":
		key := clientIP(req)
		if m.Key == "host" {
			key = req.Host
		} else if m.Key == "path" {
			key = req.URL.Path
		}
		if tb := cp.rateLimiters[name]; tb != nil && !tb.Allow(key) {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return false
		}
	case "cors":
		origin := req.Header.Get("Origin")
		if origin != "" && (len(m.AllowOrigins) == 0 || contains(m.AllowOrigins, "*") || contains(m.AllowOrigins, origin)) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", strings.Join(m.AllowMethods, ", "))
			w.Header().Set("Access-Control-Allow-Headers", strings.Join(m.AllowHeaders, ", "))
			if m.AllowCredentials {
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
			w.Header().Add("Vary", "Origin")
		}
		if req.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return false
		}
	case "headers":
		if m.Headers != nil {
			for k, v := range m.Headers.Request {
				req.Header.Set(k, expandTemplate(v, req))
			}
			for _, k := range m.Headers.RequestRemove {
				req.Header.Del(k)
			}
		}
	}
	return true
}

func sha1Sum(s string) []byte {
	sum := sha1.Sum([]byte(s))
	return sum[:]
}

func checkBasicAuth(req *http.Request, users map[string]string) bool {
	h := req.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Basic ") {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(h, "Basic "))
	if err != nil {
		return false
	}
	user, pass, ok := strings.Cut(string(raw), ":")
	if !ok {
		return false
	}
	want, exists := users[user]
	if !exists {
		return false
	}
	// htpasswd bcrypt（$2y$ → $2a$ 兼容 Go bcrypt）
	if strings.HasPrefix(want, "$2") {
		want = "$2a$" + want[4:]
		return bcrypt.CompareHashAndPassword([]byte(want), []byte(pass)) == nil
	}
	// {SHA} 前缀（nginx 常见）
	if strings.HasPrefix(want, "{SHA}") {
		sum := base64.StdEncoding.EncodeToString(sha1Sum(pass))
		return subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(want, "{SHA}")), []byte(sum)) == 1
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(pass)) == 1
}
