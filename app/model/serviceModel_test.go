package model

import "testing"

func TestServiceModelValidateAllowsEmptyCommands(t *testing.T) {
	service := &ServiceModel{
		Name: "www_94",
		Dir:  "/data/wwwroot/www_94",
		Port: 8080,
	}
	if err := service.Validate(); err != nil {
		t.Fatalf("expected PHP-FPM style service with empty commands to validate, got %v", err)
	}
}

func TestServiceModelValidatePortRules(t *testing.T) {
	commandlessNoPort := &ServiceModel{Name: "fpm-a", Dir: "/data/wwwroot/fpm-a"}
	if !commandlessNoPort.IsCommandless() || commandlessNoPort.Validate() != nil {
		t.Fatal("expected commandless service to allow empty port")
	}
	commandlessSharedPort := &ServiceModel{Name: "fpm-b", Dir: "/data/wwwroot/fpm-b", Port: 80}
	if err := commandlessSharedPort.Validate(); err != nil {
		t.Fatalf("expected commandless service with port 80 to validate, got %v", err)
	}
	managedNoPort := &ServiceModel{Name: "go-app", Dir: "/data/wwwroot/go-app", CmdStart: "./start.sh"}
	if managedNoPort.IsCommandless() {
		t.Fatal("expected service with start command not to be commandless")
	}
	if err := managedNoPort.Validate(); err == nil {
		t.Fatal("expected managed service without port to fail validation")
	}
}

func TestServiceModelNotificationsEnabled(t *testing.T) {
	enabled := true
	disabled := false
	if !(&ServiceModel{}).NotificationsEnabled() {
		t.Fatal("expected nil notify_enabled to default to enabled")
	}
	if !(&ServiceModel{NotifyEnabled: &enabled}).NotificationsEnabled() {
		t.Fatal("expected explicit true notify_enabled to be enabled")
	}
	if (&ServiceModel{NotifyEnabled: &disabled}).NotificationsEnabled() {
		t.Fatal("expected explicit false notify_enabled to be disabled")
	}
}
