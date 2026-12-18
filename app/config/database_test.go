package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestUpdateDatabaseConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	content := `# 顶部注释
app:
  name: go_service
  mode: debug

database:
  default:
    host: 127.0.0.1
    port: 3306
    user: root
    pwd: 123456 # 数据库密码
    name: later_ctl
    maxIdle: 10
    maxOpen: 100

webhook:
  enabled: false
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

	cfg := DatabaseConfig{
		Host:     "10.0.0.2",
		Port:     3307,
		User:     "app",
		Password: "p@ss word",
		Name:     "later_ctl",
		MaxIdle:  10,
		MaxOpen:  100,
	}
	if err := UpdateDatabaseConfig(cfg); err != nil {
		t.Fatalf("UpdateDatabaseConfig failed: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "# 顶部注释") || !strings.Contains(text, "# 数据库密码") {
		t.Fatalf("comments should be preserved, got:\n%s", text)
	}

	var parsed struct {
		Database map[string]struct {
			Host    string `yaml:"host"`
			Port    int    `yaml:"port"`
			User    string `yaml:"user"`
			Pwd     string `yaml:"pwd"`
			Name    string `yaml:"name"`
			MaxIdle int    `yaml:"maxIdle"`
			MaxOpen int    `yaml:"maxOpen"`
		} `yaml:"database"`
		Webhook struct {
			Enabled bool `yaml:"enabled"`
		} `yaml:"webhook"`
	}
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal saved config: %v", err)
	}
	got := parsed.Database["default"]
	if got.Host != cfg.Host || got.Port != cfg.Port || got.User != cfg.User || got.Pwd != cfg.Password || got.Name != cfg.Name {
		t.Fatalf("saved database config mismatch: %+v", got)
	}
	if got.MaxIdle != 10 || got.MaxOpen != 100 {
		t.Fatalf("existing settings should be preserved: %+v", got)
	}
	if parsed.Webhook.Enabled {
		t.Fatalf("other config should be preserved: %+v", parsed.Webhook)
	}

	mem := GlobalConfig.Database["default"]
	if mem.Host != cfg.Host || mem.Name != cfg.Name {
		t.Fatalf("in-memory config not updated: %+v", mem)
	}
}
