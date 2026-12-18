package service

import (
	"context"
	"go_service/app/common"
	"go_service/app/config"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBranchFromRef(t *testing.T) {
	cases := map[string]string{
		"refs/heads/main":      "main",
		"refs/heads/feature/x": "feature/x",
		"refs/tags/v1.0.0":     "",
		"refs/heads/":          "",
		"":                     "",
	}
	for ref, want := range cases {
		if got := branchFromRef(ref); got != want {
			t.Errorf("branchFromRef(%q) = %q, want %q", ref, got, want)
		}
	}
}

func TestValidateWebhookRequest(t *testing.T) {
	disabled := &config.WebhookConfig{Enabled: false, SecretToken: "secret"}
	if err := validateWebhookRequest(disabled, "secret"); err == nil {
		t.Fatal("expected error when webhook disabled")
	}

	noToken := &config.WebhookConfig{Enabled: true, SecretToken: ""}
	if err := validateWebhookRequest(noToken, ""); err == nil {
		t.Fatal("expected error when secret token empty")
	}

	enabled := &config.WebhookConfig{Enabled: true, SecretToken: "secret"}
	if err := validateWebhookRequest(enabled, "wrong"); err == nil {
		t.Fatal("expected error for wrong token")
	} else if bizErr, ok := err.(*common.BusinessError); !ok || bizErr.Code != common.ErrCodePermissionDenied {
		t.Fatalf("expected permission denied business error, got %v", err)
	}
	if err := validateWebhookRequest(enabled, "secret"); err != nil {
		t.Fatalf("expected valid token, got %v", err)
	}
}

func runTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v: %s", args, err, out)
	}
}

func TestPullProject(t *testing.T) {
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

	svc := &WebhookService{}
	ctx := context.Background()

	branch, err := svc.currentBranch(ctx, work)
	if err != nil {
		t.Fatalf("currentBranch failed: %v", err)
	}
	if branch != "main" {
		t.Fatalf("currentBranch = %q, want main", branch)
	}

	// 在 seed 中新增提交并推送
	if err := os.WriteFile(filepath.Join(seed, "file.txt"), []byte("v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, seed, "add", ".")
	runTestGit(t, seed, "commit", "-m", "update")
	runTestGit(t, seed, "push")

	output, err := svc.pullProject(ctx, work, 30*time.Second)
	if err != nil {
		t.Fatalf("pullProject failed: %v, output: %s", err, output)
	}
	data, err := os.ReadFile(filepath.Join(work, "file.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "v2" {
		t.Fatalf("file content = %q, want v2", string(data))
	}

	releaseNotes := svc.lastCommitMessage(ctx, work)
	if releaseNotes != "update" {
		t.Fatalf("lastCommitMessage = %q, want update", releaseNotes)
	}
}
