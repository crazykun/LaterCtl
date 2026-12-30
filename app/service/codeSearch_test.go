package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 构造一个模拟服务目录，包含正常代码、敏感文件、依赖目录和二进制文件
func setupCodeProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n\nfunc main() {\n\thandleRequest()\n}\n")
	writeTestFile(t, filepath.Join(root, "handler.go"), "package main\n\n// handleRequest 处理请求\nfunc handleRequest() error {\n\treturn nil\n}\n")
	writeTestFile(t, filepath.Join(root, "internal", "service.go"), "package internal\n\nfunc handleRequest() {}\n")
	writeTestFile(t, filepath.Join(root, "config.yaml"), "server:\n  port: 8080\n")
	writeTestFile(t, filepath.Join(root, "Makefile"), "build:\n\tgo build ./...\n")
	writeTestFile(t, filepath.Join(root, "README.md"), "# Demo\n\nrun `handleRequest` at startup\n")
	writeTestFile(t, filepath.Join(root, "app.php"), "<?php\nfunction handle_request() {}\n")
	// 敏感文件：不应被搜索
	writeTestFile(t, filepath.Join(root, ".env"), "DB_PASSWORD=handleRequest\n")
	writeTestFile(t, filepath.Join(root, ".env.production"), "SECRET=handleRequest\n")
	writeTestFile(t, filepath.Join(root, ".env.example"), "DB_PASSWORD=\n")
	writeTestFile(t, filepath.Join(root, "server.pem"), "-----BEGIN-----\nhandleRequest\n")
	writeTestFile(t, filepath.Join(root, "id_rsa"), "handleRequest\n")
	writeTestFile(t, filepath.Join(root, "dump.sql.gz"), "handleRequest\n")
	// 依赖目录：不应被搜索
	writeTestFile(t, filepath.Join(root, "vendor", "pkg", "a.go"), "package pkg\nfunc handleRequest() {}\n")
	writeTestFile(t, filepath.Join(root, "node_modules", "m", "index.js"), "handleRequest()\n")
	// 日志/运行时目录：不应被搜索
	writeTestFile(t, filepath.Join(root, "logs", "app.log"), "handleRequest\n")
	return root
}

func TestSearchServiceCode(t *testing.T) {
	root := setupCodeProject(t)

	res, err := SearchServiceCode(context.Background(), root, "handleRequest", true, 0)
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	files := map[string]int{}
	for _, m := range res.Matches {
		files[m.File]++
	}
	// 应命中的文件
	for _, want := range []string{"main.go", "handler.go", "internal/service.go", "README.md"} {
		if files[want] == 0 {
			t.Errorf("expected matches in %s, got files %v", want, files)
		}
	}
	// 不应命中的文件
	for _, skip := range []string{".env", ".env.production", ".env.example", "server.pem", "id_rsa", "vendor/pkg/a.go", "node_modules/m/index.js", "logs/app.log"} {
		if files[skip] > 0 {
			t.Errorf("did not expect matches in %s", skip)
		}
	}
	// app.php 用的是下划线命名，不匹配驼峰关键字
	if files["app.php"] > 0 {
		t.Error("app.php should not match handleRequest")
	}

	// 行号正确：handler.go 的第 4 行
	for _, m := range res.Matches {
		if m.File == "handler.go" {
			if m.Line != 3 && m.Line != 4 {
				t.Errorf("handler.go match line = %d, want 3 or 4: %+v", m.Line, m)
			}
		}
	}
}

func TestSearchServiceCodeCaseSensitiveAndRegex(t *testing.T) {
	root := setupCodeProject(t)

	// 大小写敏感：handleRequest 不匹配 handle_request
	res, _ := SearchServiceCode(context.Background(), root, "handle_request", false, 0)
	for _, m := range res.Matches {
		if m.File == "main.go" || m.File == "handler.go" {
			t.Errorf("case-sensitive search should not match camelCase: %+v", m)
		}
	}
	found := false
	for _, m := range res.Matches {
		if m.File == "app.php" {
			found = true
		}
	}
	if !found {
		t.Error("expected handle_request in app.php")
	}

	// 正则：func\s+\w+Request
	res, _ = SearchServiceCode(context.Background(), root, `func\s+\w+Request`, true, 0)
	if len(res.Matches) == 0 {
		t.Error("regex search should match function declarations")
	}

	// 非法正则
	if _, err := SearchServiceCode(context.Background(), root, `(unclosed`, true, 0); err == nil {
		t.Error("invalid regex should return error")
	}
	// 空关键字
	if _, err := SearchServiceCode(context.Background(), root, "   ", true, 0); err == nil {
		t.Error("empty query should return error")
	}
}

