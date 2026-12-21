package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"later_ctl/app/common"
	"later_ctl/app/model"
	"later_ctl/pkg/utils"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

type ServiceService struct {
	db    *gorm.DB
	mutex sync.RWMutex // 读写锁保护并发操作
}

func NewServiceService(db *gorm.DB) *ServiceService {
	return &ServiceService{
		db: db,
	}
}

// CreateService 创建服务
func (s *ServiceService) CreateService(ctx context.Context, service *model.ServiceModel) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	// 自动识别项目命令；Go 项目使用 LaterCtl 共享启动脚本
	applyDetectedProjectCommands(service, false)
	// 无命令项目（PHP-FPM）端口留空时默认 80
	defaultCommandlessPort(service)

	// 验证服务数据
	if err := service.Validate(); err != nil {
		return common.WrapError(common.ErrCodeInvalidParam, "服务数据验证失败", err)
	}

	if strings.TrimSpace(service.WebhookToken) == "" {
		token, err := generateWebhookToken()
		if err != nil {
			return common.WrapError(common.ErrCodeDatabaseError, "生成Webhook令牌失败", err)
		}
		service.WebhookToken = token
	}
	if strings.TrimSpace(service.WebhookBranch) == "" {
		service.WebhookBranch = "dev"
	}
	service.NotifyUrls = strings.TrimSpace(service.NotifyUrls)
	service.PreRestartCmd = strings.TrimSpace(service.PreRestartCmd)

	// 检查端口是否已被占用（PHP-FPM 等无命令项目允许留空或共用端口）
	if err := s.checkPortAvailable(service, 0); err != nil {
		return err
	}

	// 检查服务名是否已存在
	if err := s.checkNameAvailable(service.Name, 0); err != nil {
		return err
	}
	if service.NotifyEnabled == nil {
		enabled := true
		service.NotifyEnabled = &enabled
	}
	service.Status = model.RecordStatusActive

	// 创建服务
	if err := s.db.WithContext(ctx).Create(service).Error; err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "创建服务失败", err)
	}

	return nil
}

// UpdateService 更新服务
func (s *ServiceService) UpdateService(ctx context.Context, service *model.ServiceModel) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if service.Id <= 0 {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "无效的服务ID")
	}

	// 更新时仅在三个命令都为空时自动识别，避免覆盖已有配置
	if strings.TrimSpace(service.CmdStart) == "" &&
		strings.TrimSpace(service.CmdStop) == "" &&
		strings.TrimSpace(service.CmdRestart) == "" {
		applyDetectedProjectCommands(service, false)
	}
	// 无命令项目（PHP-FPM）端口留空时默认 80
	defaultCommandlessPort(service)

	// 验证服务数据
	if err := service.Validate(); err != nil {
		return common.WrapError(common.ErrCodeInvalidParam, "服务数据验证失败", err)
	}

	// 检查服务是否存在（仅查询未删除服务）
	var existing model.ServiceModel
	if err := s.db.WithContext(ctx).Where("status = ?", model.RecordStatusActive).First(&existing, service.Id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return common.ErrServiceNotFound
		}
		return common.WrapError(common.ErrCodeDatabaseError, "查询服务失败", err)
	}

	// 检查端口是否被其他服务占用（PHP-FPM 等无命令项目允许留空或共用端口）
	if err := s.checkPortAvailable(service, service.Id); err != nil {
		return err
	}

	// 检查服务名是否被其他服务占用
	if err := s.checkNameAvailable(service.Name, service.Id); err != nil {
		return err
	}

	// 保留原Webhook令牌
	if strings.TrimSpace(service.WebhookToken) == "" {
		service.WebhookToken = existing.WebhookToken
	}
	if strings.TrimSpace(service.WebhookToken) == "" {
		token, err := generateWebhookToken()
		if err != nil {
			return common.WrapError(common.ErrCodeDatabaseError, "生成Webhook令牌失败", err)
		}
		service.WebhookToken = token
	}
	notifyEnabled := true
	if existing.NotifyEnabled != nil {
		notifyEnabled = *existing.NotifyEnabled
	}
	if service.NotifyEnabled != nil {
		notifyEnabled = *service.NotifyEnabled
	}
	service.NotifyEnabled = &notifyEnabled
	service.NotifyUrls = strings.TrimSpace(service.NotifyUrls)
	service.PreRestartCmd = strings.TrimSpace(service.PreRestartCmd)

	// 更新服务
	if err := s.db.WithContext(ctx).Model(&existing).Updates(service).Error; err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "更新服务失败", err)
	}
	// 确保布尔值和可清空的字段也能更新
	if err := s.db.WithContext(ctx).Model(&existing).Updates(map[string]interface{}{
		"title":            service.Title,
		"port":             service.Port,
		"auto_restart":     service.AutoRestart,
		"notify_enabled":   notifyEnabled,
		"webhook_token":    service.WebhookToken,
		"webhook_branch":   strings.TrimSpace(service.WebhookBranch),
		"notify_urls":      service.NotifyUrls,
		"cmd_start":        service.CmdStart,
		"cmd_stop":         service.CmdStop,
		"cmd_restart":      service.CmdRestart,
		"pre_restart_cmd":  service.PreRestartCmd,
		"health_check_url": service.HealthCheckUrl,
		"remark":           service.Remark,
	}).Error; err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "更新服务失败", err)
	}

	return nil
}

func generateWebhookToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// defaultCommandlessPort 无命令项目（PHP-FPM）端口留空时默认 80
func defaultCommandlessPort(service *model.ServiceModel) {
	if service != nil && service.IsCommandless() && service.Port == 0 {
		service.Port = 80
	}
}

// applyDetectedProjectCommands 根据项目目录自动识别启动 / 停止 / 重启命令
// Go 项目统一使用 LaterCtl 内置的共享启动脚本（scripts/go-start.sh），不再往业务项目目录写脚本
func applyDetectedProjectCommands(service *model.ServiceModel, overwrite bool) {
	detection, err := DetectProjectTemplate(service.Dir)
	if err != nil || detection.ProjectType == "unknown" {
		return
	}

	goProject := detection.ProjectType == "go"
	cmdStart := strings.TrimSpace(service.CmdStart)
	legacyGoStart := goProject && cmdStart == "./start.sh"
	useDetectedStart := overwrite || cmdStart == "" || legacyGoStart

	if useDetectedStart {
		service.CmdStart = detection.CmdStart
	}
	if overwrite ||
		strings.TrimSpace(service.CmdStop) == "" {
		service.CmdStop = detection.CmdStop
	}
	if overwrite ||
		strings.TrimSpace(service.CmdRestart) == "" {
		service.CmdRestart = detection.CmdRestart
	}

	if goProject && useDetectedStart {
		if _, _, err := GenerateGoStartScriptAt(service.Dir); err != nil {
			// 共享脚本生成失败不阻塞服务创建，用户仍可手动填写命令
			return
		}
		service.CmdStart = detection.CmdStart
	}
}

// GetServiceById 根据ID获取服务
func (s *ServiceService) GetServiceById(ctx context.Context, id int64) (*model.ServiceModel, error) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	var service model.ServiceModel
	if err := s.db.WithContext(ctx).Where("id = ? AND status = ?", id, model.RecordStatusActive).First(&service).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, common.ErrServiceNotFound
		}
		return nil, common.WrapError(common.ErrCodeDatabaseError, "查询服务失败", err)
	}

	return &service, nil
}

// GetServiceByName 根据名称获取服务
func (s *ServiceService) GetServiceByName(ctx context.Context, name string) (*model.ServiceModel, error) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	var service model.ServiceModel
	if err := s.db.WithContext(ctx).Where("name = ? AND status = ?", name, model.RecordStatusActive).First(&service).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, common.ErrServiceNotFound
		}
		return nil, common.WrapError(common.ErrCodeDatabaseError, "查询服务失败", err)
	}

	return &service, nil
}

// DeleteService 软删除服务（保留数据，将 status 置为 0）
func (s *ServiceService) DeleteService(ctx context.Context, id int64) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	// 在同一把锁内直接查询，避免再次调用 GetServiceById 触发读写锁重入死锁
	var service model.ServiceModel
	if err := s.db.WithContext(ctx).Where("id = ? AND status = ?", id, model.RecordStatusActive).First(&service).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return common.ErrServiceNotFound
		}
		return common.WrapError(common.ErrCodeDatabaseError, "查询服务失败", err)
	}

	// 检查服务是否正在运行（无命令项目不管理进程，跳过端口占用拦截）
	if !service.IsCommandless() {
		port := strconv.Itoa(int(service.Port))
		if isRunning, _ := utils.IsPortInUse(port); isRunning {
			return common.NewBusinessError(common.ErrCodeServiceRunning, "无法删除正在运行的服务，请先停止服务")
		}
	}

	// 软删除：仅更新状态，不物理删除记录
	if err := s.db.WithContext(ctx).Model(&model.ServiceModel{}).
		Where("id = ?", id).
		Update("status", model.RecordStatusDeleted).Error; err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "删除服务失败", err)
	}

	return nil
}

// ListServices 获取服务列表
func (s *ServiceService) ListServices(ctx context.Context, req *model.ServiceListRequest) (*model.ServiceListResponse, error) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	// 设置默认分页参数
	if req.Page <= 0 {
		req.Page = 1
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}

	query := s.db.WithContext(ctx).Model(&model.ServiceModel{}).Where("status = ?", model.RecordStatusActive)

	// 按名称过滤
	if req.Name != "" {
		query = query.Where("name LIKE ?", "%"+req.Name+"%")
	}

	// 获取总数
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, common.WrapError(common.ErrCodeDatabaseError, "查询服务总数失败", err)
	}

	// 获取服务列表
	var services []model.ServiceModel
	offset := (req.Page - 1) * req.PageSize
	if err := query.Offset(offset).Limit(req.PageSize).Find(&services).Error; err != nil {
		return nil, common.WrapError(common.ErrCodeDatabaseError, "查询服务列表失败", err)
	}

	// 获取端口状态信息
	portList, err := utils.GetPortList()
	if err != nil {
		return nil, common.WrapError(common.ErrCodeCommandFailed, "获取端口状态失败", err)
	}

	// 构建带状态的服务列表
	var serviceStatuses []model.ServiceStatusModel
	for _, service := range services {
		status := s.buildServiceStatus(service, portList)

		// 按状态过滤
		if req.Status != nil && status.Status != *req.Status {
			continue
		}

		serviceStatuses = append(serviceStatuses, status)
	}

	return &model.ServiceListResponse{
		List:  serviceStatuses,
		Total: total,
		Page:  req.Page,
		Size:  req.PageSize,
	}, nil
}

