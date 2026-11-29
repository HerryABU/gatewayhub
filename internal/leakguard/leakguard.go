// Package leakguard 检测被代理服务的响应是否**泄露了不该外泄的内部信息**，
// 并按策略阻断或脱敏。
//
// 定位：这是防"意外数据暴露"（DLP 类）——后端把调试信息、内部地址、密钥
// 误发给公网。不是内容审查：只匹配高置信的敏感模式，正常业务内容一律放行。
package leakguard

import (
	"regexp"
	"strings"
)

// Kind 是泄露类型。
type Kind string

const (
	KindStack    Kind = "错误堆栈"
	KindInternal Kind = "内网地址"
	KindSecret   Kind = "密钥凭据"
	KindDebug    Kind = "调试信息"
)

// Finding 是一条命中。
type Finding struct {
	Kind   Kind   `json:"kind"`
	Sample string `json:"sample"` // 脱敏后的样本（供日志）
}

// Result 是一次扫描结果。
type Result struct {
	Hit      bool      `json:"hit"`
	Findings []Finding `json:"findings,omitempty"`
	// Worst 是最严重的类型（用于决定阻断还是脱敏）。
	Worst Kind `json:"worst,omitempty"`
}

var (
	// 错误堆栈：panic / stack trace / 常见框架异常输出
	stackRe = regexp.MustCompile(`(?i)(panic:|goroutine \d+ \[running\]|Traceback \(most recent call last\)|` +
		`at [a-zA-Z0-9_.$]+\([A-Za-z0-9_.]+\.java:\d+\)|` +
		`Stack trace:|SQLSTATE\[|Exception in thread|Microsoft OLE DB Provider|` +
		`You have an error in your SQL syntax|Unclosed quotation mark)`)

	// 内网地址：私网 IPv4 / localhost / .internal / 主机名带内网端口
	internalRe = regexp.MustCompile(`(?i)(\b10\.\d{1,3}\.\d{1,3}\.\d{1,3}\b|` +
		`\b192\.168\.\d{1,3}\.\d{1,3}\b|` +
		`\b172\.(1[6-9]|2[0-9]|3[01])\.\d{1,3}\.\d{1,3}\b|` +
		`\blocalhost:\d{2,5}\b|` +
		`\b[a-z0-9-]+\.internal(:\d+)?\b|` +
		`\b[a-z0-9-]+\.local:\d{2,5}\b)`)

	// 密钥凭据：云厂商 AK、私钥块、连接串带密码、JWT
	secretRe = regexp.MustCompile(`(?i)(AKIA[0-9A-Z]{16}|` +
		`-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----|` +
		`(mysql|postgres|postgresql|mongodb|redis|amqp)://[^:\s]+:[^@\s]+@|` +
		`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})`)

	// 调试信息：框架调试页/环境变量导出/内部配置键
	debugRe = regexp.MustCompile(`(?i)(DJANGO_SETTINGS_MODULE|APP_ENV\s*=\s*production.*SECRET|` +
		`Werkzeug Debugger|DEBUG\s*=\s*True|phpinfo\(\)|` +
		`<title>Swagger UI</title>.*try it out|Actuator.*heapdump)`)
)

// Scan 扫描响应体（仅 HTML/JSON/纯文本）。返回命中详情。
func Scan(body []byte, contentType string) Result {
	ct := strings.ToLower(contentType)
	if !(strings.Contains(ct, "text/") || strings.Contains(ct, "json") ||
		strings.Contains(ct, "javascript") || strings.Contains(ct, "xml")) {
		return Result{} // 二进制不扫
	}
	s := string(body)
	var r Result
	add := func(k Kind, re *regexp.Regexp) {
		if m := re.FindString(s); m != "" {
			r.Hit = true
			r.Findings = append(r.Findings, Finding{Kind: k, Sample: redact(m)})
		}
	}
	add(KindSecret, secretRe)
	add(KindStack, stackRe)
	add(KindInternal, internalRe)
	add(KindDebug, debugRe)
	if !r.Hit {
		return r
	}
	// 严重度排序：密钥 > 堆栈 > 内网 > 调试
	for _, k := range []Kind{KindSecret, KindStack, KindInternal, KindDebug} {
		for _, f := range r.Findings {
			if f.Kind == k {
				r.Worst = k
				return r
			}
		}
	}
	return r
}

// redact 把命中样本脱敏后用于日志：保留首尾少量字符，中间打码。
func redact(s string) string {
	if len(s) <= 8 {
		return "***"
	}
	if len(s) > 60 {
		s = s[:60]
	}
	return s[:4] + "***" + s[len(s)-2:]
}

// BlockPage 返回阻断时给浏览器的安全提示页（不泄露任何内部信息）。
func BlockPage(kind Kind) []byte {
	return []byte(`<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8">` +
		`<title>响应已阻断</title></head><body style="font-family:system-ui,sans-serif;` +
		`text-align:center;padding:60px 20px;color:#333">` +
		`<h2>该响应包含不应外泄的信息，已被网关阻断</h2>` +
		`<p style="color:#888;font-size:14px">类型：` + string(kind) + `</p>` +
		`<p style="color:#888;font-size:13px">如为误判，请在网关控制台调整泄露防护策略。</p>` +
		`</body></html>`)
}
