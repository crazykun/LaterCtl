package service

import (
	"later_ctl/app/model"
	"testing"
)

func TestDefaultCommandlessPort(t *testing.T) {
	// 无命令项目端口留空 → 默认 80
	commandless := &model.ServiceModel{Name: "php", Dir: "/data/wwwroot/php"}
	defaultCommandlessPort(commandless)
	if commandless.Port != 80 {
		t.Fatalf("commandless blank port = %d, want 80", commandless.Port)
	}

	// 无命令项目已填端口保持不变
	explicit := &model.ServiceModel{Name: "php2", Dir: "/data/wwwroot/php2", Port: 8080}
	defaultCommandlessPort(explicit)
	if explicit.Port != 8080 {
		t.Fatalf("commandless explicit port = %d, want 8080", explicit.Port)
	}

	// 有命令项目端口留空不默认（交由 Validate 拦截）
	managed := &model.ServiceModel{Name: "go", Dir: "/data/wwwroot/go", CmdStart: "./run"}
	defaultCommandlessPort(managed)
	if managed.Port != 0 {
		t.Fatalf("managed blank port = %d, want 0", managed.Port)
	}
}
