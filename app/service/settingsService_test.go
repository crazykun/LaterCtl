package service

import (
	"later_ctl/app/common"
	"later_ctl/app/config"
	"strings"
	"testing"
	"time"
)

func TestBuildNotifyConfig(t *testing.T) {
	hidePort := false
	req := &SaveNotifySettingsRequest{
		Enabled: true,
		URLs: []string{
			" https://open.feishu.cn/open-apis/bot/v2/hook/abc ",
			"https://open.feishu.cn/open-apis/bot/v2/hook/abc",
			"",
			"https://oapi.dingtalk.com/robot/send?access_token=xyz",
		},
		TitleTemplate:  " {{.ServiceName}} 发布{{.StatusText}} ",
		Template:       " 服务={{.ServiceName}} ",
		FeishuTemplate: " 📌 {{.ReleaseNotes}} ",
		FeishuFields:   FeishuFieldSettings{Port: &hidePort},
		CIURLTemplate:  " https://github.com/{{.ProjectPath}}/actions ",
		ConsoleURL:     " http://192.0.2.10:10000/ ",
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
	if cfg.FeishuTemplate != "📌 {{.ReleaseNotes}}" {
		t.Fatalf("feishu_template = %q", cfg.FeishuTemplate)
	}
	if cfg.FeishuFields.Port == nil || *cfg.FeishuFields.Port || cfg.FeishuFields.Repository != nil {
		t.Fatalf("feishu fields not preserved: %+v", cfg.FeishuFields)
	}
	if cfg.TitleTemplate != "{{.ServiceName}} 发布{{.StatusText}}" {
		t.Fatalf("title_template = %q", cfg.TitleTemplate)
	}
	if cfg.CIURLTemplate != "https://github.com/{{.ProjectPath}}/actions" {
		t.Fatalf("ci_url_template = %q", cfg.CIURLTemplate)
	}
	if cfg.ConsoleURL != "http://192.0.2.10:10000" {
		t.Fatalf("console_url = %q", cfg.ConsoleURL)
	}
	if cfg.Timeout != 5*time.Second {
		t.Fatalf("default timeout = %v", cfg.Timeout)
	}
	if cfg.BatchDelay != time.Second || !cfg.BatchDelayExplicit {
		t.Fatalf("default batch delay = %v, explicit = %v", cfg.BatchDelay, cfg.BatchDelayExplicit)
	}

	zero := 0.0
	zeroCfg, err := buildNotifyConfig(&SaveNotifySettingsRequest{BatchDelaySeconds: &zero})
	if err != nil || zeroCfg.BatchDelay != 0 || !zeroCfg.BatchDelayExplicit {
		t.Fatalf("zero batch delay = %+v, err = %v", zeroCfg, err)
	}
	decimal := 1.5
	decimalCfg, err := buildNotifyConfig(&SaveNotifySettingsRequest{BatchDelaySeconds: &decimal})
	if err != nil || decimalCfg.BatchDelay != 1500*time.Millisecond {
		t.Fatalf("decimal batch delay = %v, err = %v", decimalCfg.BatchDelay, err)
	}
	tooPrecise := 1.0001
	if _, err := buildNotifyConfig(&SaveNotifySettingsRequest{BatchDelaySeconds: &tooPrecise}); err == nil {
		t.Fatal("expected sub-millisecond batch delay validation error")
	}
	for _, value := range []float64{-1, 61} {
		if _, err := buildNotifyConfig(&SaveNotifySettingsRequest{BatchDelaySeconds: &value}); err == nil {
			t.Fatalf("expected batch delay validation error for %v", value)
		}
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

	_, err = buildNotifyConfig(&SaveNotifySettingsRequest{ConsoleURL: "ftp://192.0.2.10:10000"})
	if err == nil || !strings.Contains(err.Error(), "服务管理地址") {
		t.Fatalf("expected console url validation error, got %v", err)
	}
	if _, err := buildNotifyConfig(&SaveNotifySettingsRequest{TitleTemplate: "{{.ServiceName"}); err == nil || !strings.Contains(err.Error(), "标题模板格式错误") {
		t.Fatalf("expected title template parse error, got %v", err)
	}
	if _, err := buildNotifyConfig(&SaveNotifySettingsRequest{Template: "{{.ServiceName"}); err == nil || !strings.Contains(err.Error(), "通用模板格式错误") {
		t.Fatalf("expected common template parse error, got %v", err)
	}
	if _, err := buildNotifyConfig(&SaveNotifySettingsRequest{FeishuTemplate: "{{.ServiceName"}); err == nil || !strings.Contains(err.Error(), "飞书模板格式错误") {
		t.Fatalf("expected feishu template parse error, got %v", err)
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

func TestSaveBasicValidation(t *testing.T) {
	svc := NewSettingsService(nil)
	validApp := AppSettings{Name: "later_ctl", Mode: "debug", Version: "1.0.0", Environment: "development", DefaultRepo: "https://gitlab.example.com/group/project"}
	validServer := ServerSettings{Host: "127.0.0.1", Port: "10000", ReadTimeoutSeconds: 30, WriteTimeoutSeconds: 30, IdleTimeoutSeconds: 60}

	cases := []struct {
		name   string
		req    SaveBasicSettingsRequest
		wantIn string
	}{
		{
			name:   "empty name",
			req:    SaveBasicSettingsRequest{App: AppSettings{Mode: "debug"}, Server: validServer},
			wantIn: "应用名称",
		},
		{
			name:   "invalid mode",
			req:    SaveBasicSettingsRequest{App: AppSettings{Name: "later_ctl", Mode: "prod"}, Server: validServer},
			wantIn: "运行模式",
		},
		{
			name:   "invalid port",
			req:    SaveBasicSettingsRequest{App: validApp, Server: ServerSettings{Host: "127.0.0.1", Port: "70000"}},
			wantIn: "服务端口",
		},
		{
			name:   "negative timeout",
			req:    SaveBasicSettingsRequest{App: validApp, Server: ServerSettings{Host: "127.0.0.1", Port: "10000", ReadTimeoutSeconds: -1}},
			wantIn: "读超时",
		},
		{
			name:   "invalid default repo",
			req:    SaveBasicSettingsRequest{App: AppSettings{Name: "later_ctl", Mode: "debug", DefaultRepo: "git@gitlab.example.com:group/project.git"}, Server: validServer},
			wantIn: "默认仓库地址",
		},
		{
			name:   "invalid service url",
			req:    SaveBasicSettingsRequest{App: validApp, Server: ServerSettings{Host: "127.0.0.1", Port: "10000", ServiceURL: "http://"}},
			wantIn: "服务地址格式",
		},
	}
	for _, c := range cases {
		err := svc.SaveBasic(&c.req)
		if err == nil || !strings.Contains(err.Error(), c.wantIn) {
			t.Errorf("%s: err = %v, want contains %q", c.name, err, c.wantIn)
		}
	}
}

func TestNormalizeServiceURL(t *testing.T) {
	cases := []struct {
		raw     string
		port    string
		want    string
		wantErr bool
	}{
		{"", "10000", "", false},
		{"192.0.2.10", "10000", "http://192.0.2.10:10000", false},
		{"192.0.2.10:8080", "10000", "http://192.0.2.10:8080", false},
		{"https://later.example.com/", "10000", "https://later.example.com", false},
		{"http://later.example.com/", "10000", "http://later.example.com", false},
		{"later.example.com/console/", "10000", "http://later.example.com:10000/console", false},
		{"ftp://later.example.com", "10000", "", true},
		{"http://", "10000", "", true},
	}
	for _, c := range cases {
		got, err := normalizeServiceURL(c.raw, c.port)
		if c.wantErr {
			if err == nil {
				t.Errorf("normalizeServiceURL(%q) expected error, got %q", c.raw, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("normalizeServiceURL(%q) = %q, err=%v, want %q", c.raw, got, err, c.want)
		}
	}
}
