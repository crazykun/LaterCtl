package service

import (
	"context"
	"fmt"
	"later_ctl/app/common"
	"later_ctl/app/config"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
	"text/template"
	"time"

	"gorm.io/gorm"
)

// NotifySettingsView 通知配置视图
type NotifySettingsView struct {
	Enabled           bool                `json:"enabled"`
	URLs              []string            `json:"urls"`
	TitleTemplate     string              `json:"title_template"`
	Template          string              `json:"template"`
	FeishuTemplate    string              `json:"feishu_template"`
	FeishuFields      FeishuFieldSettings `json:"feishu_fields"`
	CIURLTemplate     string              `json:"ci_url_template"`
	ConsoleURL        string              `json:"console_url"`
	UserMap           string              `json:"user_map"`
	TimeoutSeconds    int                 `json:"timeout_seconds"`
	BatchDelaySeconds *float64            `json:"batch_delay_seconds"`
}

// FeishuFieldSettings 飞书卡片可选字段，nil 表示沿用默认显示
type FeishuFieldSettings struct {
	Repository *bool `json:"repository"`
	Branch     *bool `json:"branch"`
	Port       *bool `json:"port"`
	Directory  *bool `json:"directory"`
	Operator   *bool `json:"operator"`
	Time       *bool `json:"time"`
}

// SettingsView 系统配置视图
type SettingsView struct {
	App       AppSettings                    `json:"app"`
	Server    ServerSettings                 `json:"server"`
	Database  DatabaseSettingsView           `json:"database"`
	Notify    NotifySettingsView             `json:"notify"`
	Templates []config.ServiceTemplateConfig `json:"templates"`
}

// AppSettings 应用配置
type AppSettings struct {
	Name        string `json:"name"`
	Mode        string `json:"mode"`
	Version     string `json:"version"`
	Environment string `json:"environment"`
	DefaultRepo string `json:"default_repo"`
}

