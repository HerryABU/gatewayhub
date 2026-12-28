package projects

import (
	"fmt"
	"strings"
	"sync"

	"gorm.io/gorm"

	"gatewayhub/internal/models"
	"gatewayhub/internal/proxy"
	"gatewayhub/internal/unified"
)

// Service 项目配置服务：保存项目后即时协调原生路径路由与统一网关经典站点。
type Service struct {
	db      *gorm.DB
	store   *Store
	proxy   *proxy.Manager
	uni     *unified.Engine
	mu      sync.Mutex
}

func NewService(db *gorm.DB, proxyMgr *proxy.Manager, uni *unified.Engine) *Service {
	return &Service{db: db, store: NewStore(db), proxy: proxyMgr, uni: uni}
}

func (s *Service) List() ([]Project, error) {
	return s.store.List()
}

func (s *Service) Get(id uint) (*Project, error) {
	return s.store.Get(id)
}

// Save 校验并保存项目，随后热加载生效
func (s *Service) Save(p Project) (*Project, error) {
	if errs := Validate(p); len(errs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errs, "；"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p.Mode = strings.ToLower(strings.TrimSpace(p.Mode))
	p.Name = strings.TrimSpace(p.Name)
	p.Prefix = strings.Trim(strings.TrimSpace(p.Prefix), "/")
	// 路径式转发名冲突先于落库检查，避免保存失败后残留孤儿项目
	if p.Mode == ModePath && p.Enabled {
		var count int64
		if err := s.db.Model(&models.Route{}).
			Where("prefix = ? AND (project_id = ? OR project_id <> ?)", p.Prefix, 0, p.ID).
			Count(&count).Error; err != nil {
			return nil, err
		}
		if count > 0 {
			return nil, fmt.Errorf("路径式转发名 %q 已被占用，请更换转发名或在「路由管理」中删除旧路由", p.Prefix)
		}
	}
	saved, err := s.store.Save(p)
	if err != nil {
		return nil, err
	}
	if err := s.reconcileLocked(); err != nil {
		return nil, err
	}
	return saved, nil
}

func (s *Service) Delete(id uint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.Delete(id); err != nil {
		return err
	}
	return s.reconcileLocked()
}

func (s *Service) SetEnabled(id uint, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.SetEnabled(id, enabled); err != nil {
		return err
	}
	return s.reconcileLocked()
}

// Reload 从数据库重新协调（服务启动或手动刷新时调用）
func (s *Service) Reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reconcileLocked()
}

// reconcileLocked 把项目表同步到两套运行时：
//   - path 模式 → models.Route + proxy.Manager（路径式反代与响应改写）
//   - classic 模式 → unified.Profile + unified.Engine（经典域名/路径反代）
func (s *Service) reconcileLocked() error {
	list, err := s.store.List()
	if err != nil {
		return err
	}
	activePath := map[uint]Project{}
	for _, p := range list {
		if p.Mode == ModePath && p.Enabled {
			activePath[p.ID] = p
		}
	}

	// 1. 同步已有的项目路由（更新或清理）
	var owned []models.Route
	if err := s.db.Where("project_id <> ?", 0).Find(&owned).Error; err != nil {
		return err
	}
	seen := map[uint]bool{}
	for _, r := range owned {
		p, ok := activePath[r.ProjectID]
		if !ok {
			if err := s.removeRoute(r); err != nil {
				return err
			}
			continue
		}
		seen[p.ID] = true
		if err := s.upsertRoute(p, &r); err != nil {
			return err
		}
	}
	// 2. 新增项目路由
	for _, p := range activePath {
		if seen[p.ID] {
			continue
		}
		if err := s.upsertRoute(p, nil); err != nil {
			return err
		}
	}

	// 3. 经典项目合并为一份 unified.Profile 并热加载
	profile := CompileClassic(list)
	if len(profile.Sites) > 0 {
		if s.uni == nil {
			return fmt.Errorf("统一网关引擎未初始化")
		}
		if _, err := s.uni.Apply(profile, "projects", "", true); err != nil {
			return err
		}
	} else if s.uni != nil {
		// 仅清理由项目管理器生成的配置，不覆盖用户手工导入的统一配置
		if rec, err := unified.LoadProfileRecord(s.uni, 0); err == nil && rec.SourceFormat == "projects" {
			_ = s.uni.Deactivate()
		}
	}
	return nil
}

func (s *Service) upsertRoute(p Project, existing *models.Route) error {
	route, err := CompilePath(p)
	if err != nil {
		return err
	}
	if existing != nil {
		route.ID = existing.ID
		route.CreatedAt = existing.CreatedAt
		if err := s.db.Model(&models.Route{}).Where("id = ?", existing.ID).Updates(map[string]any{
			"name": route.Name, "prefix": route.Prefix, "target": route.Target,
			"description": route.Description, "timeout": route.Timeout,
			"status": route.Status, "tls_skip_verify": route.TLSSkipVerify,
			"passthrough": route.Passthrough, "cookie_hat": route.CookieHat,
			"auto_config": route.AutoConfig, "project_id": p.ID,
		}).Error; err != nil {
			return err
		}
	} else {
		var count int64
		if err := s.db.Model(&models.Route{}).Where("prefix = ?", route.Prefix).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return fmt.Errorf("路径式转发名 %q 已被已有路由占用，请更换转发名", route.Prefix)
		}
		if err := s.db.Create(&route).Error; err != nil {
			return err
		}
	}
	if s.proxy != nil {
		if err := s.proxy.Upsert(route); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) removeRoute(r models.Route) error {
	if s.proxy != nil {
		s.proxy.Remove(r.Prefix)
	}
	return s.db.Delete(&models.Route{}, r.ID).Error
}
