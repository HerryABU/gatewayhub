package projects

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"gatewayhub/internal/unified"
)

var prefixRe = regexp.MustCompile(`^[a-z][a-z0-9\-]*(\/[a-z][a-z0-9\-]*)*$`)

var reservedPrefixes = map[string]bool{
	"api": true, "assets": true, "static": true, "favicon": true,
}

// Validate 校验项目配置，返回人类可读错误列表
func Validate(p Project) []string {
	var errs []string
	p.Name = strings.TrimSpace(p.Name)
	if len(p.Name) < 2 || len(p.Name) > 60 {
		errs = append(errs, "项目名称须为 2-60 字符")
	}
	if p.Mode != ModePath && p.Mode != ModeClassic {
		errs = append(errs, "代理模式须选择「路径式反向代理」或「经典反向代理」")
	}
	if len(p.Backends) == 0 {
		errs = append(errs, "至少填写一个后端目标地址")
	}
	for i, b := range p.Backends {
		if _, err := url.Parse(strings.TrimSpace(b.URL)); err != nil || !strings.Contains(b.URL, "://") {
			errs = append(errs, fmt.Sprintf("第 %d 个后端地址 %q 需要完整 URL（如 http://127.0.0.1:8080）", i+1, b.URL))
		}
	}
	if p.Mode == ModePath {
		prefix := strings.Trim(strings.TrimSpace(p.Prefix), "/")
		if len(prefix) < 2 || len(prefix) > 60 || !prefixRe.MatchString(prefix) {
			errs = append(errs, "路径式转发名须为 2-60 字符，以小写字母开头，仅含小写字母/数字/连字符（可用 / 分级）")
		} else if reservedPrefixes[strings.Split(prefix, "/")[0]] {
			errs = append(errs, "转发名不能使用保留字 api / assets / static / favicon")
		}
		if len(p.Backends) > 1 {
			errs = append(errs, "路径式反向代理使用第一个后端；多节点负载均衡请切换到经典反向代理")
		}
	} else {
		if p.MatchType == "" {
			p.MatchType = "prefix"
		}
		if p.MatchType != "prefix" && p.MatchType != "exact" && p.MatchType != "regex" {
			errs = append(errs, "匹配类型须为 prefix / exact / regex")
		}
		if p.MatchType == "regex" && p.PathPattern != "" {
			if _, err := regexp.Compile(p.PathPattern); err != nil {
				errs = append(errs, "正则路径无效："+err.Error())
			}
		}
	}
	if p.Options.Timeout < 0 || p.Options.Timeout > 600 {
		errs = append(errs, "超时时间须在 0-600 秒之间")
	}
	if p.Options.RateLimit != "" {
		if _, err := unified.ParseRate(p.Options.RateLimit); err != nil {
			errs = append(errs, "限流格式错误（示例 10r/s）："+err.Error())
		}
	}
	if p.TLS.Enabled && p.TLS.CertFile != "" && p.TLS.KeyFile == "" {
		errs = append(errs, "启用自定义证书时须同时填写证书与私钥文件路径")
	}
	return errs
}
