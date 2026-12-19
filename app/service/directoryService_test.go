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

func TestDetectProjectTemplate(t *testing.T) {
	goDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(goDir, "go.mod"), []byte("module demo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	detection, err := DetectProjectTemplate(goDir)
	if err != nil {
		t.Fatalf("detect go project failed: %v", err)
	}
	if detection.ProjectType != "go" || detection.CmdStart != "./start.sh" || !detection.NeedGenerateScript {
		t.Fatalf("unexpected go detection: %+v", detection)
	}

	scriptPath, created, err := GenerateGoStartScriptAt(goDir)
	if err != nil || !created {
		t.Fatalf("generate go script failed: path=%q created=%v err=%v", scriptPath, created, err)
	}
	info, err := os.Stat(scriptPath)
	if err != nil || info.IsDir() {
		t.Fatalf("start script was not created: %v", err)
	}
	detection, err = DetectProjectTemplate(goDir)
	if err != nil || !detection.StartScriptExists || detection.NeedGenerateScript {
		t.Fatalf("unexpected go detection after generate: %+v err=%v", detection, err)
	}

	phpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(phpDir, "easyswoole"), []byte("#!/usr/bin/env php\n"), 0755); err != nil {
		t.Fatal(err)
	}
	detection, err = DetectProjectTemplate(phpDir)
	if err != nil {
		t.Fatalf("detect easyswoole failed: %v", err)
	}
	if detection.ProjectType != "easyswoole" ||
		!strings.Contains(detection.CmdStart, "easyswoole server start -d") ||
		!strings.Contains(detection.CmdStop, "easyswoole server stop") ||
		detection.CmdRestart != "" {
		t.Fatalf("unexpected easyswoole detection: %+v", detection)
	}

	emptyDir := t.TempDir()
	detection, err = DetectProjectTemplate(emptyDir)
	if err != nil {
		t.Fatalf("detect empty dir failed: %v", err)
	}
	if detection.ProjectType != "unknown" || detection.CmdStart != "" {
		t.Fatalf("expected unknown project, got %+v", detection)
	}

	phpFpmDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(phpFpmDir, "index.php"), []byte("<?php echo 'ok';"), 0644); err != nil {
		t.Fatal(err)
	}
	detection, err = DetectProjectTemplate(phpFpmDir)
	if err != nil {
		t.Fatalf("detect php-fpm project failed: %v", err)
	}
	if detection.ProjectType != "php" || detection.ProjectName != "PHP-FPM 项目" ||
		detection.CmdStart != "" || detection.CmdStop != "" || detection.CmdRestart != "" {
		t.Fatalf("unexpected php-fpm detection: %+v", detection)
	}
}
