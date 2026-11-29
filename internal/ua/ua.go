// Package ua 解析 User-Agent，得到操作系统、浏览器、设备类型与自动化标记。
//
// 纯字符串匹配、零依赖：只覆盖实际会遇到的常见族系，未识别时返回 "未知"，
// 不做过度猜测（宁可标未知，也不把 Chrome 误判成 Safari 这类）。
package ua

import "strings"

// Info 是一条 User-Agent 的解析结果。
type Info struct {
	OS      string `json:"os"`      // Windows / macOS / iOS / Android / Linux / HarmonyOS / 未知
	OSVer   string `json:"os_ver"`  // 主版本，如 "10"、"14"、"17"
	Browser string `json:"browser"` // Chrome / Edge / Safari / Firefox / 微信 / QQ / 未知
	BrVer   string `json:"br_ver"`
	Device  string `json:"device"` // 桌面 / 手机 / 平板 / 爬虫 / 脚本 / 未知
	// Automated 标记明显的自动化/工具 UA（curl/python-requests/sqlmap 等），
	// 供攻击判定参考——正常浏览器不会带这些。
	Automated bool `json:"automated"`
	// Mobile 是便捷标记（Device 为手机或平板）。
	Mobile bool `json:"mobile"`
}

// botUA 是已知的爬虫/扫描器/脚本 UA 关键字（小写）。
// 这些不是"攻击"的充分条件，但是强信号，配合其它上下文再判定。
var botUA = []string{
	"sqlmap", "nikto", "nmap", "masscan", "zgrab", "nuclei", "acunetix",
	"python-requests", "python-urllib", "curl/", "wget/", "go-http-client",
	"java/", "okhttp", "apache-httpclient", "libwww-perl", "gobuster",
	"dirbuster", "wfuzz", "burp", "hydra", "metasploit", "nessus",
	"googlebot", "bingbot", "baiduspider", "yandexbot", "semrush", "ahrefs", "petalbot",
}

// Parse 解析 User-Agent。空字符串返回全"未知"。
func Parse(uaStr string) Info {
	var in Info
	u := strings.ToLower(strings.TrimSpace(uaStr))
	if u == "" {
		in.OS, in.Browser, in.Device = "未知", "未知", "未知"
		return in
	}
	in.Automated = looksAutomated(u)
	in.OS, in.OSVer = parseOS(u)
	in.Browser, in.BrVer = parseBrowser(u)
	in.Device = parseDevice(u, in)
	in.Mobile = in.Device == "手机" || in.Device == "平板"
	return in
}

func looksAutomated(u string) bool {
	for _, k := range botUA {
		if strings.Contains(u, k) {
			return true
		}
	}
	// 空 UA 或极短 UA 也常见于脚本
	return len(u) < 12
}

func parseOS(u string) (string, string) {
	switch {
	case strings.Contains(u, "windows"):
		// Windows NT 10.0 同时对应 Win10/11，无法从 UA 区分，统一标 10+
		if strings.Contains(u, "windows nt 10.0") {
			return "Windows", "10+"
		}
		if strings.Contains(u, "windows nt 6.3") {
			return "Windows", "8.1"
		}
		return "Windows", ""
	case strings.Contains(u, "iphone") || strings.Contains(u, "ipad") || strings.Contains(u, "ipod"):
		return "iOS", versionAfter(u, "os ")
	case strings.Contains(u, "android"):
		return "Android", versionAfter(u, "android ")
	case strings.Contains(u, "harmonyos") || strings.Contains(u, "openharmony"):
		return "HarmonyOS", ""
	case strings.Contains(u, "mac os x") || strings.Contains(u, "macintosh"):
		return "macOS", macVer(u)
	case strings.Contains(u, "linux"):
		return "Linux", ""
	case strings.Contains(u, "crkey"):
		return "ChromeOS", ""
	}
	return "未知", ""
}

func parseBrowser(u string) (string, string) {
	switch {
	// 顺序很重要：微信/QQ 内置浏览器 UA 里也含 Chrome/Safari，必须先判
	case strings.Contains(u, "micromessenger"):
		return "微信", versionAfter(u, "micromessenger/")
	case strings.Contains(u, "qqbrowser"):
		return "QQ浏览器", versionAfter(u, "qqbrowser/")
	case strings.Contains(u, "mqqbrowser") || strings.Contains(u, " qq/"):
		return "QQ", versionAfter(u, "qq/")
	case strings.Contains(u, "ucbrowser"):
		return "UC", versionAfter(u, "ucbrowser/")
	case strings.Contains(u, "quark"):
		return "夸克", versionAfter(u, "quark/")
	case strings.Contains(u, "edg/") || strings.Contains(u, "edge/"):
		return "Edge", versionAfter(u, "edg/")
	case strings.Contains(u, "opr/") || strings.Contains(u, "opera"):
		return "Opera", versionAfter(u, "opr/")
	case strings.Contains(u, "firefox/"):
		return "Firefox", versionAfter(u, "firefox/")
	case strings.Contains(u, "crios"):
		return "Chrome", versionAfter(u, "crios/")
	case strings.Contains(u, "chrome/") || strings.Contains(u, "chromium"):
		return "Chrome", versionAfter(u, "chrome/")
	case strings.Contains(u, "safari/"):
		return "Safari", versionAfter(u, "version/")
	case strings.Contains(u, "msie") || strings.Contains(u, "trident"):
		return "IE", ""
	}
	if looksAutomated(u) {
		return "脚本/工具", ""
	}
	return "未知", ""
}

func parseDevice(u string, in Info) string {
	// 爬虫优先于"脚本"：Googlebot/Bingbot 等 UA 也在 botUA 里被标 Automated，
	// 但它们的设备归属应是"爬虫"而非"脚本"。
	if strings.Contains(u, "bot") || strings.Contains(u, "spider") || strings.Contains(u, "crawler") ||
		strings.Contains(u, "slurp") || strings.Contains(u, "bingpreview") {
		return "爬虫"
	}
	if in.Automated {
		return "脚本"
	}
	if strings.Contains(u, "ipad") || strings.Contains(u, "tablet") ||
		(strings.Contains(u, "android") && !strings.Contains(u, "mobile")) {
		return "平板"
	}
	if strings.Contains(u, "mobile") || strings.Contains(u, "iphone") || strings.Contains(u, "android") {
		return "手机"
	}
	if in.OS == "未知" && in.Browser == "未知" {
		return "未知"
	}
	return "桌面"
}

// versionAfter 取 key 之后的版本号主段（到 '.' 或 ';' 或 ' ' 结束）。
func versionAfter(u, key string) string {
	i := strings.Index(u, key)
	if i < 0 {
		return ""
	}
	s := u[i+len(key):]
	end := len(s)
	for j, c := range s {
		if c == '.' || c == ';' || c == ' ' || c == ')' {
			end = j
			break
		}
	}
	return s[:end]
}

// macVer 从 "mac os x 10_15_7" 提取 "10.15"。
func macVer(u string) string {
	v := versionAfter(u, "mac os x ")
	if v == "" {
		return ""
	}
	v = strings.ReplaceAll(v, "_", ".")
	parts := strings.Split(v, ".")
	if len(parts) >= 2 {
		return parts[0] + "." + parts[1]
	}
	return v
}
