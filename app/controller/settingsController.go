package controller

import (
	"later_ctl/app/common"
	"later_ctl/app/global"
	"later_ctl/app/service"

	"github.com/gin-gonic/gin"
)

type SettingsController struct {
	settingsService *service.SettingsService
}

func NewSettingsController() *SettingsController {
	return &SettingsController{
		settingsService: service.NewSettingsService(global.GetDefaultDb()),
	}
}

// Index 系统配置页面
func (s *SettingsController) Index(c *gin.Context) {
	c.HTML(200, "settings.html", gin.H{})
}

// Get 获取系统配置
func (s *SettingsController) Get(c *gin.Context) {
	common.Success(c, s.settingsService.Get())
}

// GetTemplates 获取启动脚本模板列表
func (s *SettingsController) GetTemplates(c *gin.Context) {
	common.Success(c, s.settingsService.GetTemplates())
}

// SaveBasic 保存基础配置
func (s *SettingsController) SaveBasic(c *gin.Context) {
	var req service.SaveBasicSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	if err := s.settingsService.SaveBasic(&req); err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	common.Success(c, gin.H{"saved": true})
}

// SaveDatabase 保存数据库配置
func (s *SettingsController) SaveDatabase(c *gin.Context) {
	var req service.SaveDatabaseSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	if err := s.settingsService.SaveDatabase(&req); err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	common.Success(c, gin.H{"saved": true})
}

// SaveWebhook 保存Webhook配置
func (s *SettingsController) SaveWebhook(c *gin.Context) {
	var req service.SaveWebhookSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	if err := s.settingsService.SaveWebhook(&req); err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	common.Success(c, gin.H{"saved": true})
}

// SaveNotify 保存通知机器人配置
func (s *SettingsController) SaveNotify(c *gin.Context) {
	var req service.SaveNotifySettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	if err := s.settingsService.SaveNotify(&req); err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	common.Success(c, gin.H{"saved": true})
}

// TestNotify 发送测试通知
func (s *SettingsController) TestNotify(c *gin.Context) {
	var req service.SaveNotifySettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	if err := s.settingsService.TestNotify(c.Request.Context(), &req); err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	common.Success(c, gin.H{"sent": true})
}

// SaveTemplates 保存启动脚本模板
func (s *SettingsController) SaveTemplates(c *gin.Context) {
	var req service.SaveTemplatesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	if err := s.settingsService.SaveTemplates(&req); err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	common.Success(c, gin.H{"saved": true})
}
