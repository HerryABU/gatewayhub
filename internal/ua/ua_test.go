package ua

import "testing"

func TestParseCommonClients(t *testing.T) {
	cases := []struct {
		name    string
		ua      string
		os      string
		browser string
		device  string
		automat bool
	}{
		{
			name: "Windows Chrome",
			ua:   "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
			os:   "Windows", browser: "Chrome", device: "桌面",
		},
		{
			name: "macOS Edg",
			ua:   "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
			os:   "macOS", browser: "Edge", device: "桌面",
		},
		{
			name: "iPhone Safari",
			ua:   "Mozilla/5.0 (iPhone; CPU iPhone OS 17_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.2 Mobile/15E148 Safari/604.1",
			os:   "iOS", browser: "Safari", device: "手机",
		},
		{
			name: "Android 微信",
			ua:   "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36 MicroMessenger/8.0.44",
			os:   "Android", browser: "微信", device: "手机",
		},
		{
			name: "iPad 平板",
			ua:   "Mozilla/5.0 (iPad; CPU OS 17_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.2 Safari/604.1",
			os:   "iOS", browser: "Safari", device: "平板",
		},
		{
			name: "curl 脚本",
			ua:   "curl/8.4.0",
			os:   "未知", browser: "脚本/工具", device: "脚本", automat: true,
		},
		{
			name: "sqlmap",
			ua:   "sqlmap/1.7.2#stable (https://sqlmap.org)",
			os:   "未知", browser: "脚本/工具", device: "脚本", automat: true,
		},
		{
			name: "Googlebot",
			ua:   "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
			os:   "未知", browser: "脚本/工具", device: "爬虫", automat: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Parse(c.ua)
			if got.OS != c.os {
				t.Errorf("OS=%q want %q", got.OS, c.os)
			}
			if got.Browser != c.browser {
				t.Errorf("Browser=%q want %q", got.Browser, c.browser)
			}
			if got.Device != c.device {
				t.Errorf("Device=%q want %q", got.Device, c.device)
			}
			if got.Automated != c.automat {
				t.Errorf("Automated=%v want %v", got.Automated, c.automat)
			}
		})
	}
}

// TestWeChatNotMistaken 微信内置浏览器 UA 同时含 Chrome/Safari，必须优先判成微信。
func TestWeChatNotMistaken(t *testing.T) {
	uaStr := "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 MicroMessenger/8.0.40(0x1800282a) NetType/WIFI Language/zh_CN"
	if got := Parse(uaStr).Browser; got != "微信" {
		t.Errorf("微信内置浏览器应判为微信，实际 %q", got)
	}
}

func TestParseEmpty(t *testing.T) {
	got := Parse("")
	if got.OS != "未知" || got.Browser != "未知" || got.Device != "未知" {
		t.Errorf("空 UA 应全未知: %+v", got)
	}
}

func TestWindowsVersion(t *testing.T) {
	got := Parse("Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/120.0")
	if got.OSVer != "10+" {
		t.Errorf("Win NT 10.0 应标 10+，实际 %q", got.OSVer)
	}
}
