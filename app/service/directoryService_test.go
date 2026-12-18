package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListDirectories(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "proj-a", ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "proj-b"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".hidden"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	result, err := ListDirectories(root, "")
	if err != nil {
		t.Fatalf("ListDirectories failed: %v", err)
	}
	if result.Path != root {
		t.Fatalf("path = %q, want %q", result.Path, root)
	}
	if result.Parent != "" {
		t.Fatalf("root parent should be empty, got %q", result.Parent)
	}
	if len(result.Dirs) != 2 {
		t.Fatalf("expected 2 dirs, got %+v", result.Dirs)
	}
	foundGit := false
	for _, item := range result.Dirs {
		if item.Name == "proj-a" {
			if !item.IsGitRepo {
				t.Fatalf("proj-a should be git repo: %+v", item)
			}
			foundGit = true
		}
	}
	if !foundGit {
		t.Fatalf("proj-a missing: %+v", result.Dirs)
	}

	child, err := ListDirectories(root, filepath.Join(root, "proj-b"))
	if err != nil {
		t.Fatalf("child list failed: %v", err)
	}
	if child.Parent != root {
		t.Fatalf("child parent = %q, want %q", child.Parent, root)
	}

	if _, err := ListDirectories(root, filepath.Join(root, "..", "outside")); err == nil || !strings.Contains(err.Error(), "只能浏览") {
		t.Fatalf("expected path traversal blocked, got %v", err)
	}
}
