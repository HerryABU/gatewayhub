package projects

import (
	"fmt"
	"strings"

	"gatewayhub/internal/models"
)

// CompilePath 把「路径式反向代理」项目编译为 GatewayHub 原生路由。
// 路径式保留 GatewayHub 全部特色能力：响应改写、运行期 shim、Cookie 帽子、自动探测等。
func CompilePath(p Project) (models.Route, error) {
	if len(p.Backends) == 0 {
		return models.Route{}, fmt.Errorf("项目 %s 缺少后端地址", p.Name)
	}
	prefix := strings.Trim(strings.TrimSpace(p.Prefix), "/")
	target := strings.TrimSpace(p.Backends[0].URL)
	if sub := strings.TrimSpace(p.Options.BackendPath); sub != "" {
		target = strings.TrimSuffix(target, "/") + "/" + strings.TrimPrefix(sub, "/")
	}
	o := p.Options
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 5
	}
	autoConfig := true
	if o.AutoConfig != nil {
		autoConfig = *o.AutoConfig
	}
	status := models.StatusInactive
	if p.Enabled {
		status = models.StatusActive
	}
	return models.Route{
		Name:          p.Name,
		Prefix:        prefix,
		Target:        target,
		Description:   p.Description,
		Timeout:       timeout,
		Status:        status,
		TLSSkipVerify: o.TLSSkipVerify,
		Passthrough:   o.Passthrough,
		CookieHat:     o.CookieHat,
		AutoConfig:    autoConfig,
		ProjectID:     p.ID,
	}, nil
}
