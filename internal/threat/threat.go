// Package threat 做基于上下文行为的攻击判定。
//
// 设计原则：**多信号加权，不做单条规则即判**。单个可疑特征（如路径里有 ".."）
// 可能来自正常业务，直接拦截会误杀；只有当多个信号同时出现、或命中高置信特征
// 时才升为"攻击"。判定结果用于日志标注与可选的阻断。
package threat

import (
	"net/url"
	"strings"
	"sync"
	"time"

	"gatewayhub/internal/ua"
)

// Level 是威胁等级。
type Level string

const (
	LevelNone   Level = ""
	LevelSuspic Level = "可疑" // 有信号但不足以判攻击
	LevelAttack Level = "攻击"
)

// Signal 是一条命中的信号（供日志解释"为什么判成攻击"）。
type Signal struct {
	Kind   string `json:"kind"`   // 信号类别
	Detail string `json:"detail"` // 具体内容（已截断）
	Weight int    `json:"weight"` // 权重
}

// Result 是一次判定的结果。
type Result struct {
	Level   Level    `json:"level"`
	Type    string   `json:"type"` // 攻击类型（扫描/注入/穿越/爆破…）
	Score   int      `json:"score"`
	Signals []Signal `json:"signals,omitempty"`
}

// 高置信路径：命中即视为扫描探测（这些路径正常业务几乎不会请求）。
var scanPaths = []string{
	"/.env", "/.git", "/.svn", "/.DS_Store", "/wp-admin", "/wp-login",
	"/phpmyadmin", "/adminer", "/config.php.bak", "/backup.zip",
	"/.aws/credentials", "/server-status", "/actuator/env", "/actuator/heapdump",
	"/console/login", "/solr/admin", "/jenkins/script", "/owa/auth",
	"/cgi-bin/", "/vendor/phpunit", "/telescope/requests",
}

// 注入/穿越特征（正则式字符串判断，避免引入重量级依赖）。
var injectMarkers = []string{
	"' or '1'='1", "union select", "sleep(", "benchmark(",
	"<script", "javascript:", "onerror=", "../../", "..%2f", "%2e%2e/",
	"etc/passwd", "cmd.exe", "/bin/sh", "${jndi:", "() { :; }",
}

// Tracker 维护按 IP 的行为窗口，用于"高频失败""扫描聚合"这类跨请求判断。
type Tracker struct {
	mu   sync.Mutex
	seen map[string]*ipState
	ttl  time.Duration
}

type ipState struct {
	failures  int // 最近窗口内的 4xx/5xx 次数
	scans     int // 最近窗口内命中扫描路径的次数
	lastSeen  time.Time
	firstSeen time.Time
}

// NewTracker 创建行为跟踪器；window 为统计窗口。
func NewTracker(window time.Duration) *Tracker {
	if window <= 0 {
		window = time.Minute
	}
	return &Tracker{seen: map[string]*ipState{}, ttl: window}
}

// maxScanPathLen 防止超长路径拖慢匹配。
const maxScanPathLen = 2048

// Judge 综合上下文判定一次请求：
//   - method/path/query/ua 是本次请求特征
//   - statusCode 为 0 表示"尚未知"（请求阶段判定时）
//   - clientIP 用于跨请求聚合
func (t *Tracker) Judge(clientIP, method, reqPath, rawQuery, userAgent string, statusCode int) Result {
	var signals []Signal
	add := func(kind, detail string, w int) {
		if len(detail) > 120 {
			detail = detail[:120]
		}
		signals = append(signals, Signal{Kind: kind, Detail: detail, Weight: w})
	}

	lowerPath := strings.ToLower(reqPath)
	if len(lowerPath) > maxScanPathLen {
		lowerPath = lowerPath[:maxScanPathLen]
	}
	lowerQuery, _ := url.QueryUnescape(strings.ToLower(rawQuery))

	// 1) 扫描路径（高置信，直接判攻击）
	for _, p := range scanPaths {
		if strings.Contains(lowerPath, p) {
			add("扫描路径", p, 60)
			break
		}
	}

	// 2) 注入/穿越特征（按出现条数累加）
	hits := 0
	for _, m := range injectMarkers {
		if strings.Contains(lowerPath, m) || strings.Contains(lowerQuery, m) {
			add("注入/穿越", m, 25)
			hits++
		}
	}

	// 3) UA 是脚本/工具（强信号但不是攻击充分条件）
	u := ua.Parse(userAgent)
	if u.Automated {
		add("自动化客户端", userAgent, 15)
	}

	// 4) 异常 HTTP 方法
	switch strings.ToUpper(method) {
	case "PUT", "DELETE", "TRACE", "CONNECT", "PATCH":
		add("非常规方法", method, 10)
	}

	// 5) 跨请求聚合：高频失败 / 高频扫描
	score := 0
	for _, s := range signals {
		score += s.Weight
	}
	if clientIP != "" {
		t.mu.Lock()
		st := t.seen[clientIP]
		now := time.Now()
		if st == nil || now.Sub(st.firstSeen) > t.ttl {
			st = &ipState{firstSeen: now}
			t.seen[clientIP] = st
		}
		st.lastSeen = now
		if statusCode >= 400 {
			st.failures++
		}
		for _, p := range scanPaths {
			if strings.Contains(lowerPath, p) {
				st.scans++
				break
			}
		}
		failures, scans := st.failures, st.scans
		t.mu.Unlock()

		if failures >= 20 {
			add("高频失败", "窗口内 4xx/5xx ≥ 20", 30)
			score += 30
		}
		if scans >= 3 {
			add("扫描聚合", "窗口内扫描路径 ≥ 3 次", 40)
			score += 40
		}
	}

	// 判定：≥60 判攻击；≥30 判可疑
	res := Result{Level: LevelNone, Signals: signals, Score: score}
	switch {
	case score >= 60:
		res.Level = LevelAttack
		res.Type = classify(signals, hits, lowerPath)
	case score >= 30:
		res.Level = LevelSuspic
		res.Type = "可疑行为"
	}
	if res.Level == LevelNone {
		res.Signals = nil // 无误报时不带信号，避免日志膨胀
	}
	return res
}

// classify 归纳攻击类型，供日志与面板展示。
func classify(signals []Signal, injectHits int, path string) string {
	for _, s := range signals {
		switch s.Kind {
		case "扫描路径", "扫描聚合":
			return "扫描探测"
		}
	}
	if injectHits > 0 {
		if strings.Contains(path, "..") || strings.Contains(path, "etc/passwd") || strings.Contains(path, "cmd.exe") {
			return "路径穿越"
		}
		return "注入尝试"
	}
	for _, s := range signals {
		if s.Kind == "高频失败" {
			return "爆破/枚举"
		}
	}
	return "异常访问"
}

// Sweep 清理过期 IP 状态（可定期调用，防内存增长）。
func (t *Tracker) Sweep() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	n := 0
	for ip, st := range t.seen {
		if now.Sub(st.lastSeen) > t.ttl*2 {
			delete(t.seen, ip)
			n++
		}
	}
	return n
}
