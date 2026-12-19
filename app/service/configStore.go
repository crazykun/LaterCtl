package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"later_ctl/app/config"
	"later_ctl/app/model"
	"log"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	configKeyApp       = "app"
	configKeyServer    = "server"
	configKeyNotify    = "notify"
	configKeyTemplates = "service_templates"
)

const createConfigTableSQL = "CREATE TABLE IF NOT EXISTS `ctl_config` (" +
	"`id` bigint(20) NOT NULL AUTO_INCREMENT," +
	"`config_key` varchar(100) NOT NULL COMMENT '配置键'," +
	"`config_value` longtext COMMENT '配置值(JSON)'," +
	"`description` varchar(255) DEFAULT '' COMMENT '配置描述'," +
	"`created_at` datetime NOT NULL DEFAULT current_timestamp() COMMENT '创建时间'," +
	"`updated_at` datetime NOT NULL DEFAULT current_timestamp() ON UPDATE current_timestamp() COMMENT '更新时间'," +
	"PRIMARY KEY (`id`)," +
	"UNIQUE KEY `uk_config_key` (`config_key`)" +
	") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='系统配置表'"

// EnsureConfigTable 确保系统配置表存在
func EnsureConfigTable(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("数据库未初始化")
	}
	return db.Exec(createConfigTableSQL).Error
}

// EnsureRuntimeSchema 确保配置表与服务Webhook字段存在，并为旧服务补齐令牌
func EnsureRuntimeSchema(db *gorm.DB) error {
	if err := EnsureConfigTable(db); err != nil {
		return err
	}

	migrator := db.Migrator()
	columns := []struct {
		field string
		name  string
	}{
		{"WebhookToken", "webhook_token"},
		{"WebhookBranch", "webhook_branch"},
		{"NotifyUrls", "notify_urls"},
		{"NotifyEnabled", "notify_enabled"},
		{"Status", "status"},
		{"PreRestartCmd", "pre_restart_cmd"},
	}
	for _, col := range columns {
		if !migrator.HasColumn(&model.ServiceModel{}, col.name) {
			if err := migrator.AddColumn(&model.ServiceModel{}, col.field); err != nil {
				return fmt.Errorf("补充服务表字段 %s 失败: %w", col.name, err)
			}
		}
	}

	var services []model.ServiceModel
	if err := db.Where("webhook_token = '' OR webhook_token IS NULL").Find(&services).Error; err != nil {
		return fmt.Errorf("查询待初始化Webhook令牌的服务失败: %w", err)
	}
	for _, svc := range services {
		token, err := generateWebhookToken()
		if err != nil {
			return err
		}
		if err := db.Model(&model.ServiceModel{}).Where("id = ?", svc.Id).Update("webhook_token", token).Error; err != nil {
			return fmt.Errorf("初始化服务 %d Webhook令牌失败: %w", svc.Id, err)
		}
	}
	if err := db.Model(&model.ServiceModel{}).
		Where("webhook_branch = '' OR webhook_branch IS NULL").
		Update("webhook_branch", "dev").Error; err != nil {
		return fmt.Errorf("初始化服务Webhook分支失败: %w", err)
	}

	// 旧版本自动识别曾为 EasySwoole 填充 server restart；
	// 部分 EasySwoole 版本不支持该命令，这里统一改为「停止 + 启动」。
	var easySwooleServices []model.ServiceModel
	if err := db.Where("cmd_restart LIKE ?", "%easyswoole server restart%").
		Find(&easySwooleServices).Error; err != nil {
		return fmt.Errorf("查询旧版EasySwoole重启命令失败: %w", err)
	}
	for _, svc := range easySwooleServices {
		detection, err := DetectProjectTemplate(svc.Dir)
		if err != nil || detection.ProjectType != "easyswoole" {
			continue
		}
		if err := db.Model(&model.ServiceModel{}).Where("id = ?", svc.Id).
			Update("cmd_restart", "").Error; err != nil {
			return fmt.Errorf("清理服务 %d 不支持的EasySwoole重启命令失败: %w", svc.Id, err)
		}
	}
	return nil
}

// LoadRuntimeConfigFromDB 从数据库加载关键配置并写入全局配置，表为空时用当前配置文件配置初始化
func LoadRuntimeConfigFromDB(db *gorm.DB) error {
	if db == nil || config.GlobalConfig == nil {
		return nil
	}
	if err := EnsureRuntimeSchema(db); err != nil {
		return err
	}
	return ApplyDatabaseConfig(db, config.GlobalConfig)
}

// ApplyDatabaseConfig 将数据库中的配置应用到指定配置对象
func ApplyDatabaseConfig(db *gorm.DB, cfg *config.Config) error {
	if db == nil || cfg == nil {
		return nil
	}
	if err := EnsureConfigTable(db); err != nil {
		return fmt.Errorf("创建配置表失败: %w", err)
	}

	if len(cfg.ServiceTemplates) == 0 {
		cfg.ServiceTemplates = config.DefaultServiceTemplates()
	}

	items := []struct {
		key         string
		description string
		value       interface{}
		target      interface{}
	}{
		{configKeyApp, "应用配置", cfg.App, &cfg.App},
		{configKeyServer, "服务器配置", cfg.Server, &cfg.Server},
		{configKeyNotify, "消息通知配置", cfg.Notify, &cfg.Notify},
		{configKeyTemplates, "启动脚本模板", cfg.ServiceTemplates, &cfg.ServiceTemplates},
	}

	for _, item := range items {
		found, err := getConfigValue(db, item.key, item.target)
		if err != nil {
			log.Printf("读取数据库配置 %s 失败: %v", item.key, err)
			continue
		}
		if !found {
			if err := saveConfigValue(db, item.key, item.value, item.description); err != nil {
				log.Printf("初始化数据库配置 %s 失败: %v", item.key, err)
			}
		}
	}
	return nil
}

func getConfigValue(db *gorm.DB, key string, dest interface{}) (bool, error) {
	var row model.ConfigModel
	err := db.Where("config_key = ?", key).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if row.ConfigValue == "" {
		return false, nil
	}
	if err := json.Unmarshal([]byte(row.ConfigValue), dest); err != nil {
		return true, fmt.Errorf("解析配置 %s 失败: %w", key, err)
	}
	return true, nil
}

func saveConfigValue(db *gorm.DB, key string, value interface{}, description string) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("序列化配置 %s 失败: %w", key, err)
	}
	row := model.ConfigModel{
		ConfigKey:   key,
		ConfigValue: string(data),
		Description: description,
	}
	return db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "config_key"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"config_value": string(data),
			"description":  description,
			"updated_at":   time.Now(),
		}),
	}).Create(&row).Error
}
