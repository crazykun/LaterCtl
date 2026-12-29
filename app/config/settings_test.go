package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestNotifyBatchDelayJSONCompatibility(t *testing.T) {
	var legacy NotifyConfig
	if err := json.Unmarshal([]byte(`{"Enabled":true,"Timeout":5000000000}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.BatchDelayExplicit {
		t.Fatal("legacy config must be marked as using the default batch delay")
	}

	zero := NotifyConfig{BatchDelayExplicit: true}
	data, err := json.Marshal(zero)
	if err != nil {
		t.Fatal(err)
	}
	var decoded NotifyConfig
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.BatchDelayExplicit || decoded.BatchDelay != 0 {
		t.Fatalf("explicit zero batch delay not preserved: %+v", decoded)
	}
}

func TestUpdateNotifyConfig(t *testing.T) {
	hidePort := false
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	content := `# 顶部注释
app:
  name: later_ctl

notify:
  enabled: false # 是否启用
  urls: []
  template: ""
  timeout: 5s
`
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	oldPath := configPath
	oldConfig := GlobalConfig
	configPath = path
	GlobalConfig = &Config{}
	defer func() {
		configPath = oldPath
		GlobalConfig = oldConfig
	}()

	cfg := NotifyConfig{
		Enabled:        true,
		URLs:           []string{"https://open.feishu.cn/open-apis/bot/v2/hook/abc", "https://oapi.dingtalk.com/robot/send?access_token=xyz"},
		TitleTemplate:  "{{.ServiceName}} 发布{{.StatusText}}",
		Template:       "服务: {{.ServiceName}}\n状态: {{.StatusText}}",
		FeishuTemplate: "📌 {{.ServiceName}}\n{{.ReleaseNotes}}",
		FeishuFields:   FeishuFields{Port: &hidePort},
		CIURLTemplate:  "https://github.com/{{.ProjectPath}}/actions",
		Timeout:        8 * time.Second,
		BatchDelay:     time.Second,
	}
	if err := UpdateNotifyConfig(cfg); err != nil {
		t.Fatalf("UpdateNotifyConfig failed: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# 顶部注释") || !strings.Contains(string(data), "# 是否启用") {
		t.Fatalf("comments should be preserved:\n%s", data)
	}

	var parsed struct {
		Notify struct {
			Enabled        bool     `yaml:"enabled"`
			URLs           []string `yaml:"urls"`
			TitleTemplate  string   `yaml:"title_template"`
			Template       string   `yaml:"template"`
			CIURLTemplate  string   `yaml:"ci_url_template"`
			Timeout        string   `yaml:"timeout"`
			BatchDelay     string   `yaml:"batch_delay"`
			FeishuTemplate string   `yaml:"feishu_template"`
			FeishuFields   struct {
				Port *bool `yaml:"port"`
			} `yaml:"feishu_fields"`
		} `yaml:"notify"`
	}
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal saved config: %v", err)
	}
	if !parsed.Notify.Enabled || len(parsed.Notify.URLs) != 2 ||
		parsed.Notify.URLs[0] != cfg.URLs[0] || parsed.Notify.URLs[1] != cfg.URLs[1] ||
		parsed.Notify.TitleTemplate != cfg.TitleTemplate ||
		parsed.Notify.Template != cfg.Template || parsed.Notify.CIURLTemplate != cfg.CIURLTemplate ||
		parsed.Notify.Timeout != "8s" || parsed.Notify.BatchDelay != "1s" ||
		parsed.Notify.FeishuTemplate != cfg.FeishuTemplate ||
		parsed.Notify.FeishuFields.Port == nil || *parsed.Notify.FeishuFields.Port {
		t.Fatalf("saved notify config mismatch: %+v", parsed.Notify)
	}
	if GlobalConfig.Notify.Timeout != 8*time.Second || !GlobalConfig.Notify.Enabled {
		t.Fatalf("in-memory notify config not updated: %+v", GlobalConfig.Notify)
	}
}

func TestUpdateServiceTemplates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	content := `# 顶部注释
app:
  name: later_ctl

service_templates:
  - name: Old
    cmd_start: "old"
    cmd_stop: ""
    cmd_restart: ""
`
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	oldPath := configPath
	oldConfig := GlobalConfig
	configPath = path
	GlobalConfig = &Config{}
	defer func() {
		configPath = oldPath
		GlobalConfig = oldConfig
	}()

	templates := []ServiceTemplateConfig{
		{Name: "EasySwoole", CmdStart: "php easyswoole start d", CmdStop: "php easyswoole stop", CmdRestart: "php easyswoole restart"},
		{Name: "Go 服务", CmdStart: "./start.sh"},
	}
	if err := UpdateServiceTemplates(templates); err != nil {
		t.Fatalf("UpdateServiceTemplates failed: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# 顶部注释") {
		t.Fatalf("comments should be preserved:\n%s", data)
	}

	var parsed struct {
		ServiceTemplates []ServiceTemplateConfig `yaml:"service_templates"`
	}
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal saved config: %v", err)
	}
	if len(parsed.ServiceTemplates) != 2 {
		t.Fatalf("expected 2 templates, got %+v", parsed.ServiceTemplates)
	}
	if parsed.ServiceTemplates[0].Name != "EasySwoole" || parsed.ServiceTemplates[0].CmdStart != "php easyswoole start d" {
		t.Fatalf("unexpected template[0]: %+v", parsed.ServiceTemplates[0])
	}
	if parsed.ServiceTemplates[1].Name != "Go 服务" || parsed.ServiceTemplates[1].CmdStart != "./start.sh" || parsed.ServiceTemplates[1].CmdStop != "" {
		t.Fatalf("unexpected template[1]: %+v", parsed.ServiceTemplates[1])
	}
	if len(GlobalConfig.ServiceTemplates) != 2 {
		t.Fatalf("in-memory templates not updated: %+v", GlobalConfig.ServiceTemplates)
	}
}

func TestGetServiceTemplatesDefault(t *testing.T) {
	oldConfig := GlobalConfig
	GlobalConfig = &Config{}
	defer func() { GlobalConfig = oldConfig }()

	templates := GetServiceTemplates()
	if len(templates) < 2 {
		t.Fatalf("expected default templates, got %+v", templates)
	}
	foundEasySwoole := false
	foundGo := false
	for _, tpl := range templates {
		if strings.Contains(strings.ToLower(tpl.Name), "easyswoole") {
			foundEasySwoole = true
			if !strings.Contains(tpl.CmdStart, "easyswoole") {
				t.Fatalf("unexpected EasySwoole start command: %+v", tpl)
			}
		}
		if strings.Contains(tpl.Name, "Go") {
			foundGo = true
			if tpl.CmdStart == "" {
				t.Fatalf("Go template start command empty: %+v", tpl)
			}
		}
	}
	if !foundEasySwoole || !foundGo {
		t.Fatalf("default templates should include EasySwoole and Go: %+v", templates)
	}
}

func TestUpdateBasicConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	content := `# 顶部注释
app:
  name: later_ctl
  mode: debug
  version: 1.0.0
  environment: development
server:
  host: 127.0.0.1
  port: "10000"
  read_timeout: 30s
  write_timeout: 30s
  idle_timeout: 60s
`
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	oldPath := configPath
	oldConfig := GlobalConfig
	configPath = path
	GlobalConfig = &Config{}
	defer func() {
		configPath = oldPath
		GlobalConfig = oldConfig
	}()

	app := AppConfig{Name: "later_ctl", Mode: "release", Version: "1.1.0", Environment: "production", DefaultRepo: "https://gitlab.example.com/group/project"}
	server := ServerConfig{
		Host:         "0.0.0.0",
		Port:         "10001",
		ServiceURL:   "http://192.0.2.10:10001",
		ReadTimeout:  45 * time.Second,
		WriteTimeout: 45 * time.Second,
		IdleTimeout:  90 * time.Second,
	}
	if err := UpdateBasicConfig(app, server); err != nil {
		t.Fatalf("UpdateBasicConfig failed: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "# 顶部注释") {
		t.Fatalf("comments should be preserved:\n%s", data)
	}

	var parsed struct {
		App struct {
			Name        string `yaml:"name"`
			Mode        string `yaml:"mode"`
			Version     string `yaml:"version"`
			Environment string `yaml:"environment"`
			DefaultRepo string `yaml:"default_repo"`
		} `yaml:"app"`
		Server struct {
			Host         string `yaml:"host"`
			Port         string `yaml:"port"`
			ServiceURL   string `yaml:"service_url"`
			ReadTimeout  string `yaml:"read_timeout"`
			WriteTimeout string `yaml:"write_timeout"`
			IdleTimeout  string `yaml:"idle_timeout"`
		} `yaml:"server"`
	}
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal saved config: %v", err)
	}
	if parsed.App.Mode != "release" || parsed.App.Version != "1.1.0" || parsed.App.Environment != "production" ||
		parsed.App.DefaultRepo != app.DefaultRepo {
		t.Fatalf("saved app config mismatch: %+v", parsed.App)
	}
	if parsed.Server.Host != "0.0.0.0" || parsed.Server.Port != "10001" || parsed.Server.ServiceURL != server.ServiceURL ||
		parsed.Server.ReadTimeout != "45s" || parsed.Server.WriteTimeout != "45s" || parsed.Server.IdleTimeout != "1m30s" {
		t.Fatalf("saved server config mismatch: %+v", parsed.Server)
	}
	if GlobalConfig.App.Mode != "release" || GlobalConfig.Server.Host != "0.0.0.0" {
		t.Fatalf("in-memory config not updated: %+v", GlobalConfig)
	}
}
