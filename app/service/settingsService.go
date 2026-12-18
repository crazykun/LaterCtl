package service

import (
	"context"
	"fmt"
	"later_ctl/app/common"
	"later_ctl/app/config"
	"strconv"
	"strings"
	"text/template"
	"time"

	"gorm.io/gorm"
)

// NotifySettingsView 通知配置视图
type NotifySettingsView struct {
	Enabled        bool     `json:"enabled"`
	URLs           []string `json:"urls"`
	Template       string   `json:"template"`
	CIURLTemplate  string   `json:"ci_url_template"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

// SettingsView 系统配置视图
type SettingsView struct {
	App       AppSettings                    `json:"app"`
	Server    ServerSettings                 `json:"server"`
	Database  DatabaseSettingsView           `json:"database"`
	Webhook   WebhookSettingsView            `json:"webhook"`
	Notify    NotifySettingsView             `json:"notify"`
	Templates []config.ServiceTemplateConfig `json:"templates"`
}

// AppSettings 应用配置
type AppSettings struct {
	Name        string `json:"name"`
	Mode        string `json:"mode"`
	Version     string `json:"version"`
	Environment string `json:"environment"`
}

// ServerSettings 服务器配置
type ServerSettings struct {
	Host                string `json:"host"`
	Port                string `json:"port"`
	ReadTimeoutSeconds  int    `json:"read_timeout_seconds"`
	WriteTimeoutSeconds int    `json:"write_timeout_seconds"`
	IdleTimeoutSeconds  int    `json:"idle_timeout_seconds"`
}

// DatabaseSettingsView 数据库配置视图
type DatabaseSettingsView struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Name        string `json:"name"`
	PasswordSet bool   `json:"password_set"`
}

// WebhookSettingsView Webhook配置视图
type WebhookSettingsView struct {
	Enabled        bool   `json:"enabled"`
	SecretTokenSet bool   `json:"secret_token_set"`
	Branch         string `json:"branch"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// SaveBasicSettingsRequest 保存基础配置请求
type SaveBasicSettingsRequest struct {
	App    AppSettings    `json:"app"`
	Server ServerSettings `json:"server"`
}

// SaveDatabaseSettingsRequest 保存数据库配置请求
type SaveDatabaseSettingsRequest struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	User          string `json:"user"`
	Password      string `json:"password"`
	ClearPassword bool   `json:"clear_password"`
	Name          string `json:"name"`
}

// SaveWebhookSettingsRequest 保存Webhook配置请求
type SaveWebhookSettingsRequest struct {
	Enabled          bool   `json:"enabled"`
	SecretToken      string `json:"secret_token"`
	ClearSecretToken bool   `json:"clear_secret_token"`
	Branch           string `json:"branch"`
	TimeoutSeconds   int    `json:"timeout_seconds"`
}

