package projects

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"gatewayhub/internal/models"
)

// Store 项目持久化
type Store struct {
	db *gorm.DB
}

func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Project 视图对象（把 JSON 字段展开成前端直接可用的结构）
type Project struct {
	ID          uint      `json:"id"`
	Name        string    `json:"name"`
	Mode        string    `json:"mode"`
	Enabled     bool      `json:"enabled"`
	Description string    `json:"description"`
	Prefix      string    `json:"prefix"`
	Domains     []string  `json:"domains"`
	Listen      string    `json:"listen"`
	MatchType   string    `json:"match_type"`
	PathPattern string    `json:"path_pattern"`
	Backends    []Backend `json:"backends"`
	Strategy    string    `json:"strategy"`
	TLS         TLS       `json:"tls"`
	Options     Options   `json:"options"`
	CreatedAt   string    `json:"created_at,omitempty"`
	UpdatedAt   string    `json:"updated_at,omitempty"`
}

// ToView 把数据库行转换为视图对象
func ToView(r models.Project) (Project, error) {
	p := Project{
		ID: r.ID, Name: r.Name, Mode: r.Mode, Enabled: r.Enabled,
		Description: r.Description, Prefix: r.Prefix,
		Listen: r.Listen, MatchType: r.MatchType, PathPattern: r.PathPattern,
		Strategy: r.Strategy,
	}
	if r.Domains != "" {
		for _, d := range strings.Split(r.Domains, ",") {
			if d = strings.TrimSpace(d); d != "" {
				p.Domains = append(p.Domains, d)
			}
		}
	}
	if r.Backends != "" {
		if err := json.Unmarshal([]byte(r.Backends), &p.Backends); err != nil {
			return p, fmt.Errorf("解析项目 %s 的后端列表失败: %w", r.Name, err)
		}
	}
	if r.TLS != "" {
		_ = json.Unmarshal([]byte(r.TLS), &p.TLS)
	}
	if r.Options != "" {
		_ = json.Unmarshal([]byte(r.Options), &p.Options)
	}
	if !r.CreatedAt.IsZero() {
		p.CreatedAt = r.CreatedAt.Format("2006-01-02 15:04:05")
	}
	if !r.UpdatedAt.IsZero() {
		p.UpdatedAt = r.UpdatedAt.Format("2006-01-02 15:04:05")
	}
	return p, nil
}

// ToRow 把视图对象展开为数据库行
func ToRow(p Project) (models.Project, error) {
	backends, err := json.Marshal(p.Backends)
	if err != nil {
		return models.Project{}, err
	}
	tls, err := json.Marshal(p.TLS)
	if err != nil {
		return models.Project{}, err
	}
	opts, err := json.Marshal(p.Options)
	if err != nil {
		return models.Project{}, err
	}
	return models.Project{
		ID: p.ID, Name: p.Name, Mode: p.Mode, Enabled: p.Enabled,
		Description: p.Description, Prefix: p.Prefix,
		Domains: strings.Join(p.Domains, ","), Listen: p.Listen,
		MatchType: p.MatchType, PathPattern: p.PathPattern,
		Backends: string(backends), Strategy: p.Strategy,
		TLS: string(tls), Options: string(opts),
	}, nil
}

func (s *Store) List() ([]Project, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("数据库未初始化")
	}
	var rows []models.Project
	if err := s.db.Order("id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(rows))
	for _, r := range rows {
		v, err := ToView(r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Store) Get(id uint) (*Project, error) {
	var row models.Project
	if err := s.db.First(&row, id).Error; err != nil {
		return nil, err
	}
	v, err := ToView(row)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (s *Store) Save(p Project) (*Project, error) {
	row, err := ToRow(p)
	if err != nil {
		return nil, err
	}
	if row.ID == 0 {
		if err := s.db.Create(&row).Error; err != nil {
			return nil, err
		}
	} else {
		if err := s.db.Model(&models.Project{}).Where("id = ?", row.ID).Updates(map[string]any{
			"name": row.Name, "mode": row.Mode, "enabled": row.Enabled,
			"description": row.Description, "prefix": row.Prefix,
			"domains": row.Domains, "listen": row.Listen,
			"match_type": row.MatchType, "path_pattern": row.PathPattern,
			"backends": row.Backends, "strategy": row.Strategy,
			"tls": row.TLS, "options": row.Options,
		}).Error; err != nil {
			return nil, err
		}
	}
	v, err := ToView(row)
	return &v, err
}

func (s *Store) Delete(id uint) error {
	return s.db.Delete(&models.Project{}, id).Error
}

func (s *Store) SetEnabled(id uint, enabled bool) error {
	return s.db.Model(&models.Project{}).Where("id = ?", id).Update("enabled", enabled).Error
}