// ServerSettings 服务器配置
type ServerSettings struct {
	Host                string `json:"host"`
	Port                string `json:"port"`
	ServiceURL          string `json:"service_url"`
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

// SaveNotifySettingsRequest 保存通知配置请求
type SaveNotifySettingsRequest struct {
	Enabled           bool                `json:"enabled"`
	URLs              []string            `json:"urls"`
	TitleTemplate     string              `json:"title_template"`
	Template          string              `json:"template"`
	FeishuTemplate    string              `json:"feishu_template"`
	FeishuFields      FeishuFieldSettings `json:"feishu_fields"`
	CIURLTemplate     string              `json:"ci_url_template"`
	ConsoleURL        string              `json:"console_url"`
	UserMap           string              `json:"user_map"`
	TimeoutSeconds    int                 `json:"timeout_seconds"`
	BatchDelaySeconds *float64            `json:"batch_delay_seconds"`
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
	notifyBatchDelay := cfg.Notify.BatchDelay.Seconds()
	if cfg.Notify.BatchDelay == 0 && !cfg.Notify.BatchDelayExplicit {
		notifyBatchDelay = defaultNotifyBatchDelay.Seconds()
	}
	notifyTitleTemplate := strings.TrimSpace(cfg.Notify.TitleTemplate)
	if notifyTitleTemplate == "" {
		notifyTitleTemplate = defaultNotifyTitleTemplate
	}
	notifyTemplate := cfg.Notify.Template
	if strings.TrimSpace(notifyTemplate) == "" {
		notifyTemplate = defaultNotifyTemplate
	}

	dbCfg := cfg.Database["default"]
	return &SettingsView{
		App: AppSettings{
			Name:        cfg.App.Name,
			Mode:        cfg.App.Mode,
			Version:     cfg.App.Version,
			Environment: cfg.App.Environment,
			DefaultRepo: cfg.App.DefaultRepo,
		},
		Server: ServerSettings{
			Host:                cfg.Server.Host,
			Port:                cfg.Server.Port,
			ServiceURL:          cfg.Server.ServiceURL,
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
		Notify: NotifySettingsView{
			Enabled:           cfg.Notify.Enabled,
			URLs:              urls,
			TitleTemplate:     notifyTitleTemplate,
			Template:          notifyTemplate,
			FeishuTemplate:    cfg.Notify.FeishuTemplate,
			FeishuFields:      feishuFieldSettings(cfg.Notify.FeishuFields),
			CIURLTemplate:     cfg.Notify.CIURLTemplate,
			ConsoleURL:        cfg.Notify.ConsoleURL,
			UserMap:           cfg.Notify.UserMap,
			TimeoutSeconds:    notifyTimeout,
			BatchDelaySeconds: &notifyBatchDelay,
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
		DefaultRepo: strings.TrimSpace(req.App.DefaultRepo),
	}
	defaultRepo, err := normalizeDefaultRepoURL(req.App.DefaultRepo)
	if err != nil {
		return common.NewBusinessError(common.ErrCodeInvalidParam, err.Error())
	}
	app.DefaultRepo = defaultRepo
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
	serviceURL, err := normalizeServiceURL(req.Server.ServiceURL, portStr)
	if err != nil {
		return common.NewBusinessError(common.ErrCodeInvalidParam, err.Error())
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
		ServiceURL:   serviceURL,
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

	consoleBase := consoleBaseURLFromContext(ctx)
	if consoleBase == "" {
		consoleBase = resolveConsoleBaseURL(ctx)
	}
	if cfg.ConsoleURL != "" {
		consoleBase = cfg.ConsoleURL
	}

	data := NotifyData{
		ServiceId:    0,
		ServiceName:  "测试服务",
		Port:         9507,
		Dir:          "/data/wwwroot/demo-app",
		Branch:       "dev",
		CommitSha:    "test1234567890",
		CommitShort:  "test1234",
		CommitAuthor: "测试用户",
		ProjectPath:  "owner/repo",
		ProjectUrl:   "https://github.com/owner/repo",
		ConsoleUrl:   buildServiceConsoleURL(consoleBase, 0),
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

// normalizeServiceURL 规范化服务地址（用于生成 Webhook 地址）
// 支持域名或 IP；未带协议默认 http，未带端口时自动补上当前监听端口
func normalizeServiceURL(raw, serverPort string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	hadScheme := strings.Contains(raw, "://")
	if !hadScheme {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("服务地址格式不正确，请填写域名、IP 或完整地址")
	}
	if !hadScheme && u.Port() == "" && strings.TrimSpace(serverPort) != "" {
		u.Host = net.JoinHostPort(u.Hostname(), strings.TrimSpace(serverPort))
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func normalizeDefaultRepoURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("默认仓库地址必须是以http://或https://开头的完整地址")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func feishuFieldSettings(fields config.FeishuFields) FeishuFieldSettings {
	return FeishuFieldSettings(fields)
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

	titleTemplate := strings.TrimSpace(req.TitleTemplate)
	if titleTemplate != "" {
		if _, err := template.New("notify_title").Parse(titleTemplate); err != nil {
			return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "标题模板格式错误: "+err.Error())
		}
	}
	templateText := strings.TrimSpace(req.Template)
	if templateText != "" {
		if _, err := template.New("notify").Parse(templateText); err != nil {
			return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "通用模板格式错误: "+err.Error())
		}
	}
	feishuTemplate := strings.TrimSpace(req.FeishuTemplate)
	if feishuTemplate != "" {
		if _, err := template.New("feishu_template").Parse(feishuTemplate); err != nil {
			return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "飞书模板格式错误: "+err.Error())
		}
	}

	ciURLTemplate := strings.TrimSpace(req.CIURLTemplate)
	if ciURLTemplate != "" {
		if _, err := template.New("ci_url").Parse(ciURLTemplate); err != nil {
			return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "CI地址模板格式错误: "+err.Error())
		}
	}
	consoleURL, err := normalizeConsoleURL(req.ConsoleURL)
	if err != nil {
		return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, err.Error())
	}

	userMap := strings.TrimSpace(req.UserMap)
	if userMap != "" {
		if _, err := ParseNotifyUserMap(userMap); err != nil {
			return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "通知@映射格式错误: "+err.Error())
		}
	}

	batchDelaySeconds := defaultNotifyBatchDelay.Seconds()
	if req.BatchDelaySeconds != nil {
		batchDelaySeconds = *req.BatchDelaySeconds
	}
	if math.IsNaN(batchDelaySeconds) || math.IsInf(batchDelaySeconds, 0) || batchDelaySeconds < 0 || batchDelaySeconds > maxNotifyBatchDelay.Seconds() {
		return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "通知聚合等待时间必须在0-60秒之间")
	}
	if math.Abs(batchDelaySeconds*1000-math.Round(batchDelaySeconds*1000)) > 1e-9 {
		return config.NotifyConfig{}, common.NewBusinessError(common.ErrCodeInvalidParam, "通知聚合等待时间最多支持3位小数（毫秒）")
	}

	return config.NotifyConfig{
		Enabled:            req.Enabled,
		URLs:               urls,
		TitleTemplate:      titleTemplate,
		Template:           templateText,
		FeishuTemplate:     feishuTemplate,
		FeishuFields:       config.FeishuFields(req.FeishuFields),
		CIURLTemplate:      ciURLTemplate,
		ConsoleURL:         consoleURL,
		UserMap:            userMap,
		Timeout:            time.Duration(timeoutSeconds) * time.Second,
		BatchDelay:         time.Duration(math.Round(batchDelaySeconds*1000)) * time.Millisecond,
		BatchDelayExplicit: true,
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