// SaveNotifySettingsRequest 保存通知配置请求
type SaveNotifySettingsRequest struct {
	Enabled        bool     `json:"enabled"`
	URLs           []string `json:"urls"`
	Template       string   `json:"template"`
	CIURLTemplate  string   `json:"ci_url_template"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

// SaveTemplatesRequest 保存启动脚本模板请求
type SaveTemplatesRequest struct {
	Templates []config.ServiceTemplateConfig `json:"templates"`
}

// SettingsService 系统配置服务
type SettingsService struct {
	db *gorm.DB
}

func NewSettingsService(db *gorm.DB) *SettingsService {
	return &SettingsService{db: db}
}

// Get 获取系统配置
func (s *SettingsService) Get() *SettingsView {
	cfg := &config.Config{}
	if config.GlobalConfig != nil {
		cfg = config.GlobalConfig
	}

	urls := make([]string, len(cfg.Notify.URLs))
	copy(urls, cfg.Notify.URLs)

	notifyTimeout := int(cfg.Notify.Timeout / time.Second)
	if notifyTimeout <= 0 {
		notifyTimeout = 5
	}
	webhookTimeout := int(cfg.Webhook.Timeout / time.Second)
	if webhookTimeout <= 0 {
		webhookTimeout = 60
	}

	dbCfg := cfg.Database["default"]
	return &SettingsView{
		App: AppSettings{
			Name:        cfg.App.Name,
			Mode:        cfg.App.Mode,
			Version:     cfg.App.Version,
			Environment: cfg.App.Environment,
		},
		Server: ServerSettings{
			Host:                cfg.Server.Host,
			Port:                cfg.Server.Port,
			ReadTimeoutSeconds:  durationSeconds(cfg.Server.ReadTimeout),
			WriteTimeoutSeconds: durationSeconds(cfg.Server.WriteTimeout),
			IdleTimeoutSeconds:  durationSeconds(cfg.Server.IdleTimeout),
		},
		Database: DatabaseSettingsView{
			Host:        dbCfg.Host,
			Port:        dbCfg.Port,
			User:        dbCfg.User,
			Name:        dbCfg.Name,
			PasswordSet: dbCfg.Password != "",
		},
		Webhook: WebhookSettingsView{
			Enabled:        cfg.Webhook.Enabled,
			SecretTokenSet: cfg.Webhook.SecretToken != "",
			Branch:         cfg.Webhook.Branch,
			TimeoutSeconds: webhookTimeout,
		},
		Notify: NotifySettingsView{
			Enabled:        cfg.Notify.Enabled,
			URLs:           urls,
			Template:       cfg.Notify.Template,
			CIURLTemplate:  cfg.Notify.CIURLTemplate,
			TimeoutSeconds: notifyTimeout,
		},
		Templates: config.GetServiceTemplates(),
	}
}

// GetTemplates 获取当前生效的启动脚本模板
func (s *SettingsService) GetTemplates() []config.ServiceTemplateConfig {
	return config.GetServiceTemplates()
}

// SaveBasic 保存应用与服务器配置
func (s *SettingsService) SaveBasic(req *SaveBasicSettingsRequest) error {
	app := config.AppConfig{
		Name:        strings.TrimSpace(req.App.Name),
		Mode:        strings.TrimSpace(req.App.Mode),
		Version:     strings.TrimSpace(req.App.Version),
		Environment: strings.TrimSpace(req.App.Environment),
	}
	if app.Name == "" {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "应用名称不能为空")
	}
	switch app.Mode {
	case "debug", "release", "test":
	default:
		return common.NewBusinessError(common.ErrCodeInvalidParam, "运行模式只能为 debug、release 或 test")
	}
	if app.Version == "" {
		app.Version = "1.0.0"
	}
	if app.Environment == "" {
		app.Environment = "development"
	}

	host := strings.TrimSpace(req.Server.Host)
	if host == "" {
		host = "0.0.0.0"
	}
	portStr := strings.TrimSpace(req.Server.Port)
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "服务端口必须在1-65535之间")
	}

	timeouts := []struct {
		name  string
		value int
	}{
		{"读超时", req.Server.ReadTimeoutSeconds},
		{"写超时", req.Server.WriteTimeoutSeconds},
		{"空闲超时", req.Server.IdleTimeoutSeconds},
	}
	for _, item := range timeouts {
		if item.value < 0 || item.value > 86400 {
			return common.NewBusinessError(common.ErrCodeInvalidParam, item.name+"必须在0-86400秒之间")
		}
	}

	server := config.ServerConfig{
		Host:         host,
		Port:         strconv.Itoa(port),
		ReadTimeout:  time.Duration(req.Server.ReadTimeoutSeconds) * time.Second,
		WriteTimeout: time.Duration(req.Server.WriteTimeoutSeconds) * time.Second,
		IdleTimeout:  time.Duration(req.Server.IdleTimeoutSeconds) * time.Second,
	}

	if s.db != nil {
		err := s.db.Transaction(func(tx *gorm.DB) error {
			if err := saveConfigValue(tx, configKeyApp, app, "应用配置"); err != nil {
				return err
			}
			return saveConfigValue(tx, configKeyServer, server, "服务器配置")
		})
		if err != nil {
			return common.WrapError(common.ErrCodeDatabaseError, "保存基础配置失败", err)
		}
		if config.GlobalConfig != nil {
			config.GlobalConfig.App = app
			config.GlobalConfig.Server = server
		}
		return nil
	}
	return config.UpdateBasicConfig(app, server)
}

// SaveDatabase 保存数据库配置
func (s *SettingsService) SaveDatabase(req *SaveDatabaseSettingsRequest) error {
	host := strings.TrimSpace(req.Host)
	user := strings.TrimSpace(req.User)
	name := strings.TrimSpace(req.Name)
	if host == "" {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "数据库主机不能为空")
	}
	if req.Port <= 0 || req.Port > 65535 {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "数据库端口必须在1-65535之间")
	}
	if user == "" {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "数据库用户名不能为空")
	}
	if name == "" {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "数据库名不能为空")
	}
	if !databaseNamePattern.MatchString(name) {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "数据库名只能包含字母、数字和下划线")
	}

	dbCfg := config.DatabaseConfig{}
	if existing, err := config.GetDatabaseConfig("default"); err == nil && existing != nil {
		dbCfg = *existing
	}
	dbCfg.Host = host
	dbCfg.Port = req.Port
	dbCfg.User = user
	dbCfg.Name = name
	if req.Password != "" {
		dbCfg.Password = req.Password
	} else if req.ClearPassword {
		dbCfg.Password = ""
	}
	if dbCfg.MaxIdle <= 0 {
		dbCfg.MaxIdle = 10
	}
	if dbCfg.MaxOpen <= 0 {
		dbCfg.MaxOpen = 100
	}

	return config.UpdateDatabaseConfig(dbCfg)
}

// SaveWebhook 保存 Webhook 配置
func (s *SettingsService) SaveWebhook(req *SaveWebhookSettingsRequest) error {
	cfg := config.WebhookConfig{}
	if config.GlobalConfig != nil {
		cfg = config.GlobalConfig.Webhook
	}
	cfg.Enabled = req.Enabled
	cfg.Branch = strings.TrimSpace(req.Branch)
	if req.SecretToken != "" {
		cfg.SecretToken = req.SecretToken
	} else if req.ClearSecretToken {
		cfg.SecretToken = ""
	}

	timeoutSeconds := req.TimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = 60
	}
	if timeoutSeconds > 3600 {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "Webhook超时时间不能超过3600秒")
	}
	cfg.Timeout = time.Duration(timeoutSeconds) * time.Second

	if cfg.Enabled && cfg.SecretToken == "" {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "启用Webhook时必须配置secret_token")
	}

	if s.db != nil {
		if err := saveConfigValue(s.db, configKeyWebhook, cfg, "Webhook配置"); err != nil {
			return common.WrapError(common.ErrCodeDatabaseError, "保存Webhook配置失败", err)
		}
		if config.GlobalConfig != nil {
			config.GlobalConfig.Webhook = cfg
		}
		return nil
	}
	return config.UpdateWebhookConfig(cfg)
}

// SaveNotify 保存消息通知配置
func (s *SettingsService) SaveNotify(req *SaveNotifySettingsRequest) error {
	cfg, err := buildNotifyConfig(req)
	if err != nil {
		return err
	}
	if s.db != nil {
		if err := saveConfigValue(s.db, configKeyNotify, cfg, "消息通知配置"); err != nil {
			return common.WrapError(common.ErrCodeDatabaseError, "保存消息通知配置失败", err)
		}
		if config.GlobalConfig != nil {
			config.GlobalConfig.Notify = cfg
		}
		return nil
	}
	return config.UpdateNotifyConfig(cfg)
}

// TestNotify 使用当前请求配置发送一条测试消息
func (s *SettingsService) TestNotify(ctx context.Context, req *SaveNotifySettingsRequest) error {
	cfg, err := buildNotifyConfig(req)
	if err != nil {
		return err
	}
	if len(cfg.URLs) == 0 {
		return common.NewBusinessError(common.ErrCodeInvalidParam, "请至少配置一个机器人地址")
	}

	testCfg := cfg
	testCfg.Enabled = true

	data := NotifyData{
		ServiceId:    0,
		ServiceName:  "测试服务",
		Branch:       "dev",
		CommitSha:    "test1234567890",
		CommitShort:  "test1234",
		ProjectPath:  "owner/repo",
		ProjectUrl:   "https://github.com/owner/repo",
		ReleaseNotes: "测试发版说明",
		Action:       "restart",
		Status:       "success",
	}

	errs := NewNotifyService().Send(ctx, data, &testCfg)
	if len(errs) > 0 {
		msgs := make([]string, 0, len(errs))
		for _, item := range errs {
			msgs = append(msgs, item.Error())
		}
		return common.NewBusinessError(common.ErrCodeCommandFailed, "发送测试消息失败: "+strings.Join(msgs, "; "))
	}
	return nil
}

// SaveTemplates 保存启动脚本模板
func (s *SettingsService) SaveTemplates(req *SaveTemplatesRequest) error {
	templates, err := normalizeServiceTemplates(req.Templates)
	if err != nil {
		return err
	}
	if s.db != nil {
		if err := saveConfigValue(s.db, configKeyTemplates, templates, "启动脚本模板"); err != nil {
			return common.WrapError(common.ErrCodeDatabaseError, "保存启动脚本模板失败", err)
		}
		if config.GlobalConfig != nil {
			config.GlobalConfig.ServiceTemplates = templates
		}
		return nil
	}
	return config.UpdateServiceTemplates(templates)
}

func buildNotifyConfig(req *SaveNotifySettingsRequest) (config.NotifyConfig, error) {
	urls := make([]string, 0, len(req.URLs))
	seen := make(map[string]bool)
	for _, raw := range req.URLs {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if _, err := detectNotifyChannel(item); err != nil {
			return config.NotifyConfig{}, common.NewBusinessError(
				common.ErrCodeInvalidParam,
				fmt.Sprintf("机器人地址无效: %s (%v)", maskNotifyURL(item), err),
			)
		}
		if seen[item] {
			continue
		}
		seen[item] = true
		urls = append(urls, item)
	}

	timeoutSeconds := req.TimeoutSeconds
	if timeoutSeconds <= 0 {
		timeoutSeconds = 5
	}
	if timeoutSeconds > 300 {
		return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "通知超时时间不能超过300秒")
	}

	ciURLTemplate := strings.TrimSpace(req.CIURLTemplate)
	if ciURLTemplate != "" {
		if _, err := template.New("ci_url").Parse(ciURLTemplate); err != nil {
			return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "CI地址模板格式错误: "+err.Error())
		}
	}

	return config.NotifyConfig{
		Enabled:       req.Enabled,
		URLs:          urls,
		Template:      strings.TrimSpace(req.Template),
		CIURLTemplate: ciURLTemplate,
		Timeout:       time.Duration(timeoutSeconds) * time.Second,
	}, nil
}

func normalizeServiceTemplates(templates []config.ServiceTemplateConfig) ([]config.ServiceTemplateConfig, error) {
	if len(templates) == 0 {
		return nil, common.NewBusinessError(common.ErrCodeInvalidParam, "至少保留一个启动模板")
	}

	result := make([]config.ServiceTemplateConfig, 0, len(templates))
	seen := make(map[string]bool)
	for i, item := range templates {
		item.Name = strings.TrimSpace(item.Name)
		item.CmdStart = strings.TrimSpace(item.CmdStart)
		item.CmdStop = strings.TrimSpace(item.CmdStop)
		item.CmdRestart = strings.TrimSpace(item.CmdRestart)

		if item.Name == "" {
			return nil, common.NewBusinessError(common.ErrCodeInvalidParam, fmt.Sprintf("第 %d 个模板名称不能为空", i+1))
		}
		if item.CmdStart == "" {
			return nil, common.NewBusinessError(common.ErrCodeInvalidParam, fmt.Sprintf("模板 %s 的启动命令不能为空", item.Name))
		}
		if seen[item.Name] {
			return nil, common.NewBusinessError(common.ErrCodeInvalidParam, fmt.Sprintf("模板名称 %s 重复", item.Name))
		}
		seen[item.Name] = true
		result = append(result, item)
	}
	return result, nil
}

func durationSeconds(d time.Duration) int {
	if d < 0 {
		return 0
	}
	seconds := int(d / time.Second)
	if seconds == 0 && d > 0 {
		seconds = 1
	}
	return seconds
}
