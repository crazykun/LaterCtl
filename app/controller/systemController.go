package controller

import (
	"later_ctl/app/common"
	"later_ctl/app/service"

	"github.com/gin-gonic/gin"
)

// SystemController 系统信息接口
type SystemController struct{}

func NewSystemController() *SystemController {
	return &SystemController{}
}

// Info 服务器基本信息（主机名、系统版本、启动时间、运行时长等）
func (s *SystemController) Info(c *gin.Context) {
	common.Success(c, service.GetSystemInfo())
}
