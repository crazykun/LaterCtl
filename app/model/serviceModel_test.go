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
