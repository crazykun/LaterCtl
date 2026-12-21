package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRepoRemoteToWebURL(t *testing.T) {
	cases := []struct{ remote, defaultRepo, want string }{
		{"git@git.example.com:group/project.git", "http://git.example.com", "http://git.example.com/group/project"},
		{"git@github.com:crazykun/LaterCtl.git", "", "https://github.com/crazykun/LaterCtl"},
		{"ssh://git@git.example.com:2222/group/project.git", "http://git.example.com", "http://git.example.com/group/project"},
		{"https://github.com/crazykun/LaterCtl.git", "", "https://github.com/crazykun/LaterCtl"},
		{"http://cicd:secret-token@git.example.com/group/project.git", "http://git.example.com", "http://git.example.com/group/project"},
		{"git://github.com/owner/repo.git", "", "https://github.com/owner/repo"},
		{"", "", ""},
		{"not-a-remote", "", ""},
	}
	for _, c := range cases {
		if got := repoRemoteToWebURL(c.remote, c.defaultRepo); got != c.want {
			t.Errorf("repoRemoteToWebURL(%q, %q) = %q, want %q", c.remote, c.defaultRepo, got, c.want)
		}
	}
}

func TestRepoWebURLReadsGitConfig(t *testing.T) {
	dir := t.TempDir()
	gitDir := filepath.Join(dir, ".git")
	if err := os.MkdirAll(gitDir, 0755); err != nil {
		t.Fatal(err)
	}
	cfg := "[core]\n\trepositoryformatversion = 0\n[remote \"origin\"]\n\turl = git@github.com:owner/demo.git\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n"
	if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	if got := RepoWebURL(dir); got != "https://github.com/owner/demo" {
		t.Fatalf("RepoWebURL = %q", got)
	}
	if got := RepoWebURL(t.TempDir()); got != "" {
		t.Fatalf("non-repo dir should give empty url, got %q", got)
	}
}

func TestFormatUptime(t *testing.T) {
	cases := []struct {
		dur  time.Duration
		want string
	}{
		{45 * time.Second, "45秒"},
		{3*time.Minute + 12*time.Second, "3分12秒"},
		{2*time.Hour + 5*time.Minute, "2小时5分"},
		{26*time.Hour + 30*time.Minute, "1天2小时30分"},
	}
	for _, c := range cases {
		if got := formatUptime(c.dur); got != c.want {
			t.Errorf("formatUptime(%v) = %q, want %q", c.dur, got, c.want)
		}
	}
}
