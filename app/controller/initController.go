package controller

import (
	"later_ctl/app/common"
	"later_ctl/app/service"

	"github.com/gin-gonic/gin"
)

type InitController struct {
	initService *service.InitService
}

func NewInitController(initService *service.InitService) *InitController {
	return &InitController{
		initService: initService,
	}
}

// Index 初始化页面
func (s *InitController) Index(c *gin.Context) {
	c.HTML(200, "init.html", pageData())
}

// Status 获取当前数据库配置（不含密码）
func (s *InitController) Status(c *gin.Context) {
	common.Success(c, s.initService.Status())
}

// Test 测试数据库连接
func (s *InitController) Test(c *gin.Context) {
	var req service.InitDatabaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}

	if err := s.initService.TestConnection(c.Request.Context(), &req); err != nil {
		common.HandleBusinessError(c, err)
		return
	}

	common.Success(c, gin.H{"connected": true})
}

// Initialize 初始化数据库配置
func (s *InitController) Initialize(c *gin.Context) {
	var req service.InitDatabaseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}

	if err := s.initService.Initialize(c.Request.Context(), &req); err != nil {
		common.HandleBusinessError(c, err)
		return
	}

	common.Success(c, gin.H{"initialized": true})
}
