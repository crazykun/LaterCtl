package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 写一个测试用日志文件并返回其路径
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverServiceLogs(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "logs", "app.log"), "a\n")
	writeTestFile(t, filepath.Join(root, "runtime", "request.log.2026-12-30"), "d\n")
	writeTestFile(t, filepath.Join(root, "nohup.out"), "e\n")
	writeTestFile(t, filepath.Join(root, "app.log.1"), "f\n")
	writeTestFile(t, filepath.Join(root, "storage", "logs", "laravel.log"), "g\n")
	// 不应被发现
	writeTestFile(t, filepath.Join(root, "vendor", "pkg", "x.log"), "skip\n")
	writeTestFile(t, filepath.Join(root, "node_modules", "m", "y.log"), "skip\n")
	writeTestFile(t, filepath.Join(root, ".git", "z.log"), "skip\n")
	writeTestFile(t, filepath.Join(root, "logs", ".hidden.log"), "skip\n")
	writeTestFile(t, filepath.Join(root, "readme.md"), "not log\n")
	writeTestFile(t, filepath.Join(root, "logs", "deep", "a", "b", "c.log"), "too deep\n")

	files, err := DiscoverServiceLogs(context.Background(), root)
	if err != nil {
		t.Fatalf("DiscoverServiceLogs failed: %v", err)
	}

	got := map[string]bool{}
	for _, f := range files {
		got[f.Path] = true
	}
	for _, want := range []string{"logs/app.log", "runtime/request.log.2026-12-30", "nohup.out", "app.log.1", "storage/logs/laravel.log"} {
		if !got[want] {
			t.Errorf("expected %s in discovered files, got %v", want, got)
		}
	}
	for _, skip := range []string{"vendor/pkg/x.log", "node_modules/m/y.log", ".git/z.log", "logs/.hidden.log", "readme.md"} {
		if got[skip] {
			t.Errorf("did not expect %s in discovered files", skip)
		}
	}
	// 默认日志应被标记
	for _, f := range files {
		if f.Path == "logs/app.log" && !f.IsDefault {
			t.Errorf("logs/app.log should be marked as default")
		}
	}
}

// 目录名大小写变体（log / Log / LOG / logs / Logs）在 macOS 大小写不敏感的文件系统上无法
// 用真实目录区分，这里直接验证匹配逻辑
func TestIsServiceLogFileIsCaseInsensitive(t *testing.T) {
	for _, p := range []string{
		"log/app.log", "Log/app.log", "LOG/app.log", "logs/app.log", "Logs/app.log", "LOGS/app.log",
		"log/server-1", "Logs/20260130", "App.LOG", "var/logs/ERROR.LOG", "nohup.OUT", "app.log.2026-12-30.gz",
	} {
		if !isServiceLogFile(p, filepath.Base(p)) {
			t.Errorf("expected %q to be recognized as a log file", p)
		}
	}
	for _, p := range []string{"src/main.go", "docs/readme.md", "logs/.hidden"} {
		if isServiceLogFile(p, filepath.Base(p)) {
			t.Errorf("did not expect %q to be recognized as a log file", p)
		}
	}
}

func TestDiscoverServiceLogsReturnsErrorForMissingDir(t *testing.T) {
	if _, err := DiscoverServiceLogs(context.Background(), filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("expected error for missing directory")
	}
}

func TestResolveServiceLogFile(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "logs", "app.log"), "x\n")
	writeTestFile(t, filepath.Join(root, "logs", "other.log"), "y\n")

	// 留空读取默认日志
	info, abs, err := ResolveServiceLogFile(context.Background(), root, "")
	if err != nil {
		t.Fatalf("default resolve failed: %v", err)
	}
	if info.Path != "logs/app.log" || !strings.HasSuffix(abs, filepath.Join("logs", "app.log")) {
		t.Fatalf("unexpected default: %+v %s", info, abs)
	}

	// 指定已发现的文件
	if _, _, err := ResolveServiceLogFile(context.Background(), root, "logs/other.log"); err != nil {
		t.Fatalf("explicit resolve failed: %v", err)
	}

	// 路径穿越与未发现文件必须被拒绝
	for _, bad := range []string{"../etc/passwd", "logs/../../etc/passwd", "/etc/passwd", "logs/missing.log", "readme.md"} {
		if _, _, err := ResolveServiceLogFile(context.Background(), root, bad); err == nil {
			t.Errorf("expected rejection for %q", bad)
		}
	}
}

func TestReadServiceLogTail(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 500; i++ {
		sb.WriteString("line ")
		sb.WriteString(itoa(i))
		sb.WriteString("\n")
	}
	path := filepath.Join(t.TempDir(), "app.log")
	writeTestFile(t, path, sb.String())

	// 默认取最后 N 行，顺序为旧→新
	res, err := ReadServiceLogTail(path, 3, "")
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if len(res.Lines) != 3 || res.Lines[0] != "line 498" || res.Lines[2] != "line 500" {
		t.Fatalf("unexpected lines: %v", res.Lines)
	}
	if !res.Truncated {
		t.Error("expected truncated=true when file is longer than returned lines")
	}

	// 关键字过滤
	res, err = ReadServiceLogTail(path, 10, "line 49")
	if err != nil {
		t.Fatalf("keyword read failed: %v", err)
	}
	if len(res.Lines) != 10 || res.Lines[0] != "line 490" || res.Matched != 10 {
		t.Fatalf("unexpected keyword lines: %v matched=%d", res.Lines, res.Matched)
	}

	// 无匹配返回空
	res, err = ReadServiceLogTail(path, 10, "nothing-here")
	if err != nil || len(res.Lines) != 0 {
		t.Fatalf("expected empty result, got %v err=%v", res.Lines, err)
	}

	// 行数上限
	res, _ = ReadServiceLogTail(path, logReadMaxLines+500, "")
	if len(res.Lines) != 500 {
		t.Fatalf("expected all 500 lines, got %d", len(res.Lines))
	}
}

func TestReadServiceLogTailRedactsSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	writeTestFile(t, path, `{"msg":"login","password":"p@ssw0rd","token":"abc123def456"}
Authorization: Bearer eyJhbGciOi.xxx.yyy
api_key=AKIAIOSFODNN7EXAMPLE
plain line without secrets
`)
	res, err := ReadServiceLogTail(path, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(res.Lines, "\n")
	for _, secret := range []string{"p@ssw0rd", "abc123def456", "eyJhbGciOi.xxx.yyy", "AKIAIOSFODNN7EXAMPLE"} {
		if strings.Contains(joined, secret) {
			t.Errorf("secret %q was not redacted:\n%s", secret, joined)
		}
	}
	if !strings.Contains(joined, "plain line without secrets") {
		t.Error("non-sensitive line should be kept as-is")
	}
	if !strings.Contains(joined, "password") || !strings.Contains(joined, "***") {
		t.Errorf("redacted output should keep the key and a mask:\n%s", joined)
	}
}

func TestRedactLogLineTruncatesLongLines(t *testing.T) {
	long := strings.Repeat("x", logReadMaxLineRunes+100)
	if got := truncateLogLine(long); len([]rune(got)) > logReadMaxLineRunes+20 || !strings.HasSuffix(got, "...[truncated]") {
		t.Errorf("long line was not truncated properly (len=%d)", len([]rune(got)))
	}
	if got := truncateLogLine("short"); got != "short" {
		t.Errorf("short line should be unchanged, got %q", got)
	}
}

// itoa 测试用简易整数转字符串，避免引入 strconv 仅为此处
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