func TestSearchServiceCodeLimits(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	for i := 0; i < 500; i++ {
		sb.WriteString("needle\n")
	}
	writeTestFile(t, filepath.Join(root, "big.txt"), sb.String())

	res, _ := SearchServiceCode(context.Background(), root, "needle", true, 50)
	if len(res.Matches) != 50 || !res.Truncated {
		t.Errorf("expected 50 matches with truncated=true, got %d truncated=%v", len(res.Matches), res.Truncated)
	}
	// max_results 上限
	res, _ = SearchServiceCode(context.Background(), root, "needle", true, 99999)
	if len(res.Matches) != codeSearchMaxResults {
		t.Errorf("max_results should be capped at %d, got %d", codeSearchMaxResults, len(res.Matches))
	}
}

func TestSearchServiceCodeSkipsBinaryAndLargeFiles(t *testing.T) {
	root := t.TempDir()
	// 二进制内容但扩展名在白名单内
	writeTestFile(t, filepath.Join(root, "data.json"), "needle\x00binary\n")
	res, _ := SearchServiceCode(context.Background(), root, "needle", true, 0)
	if len(res.Matches) != 0 {
		t.Errorf("binary file should be skipped, got %v", res.Matches)
	}
	// 超过大小上限的文件
	big := strings.Repeat("x", codeSearchMaxFileByte+1) + "\nneedle\n"
	writeTestFile(t, filepath.Join(root, "huge.txt"), big)
	res, _ = SearchServiceCode(context.Background(), root, "needle", true, 0)
	if len(res.Matches) != 0 {
		t.Errorf("oversized file should be skipped, got %v", res.Matches)
	}
}

func TestIsCodeSearchableFile(t *testing.T) {
	allowed := []string{"main.go", "app.php", "index.js", "docker-compose.yml", "Makefile", "Dockerfile", "go.mod", "README.md", ".env.example", "style.scss", "query.sql", "notes.txt"}
	for _, name := range allowed {
		if !isCodeSearchableFile(name) {
			t.Errorf("expected %q to be searchable", name)
		}
	}
	denied := []string{".env", ".env.local", ".env.production", ".env.test", "server.pem", "private.key", "cert.crt", "id_rsa", "id_ed25519", "data.db", "cache.sqlite", "app", "image.png", "archive.zip", "binary", ".gitignore", ".DS_Store"}
	for _, name := range denied {
		if isCodeSearchableFile(name) {
			t.Errorf("did not expect %q to be searchable", name)
		}
	}
	// 运行时配置只在服务目录根下拒绝，子目录中的同名文件允许
	for _, name := range []string{"dev.yml", "config.yml", "config.yaml", "prod.yml", "secrets.yaml"} {
		if isCodeSearchableFileAt(name, name) {
			t.Errorf("root-level runtime config %q should not be searchable", name)
		}
		if !isCodeSearchableFileAt("deploy/"+name, name) {
			t.Errorf("subdir config %q should be searchable", "deploy/"+name)
		}
	}
}

