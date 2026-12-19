package controller

import (
	"later_ctl/app/common"
	"later_ctl/app/global"
	"later_ctl/app/model"
	"later_ctl/app/service"
	"strconv"

	"github.com/gin-gonic/gin"
)

type ServiceController struct {
	serviceService *service.ServiceService
	logService     *service.LogService
}

func NewServiceController() *ServiceController {
	db := global.GetDefaultDb()
	return &ServiceController{
		serviceService: service.NewServiceService(db),
		logService:     service.NewLogService(db),
	}
}

func (s *ServiceController) Index(c *gin.Context) {
	c.HTML(200, "index.html", gin.H{})
}

// ListDirectories 列出服务器目录（用于选择项目目录）
func (s *ServiceController) ListDirectories(c *gin.Context) {
	result, err := service.ListDirectories("", c.Query("path"))
	if err != nil {
		common.Error(c, err.Error())
		return
	}
	common.Success(c, result)
}

// Logs 查看服务最近操作日志
func (s *ServiceController) Logs(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.Error(c, "无效的ID参数")
		return
	}

	limit, err := strconv.Atoi(c.DefaultQuery("limit", "30"))
	if err != nil || limit <= 0 || limit > 200 {
		limit = 30
	}

	logs, err := s.logService.GetServiceLogs(c.Request.Context(), id, limit)
	if err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	common.Success(c, logs)
}

func (s *ServiceController) Add(c *gin.Context) {
	var serviceModel model.ServiceModel
	if err := c.ShouldBindJSON(&serviceModel); err != nil {
		common.Error(c, "参数异常: "+err.Error())
		return
	}

	if err := s.serviceService.CreateService(c.Request.Context(), &serviceModel); err != nil {
		common.HandleBusinessError(c, err)
		return
	}

	common.Success(c, gin.H{"id": serviceModel.Id})
}

func (s *ServiceController) FindById(c *gin.Context) {
	id := c.Param("id")
	serviceId, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		common.Error(c, "无效的ID参数")
		return
	}

	serviceModel, err := s.serviceService.GetServiceById(c.Request.Context(), serviceId)
	if err != nil {
		common.HandleBusinessError(c, err)
		return
	}

	common.Success(c, serviceModel)
}

func (s *ServiceController) FindByName(c *gin.Context) {
	name := c.Param("key")
	if name == "" {
		common.Error(c, "服务名称不能为空")
		return
	}

	serviceModel, err := s.serviceService.GetServiceByName(c.Request.Context(), name)
	if err != nil {
		common.HandleBusinessError(c, err)
		return
	}

	common.Success(c, serviceModel)
}

func (s *ServiceController) FindAll(c *gin.Context) {
	// 支持分页查询
	var req model.ServiceListRequest
	if err := c.ShouldBindQuery(&req); err != nil {
		// 如果绑定失败，使用默认参数
		req = model.ServiceListRequest{Page: 1, PageSize: 100}
	}

	// 如果没有分页参数，获取所有服务
	if req.Page == 0 && req.PageSize == 0 {
		services, err := s.serviceService.GetAllServicesWithStatus(c.Request.Context())
		if err != nil {
			common.HandleBusinessError(c, err)
			return
		}
		common.Success(c, services)
		return
	}

	// 分页查询
	response, err := s.serviceService.ListServices(c.Request.Context(), &req)
	if err != nil {
		common.HandleBusinessError(c, err)
		return
	}

	common.Paginate(c, response.List, response.Total, response.Page, response.Size)
}

func (s *ServiceController) DeleteById(c *gin.Context) {
	id := c.Param("id")
	serviceId, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		common.Error(c, "无效的ID参数")
		return
	}

	if err := s.serviceService.DeleteService(c.Request.Context(), serviceId); err != nil {
		common.HandleBusinessError(c, err)
		return
	}

	common.Success(c, gin.H{"deleted": true})
}

func (s *ServiceController) Update(c *gin.Context) {
	var serviceModel model.ServiceModel
	if err := c.ShouldBindJSON(&serviceModel); err != nil {
		common.Error(c, "参数异常: "+err.Error())
		return
	}

	if serviceModel.Id <= 0 {
		common.Error(c, "无效的服务ID")
		return
	}

	if err := s.serviceService.UpdateService(c.Request.Context(), &serviceModel); err != nil {
		common.HandleBusinessError(c, err)
		return
	}

	common.Success(c, gin.H{"id": serviceModel.Id})
}
