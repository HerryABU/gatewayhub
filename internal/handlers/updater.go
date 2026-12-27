package handlers

import (
	"strings"

	"github.com/gin-gonic/gin"

	"gatewayhub/internal/updater"
)

// UpdaterStatus GET /api/updater/status
func (h *Handler) UpdaterStatus(c *gin.Context) {
	if h.Updater == nil {
		h.fail(c, 3101, "更新管理器未初始化")
		return
	}
	h.ok(c, h.Updater.Status())
}

// UpdaterCheck POST /api/updater/check —— 查询 GitHub Release 最新版本
func (h *Handler) UpdaterCheck(c *gin.Context) {
	if h.Updater == nil {
		h.fail(c, 3101, "更新管理器未初始化")
		return
	}
	st, err := h.Updater.Check()
	if err != nil {
		h.fail(c, 3102, err.Error())
		return
	}
	h.ok(c, st)
}

// UpdaterInstall POST /api/updater/install —— 下载安装新版本（保留 .bak 备份）
func (h *Handler) UpdaterInstall(c *gin.Context) {
	if h.Updater == nil {
		h.fail(c, 3101, "更新管理器未初始化")
		return
	}
	st, err := h.Updater.Check()
	if err != nil {
		h.fail(c, 3102, err.Error())
		return
	}
	if !st.UpdateAvailable {
		h.okMsg(c, "当前已是最新版本 "+st.CurrentVersion)
		return
	}
	var req struct {
		AssetName string `json:"asset_name"`
	}
	_ = c.ShouldBindJSON(&req)
	var asset *updater.Asset
	if req.AssetName != "" {
		// 指定附件时从最新 Release 中按名称匹配
		rel, err := h.Updater.LatestRelease()
		if err != nil {
			h.fail(c, 3102, err.Error())
			return
		}
		for i := range rel.Assets {
			if strings.EqualFold(rel.Assets[i].Name, req.AssetName) {
				asset = &rel.Assets[i]
				break
			}
		}
		if asset == nil {
			h.fail(c, 3103, "未找到附件 "+req.AssetName)
			return
		}
	}
	msg, err := h.Updater.Install(asset)
	if err != nil {
		h.fail(c, 3104, err.Error())
		return
	}
	h.ok(c, gin.H{"message": msg, "status": h.Updater.Status()})
}

// UpdaterRestart POST /api/updater/restart —— 拉起新版本进程并退出当前进程
func (h *Handler) UpdaterRestart(c *gin.Context) {
	if h.Updater == nil {
		h.fail(c, 3101, "更新管理器未初始化")
		return
	}
	go h.Updater.RestartAndExit()
	h.okMsg(c, "正在重启")
}

// UpdaterRollback POST /api/updater/rollback —— 用 .bak 恢复上一版本
func (h *Handler) UpdaterRollback(c *gin.Context) {
	if h.Updater == nil {
		h.fail(c, 3101, "更新管理器未初始化")
		return
	}
	if err := h.Updater.Rollback(); err != nil {
		h.fail(c, 3104, err.Error())
		return
	}
	h.okMsg(c, "已回滚到上一版本，请重启生效")
}
