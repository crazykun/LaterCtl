package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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

func TestParseWebhookEvent(t *testing.T) {
	// GitHub push
	githubBody := []byte(`{"ref":"refs/heads/dev","after":"abc123","repository":{"full_name":"crazykun/LaterCtl","html_url":"https://github.com/crazykun/LaterCtl"}}`)
	event, reason, err := parseWebhookEvent(WebhookHeaders{GitHubEvent: "push"}, githubBody, "token")
	if err != nil || reason != "" || event == nil {
		t.Fatalf("github parse failed: event=%+v reason=%q err=%v", event, reason, err)
	}
	if event.Ref != "refs/heads/dev" || event.After != "abc123" || event.ProjectPath != "crazykun/LaterCtl" || event.ProjectUrl != "https://github.com/crazykun/LaterCtl" {
		t.Fatalf("unexpected github event: %+v", event)
	}

	// GitHub ping
	if _, reason, err := parseWebhookEvent(WebhookHeaders{GitHubEvent: "ping"}, []byte(`{"zen":"hi"}`), "token"); err != nil || reason != "GitHub ping 事件" {
		t.Fatalf("expected github ping ignored, reason=%q err=%v", reason, err)
	}

	// GitHub signature
	mac := hmac.New(sha256.New, []byte("token"))
	mac.Write(githubBody)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if _, _, err := parseWebhookEvent(WebhookHeaders{GitHubEvent: "push", GitHubSignature: sig}, githubBody, "token"); err != nil {
		t.Fatalf("valid github signature rejected: %v", err)
	}
	if _, _, err := parseWebhookEvent(WebhookHeaders{GitHubEvent: "push", GitHubSignature: sig}, githubBody, "other"); err == nil {
		t.Fatal("expected github signature mismatch error")
	}

	// GitLab push
	gitlabBody := []byte(`{"object_kind":"push","ref":"refs/heads/dev","after":"def456","project":{"path_with_namespace":"group/proj","web_url":"https://gitlab.example.com/group/proj"}}`)
	event, reason, err = parseWebhookEvent(WebhookHeaders{}, gitlabBody, "token")
	if err != nil || reason != "" || event == nil {
		t.Fatalf("gitlab parse failed: event=%+v reason=%q err=%v", event, reason, err)
	}
	if event.Ref != "refs/heads/dev" || event.After != "def456" || event.ProjectPath != "group/proj" || event.ProjectUrl != "https://gitlab.example.com/group/proj" {
		t.Fatalf("unexpected gitlab event: %+v", event)
	}

	// 非 push 事件
	if _, reason, err := parseWebhookEvent(WebhookHeaders{}, []byte(`{"object_kind":"merge_request"}`), "token"); err != nil || !strings.Contains(reason, "忽略非push事件") {
		t.Fatalf("expected non-push ignored, reason=%q err=%v", reason, err)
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

	releaseNotes := svc.recentCommitMessages(ctx, work, 2)
	if releaseNotes != "update；init" {
		t.Fatalf("recentCommitMessages = %q, want update；init", releaseNotes)
	}
	author := svc.lastCommitAuthor(ctx, work)
	if author != "test" {
		t.Fatalf("lastCommitAuthor = %q, want test", author)
	}
}
