package utils

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFallbackHomeDir(t *testing.T) {
	t.Setenv("HOME", "")
	if home := fallbackHomeDir(); home == "" {
		t.Fatalf("fallbackHomeDir should return a usable home dir when HOME is missing")
	}
}

// TestRunGitRestoresHomeWhenMissing 验证 systemd 等缺少 HOME 的环境下 git 仍能读取 ~/.gitconfig
func TestRunGitRestoresHomeWhenMissing(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}

	// 临时 HOME 下放一份 .gitconfig，HOME 被兜底后 git 能读到该配置
	home := t.TempDir()
	cfg := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(cfg, []byte("[test]\n\tmarker = home-ok\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if out, err := RunGit(context.Background(), dir, 10*time.Second, "config", "--get", "test.marker"); err != nil || strings.TrimSpace(out) != "home-ok" {
		t.Fatalf("RunGit with HOME failed: %v (%q)", err, out)
	}

	// 模拟 systemd 缺 HOME：HOME="" 时仍应通过 passwd 兜底成功执行 git 命令
	t.Setenv("HOME", "")
	out, err := RunGit(context.Background(), dir, 10*time.Second, "rev-parse", "--git-dir")
	if err != nil {
		t.Fatalf("RunGit without HOME failed: %v (%s)", err, out)
	}
	if !strings.Contains(out, ".git") {
		t.Fatalf("unexpected rev-parse output: %q", out)
	}
}
