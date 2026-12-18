package service

import (
	"context"
	"fmt"
	"go_service/app/common"
	"go_service/app/config"
	"strings"
	"text/template"
	"time"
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
	Notify    NotifySettingsView             `json:"notify"`
	Templates []config.ServiceTemplateConfig `json:"templates"`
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
type SettingsService struct{}

func NewSettingsService() *SettingsService {
	return &SettingsService{}
}

// Get 获取系统配置
func (s *SettingsService) Get() *SettingsView {
	notifyCfg := config.NotifyConfig{}
	if config.GlobalConfig != nil {
		notifyCfg = config.GlobalConfig.Notify
	}

	urls := make([]string, len(notifyCfg.URLs))
	copy(urls, notifyCfg.URLs)

	timeoutSeconds := int(notifyCfg.Timeout / time.Second)
	if timeoutSeconds <= 0 {
		timeoutSeconds = 5
	}

	return &SettingsView{
		Notify: NotifySettingsView{
			Enabled:        notifyCfg.Enabled,
			URLs:           urls,
			Template:       notifyCfg.Template,
			CIURLTemplate:  notifyCfg.CIURLTemplate,
			TimeoutSeconds: timeoutSeconds,
		},
		Templates: config.GetServiceTemplates(),
	}
}

// GetTemplates 获取当前生效的启动脚本模板
func (s *SettingsService) GetTemplates() []config.ServiceTemplateConfig {
	return config.GetServiceTemplates()
}

// SaveNotify 保存消息通知配置
func (s *SettingsService) SaveNotify(req *SaveNotifySettingsRequest) error {
	cfg, err := buildNotifyConfig(req)
	if err != nil {
		return err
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