// GetAllServicesWithStatus 获取所有服务及其状态
func (s *ServiceService) GetAllServicesWithStatus(ctx context.Context) ([]model.ServiceStatusModel, error) {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	var services []model.ServiceModel
	if err := s.db.WithContext(ctx).Where("status = ?", model.RecordStatusActive).Find(&services).Error; err != nil {
		return nil, common.WrapError(common.ErrCodeDatabaseError, "查询服务列表失败", err)
	}

	if len(services) == 0 {
		return []model.ServiceStatusModel{}, nil
	}

	// 获取端口状态信息
	portList, err := utils.GetPortList()
	if err != nil {
		return nil, common.WrapError(common.ErrCodeCommandFailed, "获取端口状态失败", err)
	}

	// 构建带状态的服务列表
	var serviceStatuses []model.ServiceStatusModel
	for _, service := range services {
		status := s.buildServiceStatus(service, portList)
		serviceStatuses = append(serviceStatuses, status)
	}

	return serviceStatuses, nil
}

// isPortConflict 判断端口是否冲突：无命令项目（PHP-FPM）之间允许共用端口（如 80）
func isPortConflict(candidate, existing *model.ServiceModel) bool {
	if candidate.Port <= 0 {
		return false
	}
	return !(candidate.IsCommandless() && existing.IsCommandless())
}

// checkPortAvailable 检查端口是否可用
func (s *ServiceService) checkPortAvailable(service *model.ServiceModel, excludeId int64) error {
	if service == nil || service.Port <= 0 {
		return nil
	}
	var existing []model.ServiceModel
	query := s.db.Where("port = ? AND status = ?", service.Port, model.RecordStatusActive)
	if excludeId > 0 {
		query = query.Where("id != ?", excludeId)
	}

	if err := query.Find(&existing).Error; err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "检查端口占用失败", err)
	}
	for i := range existing {
		if isPortConflict(service, &existing[i]) {
			return common.NewBusinessError(common.ErrCodePortInUse,
				fmt.Sprintf("端口 %d 已被服务 '%s' 占用", service.Port, existing[i].Name))
		}
	}

	return nil
}

// checkNameAvailable 检查服务名是否可用
func (s *ServiceService) checkNameAvailable(name string, excludeId int64) error {
	var existing model.ServiceModel
	query := s.db.Where("name = ? AND status = ?", name, model.RecordStatusActive)
	if excludeId > 0 {
		query = query.Where("id != ?", excludeId)
	}

	if err := query.First(&existing).Error; err == nil {
		return common.NewBusinessError(common.ErrCodeInvalidParam,
			fmt.Sprintf("服务名称 '%s' 已存在", name))
	} else if err != gorm.ErrRecordNotFound {
		return common.WrapError(common.ErrCodeDatabaseError, "检查服务名称失败", err)
	}

	return nil
}

// buildServiceStatus 构建服务状态信息
func (s *ServiceService) buildServiceStatus(service model.ServiceModel, portList map[string]map[string]interface{}) model.ServiceStatusModel {
	status := model.ServiceStatusModel{
		ServiceModel: service,
		Status:       0, // 默认停止状态
		Pid:          "",
		Process:      "",
		RepoUrl:      RepoWebURL(service.Dir),
	}

	port := strconv.Itoa(int(service.Port))
	if portInfo, exists := portList[port]; exists {
		status.Status = 1 // 运行状态
		if pid, ok := portInfo["pid"].(string); ok {
			status.Pid = pid
		}
		if process, ok := portInfo["process"].(string); ok {
			status.Process = process
		}
	}

	return status
}

// HealthCheck 健康检查
func (s *ServiceService) HealthCheck(ctx context.Context) map[string]interface{} {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	var total int64
	var running int64

	// 获取服务总数
	s.db.WithContext(ctx).Model(&model.ServiceModel{}).Where("status = ?", model.RecordStatusActive).Count(&total)

	// 获取运行中的服务数量
	services, err := s.GetAllServicesWithStatus(ctx)
	if err == nil {
		for _, service := range services {
			if service.Status == 1 {
				running++
			}
		}
	}

	return map[string]interface{}{
		"total_services":   total,
		"running_services": running,
		"stopped_services": total - running,
		"timestamp":        time.Now().Unix(),
	}
}