func TestResolveServiceCodeFileSecurity(t *testing.T) {
	root := setupCodeProject(t)

	// 正常文件
	rel, abs, err := ResolveServiceCodeFile(root, "handler.go")
	if err != nil || rel != "handler.go" || !strings.HasSuffix(abs, "handler.go") {
		t.Fatalf("normal resolve failed: rel=%q err=%v", rel, err)
	}
	// 带 ./ 前缀与子目录
	if _, _, err := ResolveServiceCodeFile(root, "./internal/service.go"); err != nil {
		t.Errorf("subdir resolve failed: %v", err)
	}

	// 根目录下的运行时配置含数据库密码等，整体拒绝；子目录中的同名文件允许
	writeTestFile(t, filepath.Join(root, "dev.yml"), "database:\n  pwd: secret\n")
	writeTestFile(t, filepath.Join(root, "config.yaml"), "pwd: secret\n")
	writeTestFile(t, filepath.Join(root, "deploy", "config.yaml"), "image: app\n")
	if _, _, err := ResolveServiceCodeFile(root, "deploy/config.yaml"); err != nil {
		t.Errorf("config in subdir should be allowed: %v", err)
	}

	// 必须拒绝的路径
	denied := []string{
		"", "/etc/passwd", "../etc/passwd", "internal/../../etc/passwd",
		".env", ".env.production", "server.pem", "id_rsa",
		"vendor/pkg/a.go", "node_modules/m/index.js", "logs/app.log",
		"dev.yml", "config.yaml",
		"missing.go", "internal", ".",
	}
	for _, p := range denied {
		if _, _, err := ResolveServiceCodeFile(root, p); err == nil {
			t.Errorf("expected rejection for %q", p)
		}
	}
}

func TestResolveServiceCodeFileRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "secret.go"), "package secret\n")
	if err := os.Symlink(filepath.Join(outside, "secret.go"), filepath.Join(root, "link.go")); err != nil {
		t.Skip("symlink not supported:", err)
	}
	if _, _, err := ResolveServiceCodeFile(root, "link.go"); err == nil {
		t.Error("symlink escaping service dir must be rejected")
	}
	// 目录符号链接逃逸
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err == nil {
		if _, _, err := ResolveServiceCodeFile(root, "escape/secret.go"); err == nil {
			t.Error("symlinked dir escaping service dir must be rejected")
		}
	}
}

func TestReadServiceCodeFile(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	for i := 1; i <= 1000; i++ {
		sb.WriteString("line ")
		sb.WriteString(itoa(i))
		sb.WriteString("\n")
	}
	writeTestFile(t, filepath.Join(root, "big.go"), sb.String())
	writeTestFile(t, filepath.Join(root, "crlf.go"), "a\r\nb\r\n")

	// 默认从第 1 行读 200 行
	res, err := ReadServiceCodeFile(root, "big.go", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalLines != 1000 || len(res.Lines) != codeReadDefaultLines || res.StartLine != 1 || res.EndLine != codeReadDefaultLines {
		t.Fatalf("unexpected default read: %+v", res)
	}
	if !res.Truncated || res.Lines[0] != "line 1" || res.Lines[199] != "line 200" {
		t.Errorf("unexpected lines: first=%q last=%q truncated=%v", res.Lines[0], res.Lines[199], res.Truncated)
	}

	// 从中间读，行数上限
	res, _ = ReadServiceCodeFile(root, "big.go", 500, 10000)
	if res.StartLine != 500 || len(res.Lines) != codeReadMaxLines || res.EndLine != 499+codeReadMaxLines {
		t.Errorf("unexpected mid read: start=%d len=%d end=%d", res.StartLine, len(res.Lines), res.EndLine)
	}

	// 起始行超出范围
	res, _ = ReadServiceCodeFile(root, "big.go", 5000, 10)
	if len(res.Lines) != 0 || res.StartLine != 0 || res.TotalLines != 1000 {
		t.Errorf("out-of-range read should return empty: %+v", res)
	}

	// CRLF 归一化
	res, _ = ReadServiceCodeFile(root, "crlf.go", 1, 10)
	if len(res.Lines) != 2 || res.Lines[0] != "a" || res.Lines[1] != "b" {
		t.Errorf("CRLF should be normalized: %q", res.Lines)
	}

	// 敏感文件拒绝
	if _, err := ReadServiceCodeFile(root, ".env", 1, 10); err == nil {
		t.Error("reading .env must be rejected")
	}
}

func TestSearchServiceCodeMissingDir(t *testing.T) {
	if _, err := SearchServiceCode(context.Background(), filepath.Join(t.TempDir(), "nope"), "x", true, 0); err == nil {
		t.Error("missing dir should error")
	}
	if _, err := ReadServiceCodeFile(filepath.Join(t.TempDir(), "nope"), "x.go", 1, 10); err == nil {
		t.Error("missing dir should error")
	}
}
