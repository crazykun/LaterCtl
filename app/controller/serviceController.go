package controller

import (
	"errors"
	"later_ctl/app/common"
	"later_ctl/app/global"
	"later_ctl/app/model"
	"later_ctl/app/service"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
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

// DetectProject 识别项目类型和推荐命令
func (s *ServiceController) DetectProject(c *gin.Context) {
	result, err := service.DetectProjectDirectory(c.Query("path"))
	if err != nil {
		common.Error(c, err.Error())
		return
	}
	common.Success(c, result)
}

// GenerateStartScript 为 Go 项目生成通用启动脚本
func (s *ServiceController) GenerateStartScript(c *gin.Context) {
	var req struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}

	scriptPath, created, err := service.GenerateGoStartScript(req.Path)
	if err != nil {
		common.Error(c, err.Error())
		return
	}
	common.Success(c, gin.H{
		"script_path": scriptPath,
		"created":     created,
		"cmd_start":   "./start.sh",
	})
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

// serviceBindingError 将服务参数校验错误转换为可读提示
func serviceBindingError(err error) error {
	var validationErrors validator.ValidationErrors
	if errors.As(err, &validationErrors) {
		for _, item := range validationErrors {
			switch item.Field() {
			case "Name":
				return common.NewBusinessError(common.ErrCodeInvalidParam, "英文标识不能为空")
			case "Dir":
				return common.NewBusinessError(common.ErrCodeInvalidParam, "项目目录不能为空")
			case "CmdStart":
				return common.NewBusinessError(common.ErrCodeInvalidParam, "启动命令不能为空")
			case "Port":
				switch item.Tag() {
				case "required":
					return common.NewBusinessError(common.ErrCodeInvalidParam, "端口不能为空")
				case "min", "max":
					return common.NewBusinessError(common.ErrCodeInvalidParam, "端口必须在 1-65535 之间")
				}
			}
		}
		return common.NewBusinessError(common.ErrCodeInvalidParam, "服务参数校验失败")
	}
	return common.NewBusinessError(common.ErrCodeInvalidParam, "参数异常: "+err.Error())
}

func (s *ServiceController) Add(c *gin.Context) {
	var serviceModel model.ServiceModel
	if err := c.ShouldBindJSON(&serviceModel); err != nil {
		common.HandleBusinessError(c, serviceBindingError(err))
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
		common.HandleBusinessError(c, serviceBindingError(err))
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
