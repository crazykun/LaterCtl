package service

import (
	"go_service/app/common"
	"go_service/app/config"
	"strings"
	"testing"
	"time"
)

func TestBuildNotifyConfig(t *testing.T) {
	req := &SaveNotifySettingsRequest{
		Enabled: true,
		URLs: []string{
			" https://open.feishu.cn/open-apis/bot/v2/hook/abc ",
			"https://open.feishu.cn/open-apis/bot/v2/hook/abc",
			"",
			"https://oapi.dingtalk.com/robot/send?access_token=xyz",
		},
		Template:       " 服务={{.ServiceName}} ",
		CIURLTemplate:  " https://github.com/{{.ProjectPath}}/actions ",
		TimeoutSeconds: 0,
	}
	cfg, err := buildNotifyConfig(req)
	if err != nil {
		t.Fatalf("buildNotifyConfig failed: %v", err)
	}
	if len(cfg.URLs) != 2 || cfg.URLs[0] != "https://open.feishu.cn/open-apis/bot/v2/hook/abc" {
		t.Fatalf("urls not normalized/deduped: %+v", cfg.URLs)
	}
	if cfg.Template != "服务={{.ServiceName}}" {
		t.Fatalf("template = %q", cfg.Template)
	}
	if cfg.CIURLTemplate != "https://github.com/{{.ProjectPath}}/actions" {
		t.Fatalf("ci_url_template = %q", cfg.CIURLTemplate)
	}
	if cfg.Timeout != 5*time.Second {
		t.Fatalf("default timeout = %v", cfg.Timeout)
	}

	_, err = buildNotifyConfig(&SaveNotifySettingsRequest{
		CIURLTemplate: "{{.ProjectPath",
	})
	if err == nil || !strings.Contains(err.Error(), "CI地址模板格式错误") {
		t.Fatalf("expected ci url template parse error, got %v", err)
	}

	_, err = buildNotifyConfig(&SaveNotifySettingsRequest{
		URLs: []string{"https://example.com/hook"},
	})
	if err == nil {
		t.Fatal("expected invalid channel error")
	} else if bizErr, ok := err.(*common.BusinessError); !ok || bizErr.Code != common.ErrCodeInvalidParam {
		t.Fatalf("expected invalid param error, got %v", err)
	}

	_, err = buildNotifyConfig(&SaveNotifySettingsRequest{TimeoutSeconds: 301})
	if err == nil || !strings.Contains(err.Error(), "300") {
		t.Fatalf("expected timeout limit error, got %v", err)
	}
}

func TestNormalizeServiceTemplates(t *testing.T) {
	templates, err := normalizeServiceTemplates([]config.ServiceTemplateConfig{
		{Name: " EasySwoole ", CmdStart: " php easyswoole start d ", CmdStop: " php easyswoole stop "},
		{Name: "Go 服务", CmdStart: "./start.sh"},
	})
	if err != nil {
		t.Fatalf("normalizeServiceTemplates failed: %v", err)
	}
	if len(templates) != 2 || templates[0].Name != "EasySwoole" || templates[0].CmdStart != "php easyswoole start d" {
		t.Fatalf("unexpected templates: %+v", templates)
	}

	cases := []struct {
		name      string
		templates []config.ServiceTemplateConfig
		wantErr   string
	}{
		{"empty", nil, "至少保留一个"},
		{"missing name", []config.ServiceTemplateConfig{{CmdStart: "./start.sh"}}, "名称不能为空"},
		{"missing start", []config.ServiceTemplateConfig{{Name: "tpl"}}, "启动命令不能为空"},
		{
			"duplicate",
			[]config.ServiceTemplateConfig{
				{Name: "tpl", CmdStart: "a"},
				{Name: "tpl", CmdStart: "b"},
			},
			"重复",
		},
	}
	for _, c := range cases {
		_, err := normalizeServiceTemplates(c.templates)
		if err == nil {
			t.Errorf("%s: expected error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: error = %v, want contains %q", c.name, err, c.wantErr)
		}
	}
}
