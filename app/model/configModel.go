package model

import "time"

// ConfigModel 系统配置表模型
type ConfigModel struct {
	Id          int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	ConfigKey   string    `json:"config_key" gorm:"type:varchar(100);not null;uniqueIndex:uk_config_key"`
	ConfigValue string    `json:"config_value" gorm:"type:longtext"`
	Description string    `json:"description" gorm:"type:varchar(255);default:''"`
	CreatedAt   time.Time `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"autoUpdateTime"`
}

func (ConfigModel) TableName() string {
	return "ctl_config"
}
