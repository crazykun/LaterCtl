package service

import (
	"context"
	"later_ctl/app/model"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestRunPreRestartScript(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "9507.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho hook-ok\n"), 0755); err != nil {
		t.Fatal(err)
	}

	cmdSvc := &CommandService{commandTimeout: 5 * time.Second}
	out, err := cmdSvc.runPreRestartScript(context.Background(), &model.ServiceModel{
		Dir:           dir,
		PreRestartCmd: "./9507.sh",
	})
	if err != nil {
		t.Fatalf("runPreRestartScript failed: %v", err)
	}
	if !strings.Contains(out, "hook-ok") {
		t.Fatalf("unexpected hook output: %q", out)
	}

	out, err = cmdSvc.runPreRestartScript(context.Background(), &model.ServiceModel{Dir: dir})
	if err != nil || out != "" {
		t.Fatalf("empty hook should be skipped: out=%q err=%v", out, err)
	}
}

func TestForceUpdateGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	seed := filepath.Join(root, "seed")
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(origin, 0755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, origin, "init", "--bare")

	if err := os.MkdirAll(seed, 0755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "init")
	runTestGit(t, seed, "symbolic-ref", "HEAD", "refs/heads/main")
	runTestGit(t, seed, "config", "user.email", "test@example.com")
	runTestGit(t, seed, "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(seed, "file.txt"), []byte("v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "add", ".")
	runTestGit(t, seed, "commit", "-m", "init")
	runTestGit(t, seed, "remote", "add", "origin", origin)
	runTestGit(t, seed, "push", "-u", "origin", "main")
	runTestGit(t, origin, "symbolic-ref", "HEAD", "refs/heads/main")
	runTestGit(t, root, "clone", origin, work)

	if err := os.WriteFile(filepath.Join(seed, "file.txt"), []byte("v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "add", ".")
	runTestGit(t, seed, "commit", "-m", "update")
	runTestGit(t, seed, "push")

	// 本地脏改动和未跟踪文件，强制更新时应被清理
	if err := os.WriteFile(filepath.Join(work, "file.txt"), []byte("dirty\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "untracked.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	cmdSvc := &CommandService{}
	out, err := cmdSvc.forceUpdateGit(context.Background(), work)
	if err != nil {
		t.Fatalf("forceUpdateGit failed: %v", err)
	}
	if !strings.Contains(out, "checkout -f") || !strings.Contains(out, "clean -f") || !strings.Contains(out, "pull --ff-only") {
		t.Fatalf("unexpected force update output: %s", out)
	}
	data, err := os.ReadFile(filepath.Join(work, "file.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "v2" {
		t.Fatalf("file content = %q, want v2", string(data))
	}
	if _, err := os.Stat(filepath.Join(work, "untracked.txt")); !os.IsNotExist(err) {
		t.Fatalf("untracked file should be cleaned, err=%v", err)
	}
}
