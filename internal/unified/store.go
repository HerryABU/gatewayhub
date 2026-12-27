package unified

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"gatewayhub/internal/models"
)

type unifiedProfileRecord = models.UnifiedProfile

func toJSON(p Profile) ([]byte, error) {
	return json.MarshalIndent(p, "", "  ")
}

// UnmarshalProfile 解析数据库中保存的傻瓜式配置 JSON
func UnmarshalProfile(raw string, p *Profile) error {
	return json.Unmarshal([]byte(raw), p)
}

// ProfileRecord 已保存配置摘要（供 API / CLI / CUI / TUI 共用）
type ProfileRecord struct {
	ID           uint   `json:"id"`
	Name         string `json:"name"`
	SourceFormat string `json:"source_format"`
	Enabled      bool   `json:"enabled"`
	HasSource    bool   `json:"has_source"`
	UpdatedAt    string `json:"updated_at"`
}

func ListProfiles(e *Engine) ([]ProfileRecord, error) {
	if e.db == nil {
		return nil, fmt.Errorf("未连接数据库")
	}
	var rows []models.UnifiedProfile
	if err := e.db.Order("id desc").Limit(50).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ProfileRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, ProfileRecord{
			ID: r.ID, Name: r.Name, SourceFormat: r.SourceFormat,
			Enabled: r.Enabled, HasSource: r.Source != "",
			UpdatedAt: r.UpdatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return out, nil
}

// LoadProfileRecord 读取指定配置（id=0 表示当前生效配置）
func LoadProfileRecord(e *Engine, id uint) (*models.UnifiedProfile, error) {
	if e.db == nil {
		return nil, fmt.Errorf("未连接数据库")
	}
	var rec models.UnifiedProfile
	var err error
	if id == 0 {
		err = e.db.Where("enabled = ?", true).Order("id desc").First(&rec).Error
	} else {
		err = e.db.First(&rec, id).Error
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ActivateProfile 启用指定已保存配置并触发热加载
func ActivateProfile(e *Engine, id uint) error {
	rec, err := LoadProfileRecord(e, id)
	if err != nil {
		return err
	}
	var p Profile
	if err := json.Unmarshal([]byte(rec.Config), &p); err != nil {
		return err
	}
	err = e.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.UnifiedProfile{}).Where("enabled = ?", true).Update("enabled", false).Error; err != nil {
			return err
		}
		return tx.Model(&models.UnifiedProfile{}).Where("id = ?", id).Update("enabled", true).Error
	})
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.reloadLocked(p, fmt.Sprintf("activate-%d-%d", id, rec.UpdatedAt.UnixNano()))
	e.mu.Unlock()
	return nil
}

func formatProfileList(e *Engine) string {
	rows, err := ListProfiles(e)
	if err != nil {
		return "  读取失败：" + err.Error() + "\n"
	}
	var b strings.Builder
	if len(rows) == 0 {
		b.WriteString("  （暂无已保存配置）\n")
	}
	for _, r := range rows {
		b.WriteString(fmt.Sprintf("    #%d  %s  [%s]  %s\n", r.ID, r.Name, r.SourceFormat, enabledMark(r.Enabled)))
	}
	return b.String()
}

func formatStatus(st Status) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("  启用=%v  配置=%s  请求=%d  错误=%d  重载=%d\n",
		st.Enabled, st.Profile, st.Requests, st.Errors, st.Reloads))
	for _, u := range st.Upstreams {
		b.WriteString(fmt.Sprintf("  上游 %s（%s）\n", u.Name, u.Strategy))
		for _, s := range u.Servers {
			state := "UP"
			if s.Down || s.Unhealthy {
				state = "DOWN"
			}
			b.WriteString(fmt.Sprintf("    %-32s %-5s 权重=%d 命中=%d 活跃=%d\n",
				s.URL, state, s.Weight, s.Hits, s.Active))
		}
	}
	return b.String()
}
