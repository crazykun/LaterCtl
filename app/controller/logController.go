package controller

import (
	"later_ctl/app/common"
	"later_ctl/app/global"
	"later_ctl/app/model"
	"later_ctl/app/service"

	"github.com/gin-gonic/gin"
)

type LogController struct {
	logService *service.LogService
}

func NewLogController() *LogController {
	return &LogController{
		logService: service.NewLogService(global.GetDefaultDb()),
	}
}

// Index 操作日志页面
func (l *LogController) Index(c *gin.Context) {
	c.HTML(200, "logs.html", pageData())
}

// List 分页查询操作日志
func (l *LogController) List(c *gin.Context) {
	var req model.LogListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}

	resp, err := l.logService.ListLogs(c.Request.Context(), &req)
	if err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	common.Success(c, resp)
}
