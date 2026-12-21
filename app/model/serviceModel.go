package model

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	// RecordStatusDeleted 服务记录已软删除
	RecordStatusDeleted = 0
	// RecordStatusActive 服务记录正常
	RecordStatusActive = 1
)

type ServiceModel struct {
	Id              int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	Name            string    `json:"name" gorm:"type:varchar(100);not null;uniqueIndex" binding:"required"`
	Title           string    `json:"title" gorm:"type:varchar(200)"`
	Dir             string    `json:"dir" gorm:"type:varchar(500)" binding:"required"`
	CmdStart        string    `json:"cmd_start" gorm:"type:text;not null"`
	CmdStop         string    `json:"cmd_stop" gorm:"type:text"`
	CmdRestart      string    `json:"cmd_restart" gorm:"type:text"`
	PreRestartCmd   string    `json:"pre_restart_cmd" gorm:"type:varchar(500)"`
	Port            int64     `json:"port" gorm:"not null" binding:"min=0,max=65535"`
	HealthCheckUrl  string    `json:"health_check_url" gorm:"type:varchar(500)"`                // 健康检查URL
	AutoRestart     bool      `json:"auto_restart" gorm:"default:false"`                        // 是否自动重启
	NotifyEnabled   *bool     `json:"notify_enabled" gorm:"type:tinyint(1);not null;default:1"` // 是否发送更新通知
	Status          int       `json:"service_status" gorm:"type:tinyint(1);not null;default:1"` // 记录状态：1正常 0已删除（软删除）
	MaxRestartCount int       `json:"max_restart_count" gorm:"default:3"`                       // 最大重启次数
	RestartInterval int       `json:"restart_interval" gorm:"default:30"`                       // 重启间隔(秒)
	Remark          string    `json:"remark" gorm:"type:text"`
	WebhookToken    string    `json:"webhook_token" gorm:"type:varchar(100);not null;default:''"`
	WebhookBranch   string    `json:"webhook_branch" gorm:"type:varchar(100);not null;default:'dev'"`
	NotifyUrls      string    `json:"notify_urls" gorm:"type:text"`
	CreatedAt       time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

type ServiceStatusModel struct {
	ServiceModel
	Status  int    `json:"status"`   // 0: 停止, 1: 运行中
	Pid     string `json:"pid"`      // 进程ID
	Process string `json:"process"`  // 进程名称
	RepoUrl string `json:"repo_url"` // 项目仓库网页地址（由 git origin 远程地址推导）
}

func (s ServiceModel) TableName() string {
	return "ctl_service"
}

// IsCommandless 是否为无需进程管理的项目（如 PHP-FPM，启动/停止/重启命令均为空）
func (s *ServiceModel) IsCommandless() bool {
	return strings.TrimSpace(s.CmdStart) == "" &&
		strings.TrimSpace(s.CmdStop) == "" &&
		strings.TrimSpace(s.CmdRestart) == ""
}

// NotificationsEnabled 是否发送更新通知，未设置时默认开启
func (s *ServiceModel) NotificationsEnabled() bool {
	return s.NotifyEnabled == nil || *s.NotifyEnabled
}

// Validate 验证服务模型数据
func (s *ServiceModel) Validate() error {
	if s.Name == "" {
		return fmt.Errorf("服务名称不能为空")
	}
	if s.Dir == "" {
		return fmt.Errorf("工作目录不能为空")
	}
	if s.Port < 0 || s.Port > 65535 {
		return fmt.Errorf("端口号必须在0-65535之间")
	}
	if !s.IsCommandless() && s.Port <= 0 {
		return fmt.Errorf("端口号必须在1-65535之间")
	}
	return nil
}

// 自动添加时间
func (s *ServiceModel) BeforeCreate(tx *gorm.DB) (err error) {
	s.CreatedAt = time.Now()
	s.UpdatedAt = time.Now()
	return
}
