package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExecuteCommandDoesNotWaitForDaemonChild(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "spawn.sh")
	content := "#!/bin/sh\nsleep 3 &\nexit 0\n"
	if err := os.WriteFile(script, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}

	cmdSvc := &CommandService{commandTimeout: 5 * time.Second}
	start := time.Now()
	if _, err := cmdSvc.executeCommand(context.Background(), "./spawn.sh", dir); err != nil {
		t.Fatalf("executeCommand failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("executeCommand waited for background child: %v", elapsed)
	}
}
