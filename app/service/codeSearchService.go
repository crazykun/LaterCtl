package service

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// 代码检索：在服务目录内做全文搜索，供 AI 定位实现、排查问题。
// 与日志不同，源码目录含 .env、密钥等敏感文件，这里默认只搜常见代码/配置扩展名，
// 并跳过依赖目录与二进制文件。

const (
	codeSearchMaxResults   = 200     // 单次最多返回的匹配数
	codeSearchMaxFiles     = 20000   // 单次最多扫描的文件数
	codeSearchMaxFileByte  = 2 << 20 // 超过 2MB 的文件跳过（多为生成物或数据文件）
	codeSearchMaxLineRunes = 500     // 单行展示的字符上限
)

// CodeSearchMatch 单条匹配
type CodeSearchMatch struct {
	File string `json:"file"` // 相对服务目录的路径
	Line int    `json:"line"` // 行号（1 起）
	Text string `json:"text"` // 匹配行内容（截断）
}

// CodeSearchResult 搜索结果
type CodeSearchResult struct {
	Query        string            `json:"query"`
	FilesScanned int               `json:"files_scanned"`
	Matches      []CodeSearchMatch `json:"matches"`
	Truncated    bool              `json:"truncated"` // 是否因结果/文件数上限被截断
}

// codeSearchExts 允许检索的扩展名（小写）
var codeSearchExts = map[string]bool{
	".go": true, ".php": true, ".js": true, ".ts": true, ".jsx": true, ".tsx": true,
	".vue": true, ".py": true, ".java": true, ".rb": true, ".rs": true, ".c": true,
	".cpp": true, ".h": true, ".hpp": true, ".cs": true, ".kt": true, ".swift": true,
	".scala": true, ".lua": true, ".sh": true, ".bash": true, ".zsh": true,
	".sql": true, ".html": true, ".htm": true, ".css": true, ".scss": true, ".less": true,
	".json": true, ".yaml": true, ".yml": true, ".toml": true, ".xml": true, ".ini": true, ".cfg": true, ".conf": true,
	".md": true, ".txt": true, ".proto": true, ".graphql": true,
}

// codeSearchSpecialFiles 无扩展名但允许检索的文件名（小写）
var codeSearchSpecialFiles = map[string]bool{
	"makefile": true, "dockerfile": true, "license": true, "readme": true,
	"go.mod": true, "go.sum": true,
}

// codeSearchSkippedDirs 跳过的目录名（小写）
var codeSearchSkippedDirs = map[string]bool{
	"vendor": true, "node_modules": true, ".git": true, "dist": true, "build": true,
	"cache": true, "caches": true, "storage": true, "runtime": true, "logs": true, "log": true,
	".idea": true, ".vscode": true, "coverage": true, "__pycache__": true, ".next": true,
}

// codeSearchSensitiveExts 永远不检索/读取的扩展名（小写）
var codeSearchSensitiveExts = map[string]bool{
	".pem": true, ".key": true, ".crt": true, ".cer": true, ".p12": true, ".pfx": true, ".jks": true,
	".keystore": true, ".kdbx": true, ".sqlite": true, ".db": true,
}

// codeSearchRuntimeConfigs 服务目录根下的运行时配置（含数据库密码等），不允许检索/读取。
// 只匹配根目录下的文件，子目录中的同名文件多为模板或示例。
var codeSearchRuntimeConfigs = map[string]bool{
	"dev.yml": true, "dev.yaml": true, "prod.yml": true, "prod.yaml": true, "production.yml": true,
	"config.yml": true, "config.yaml": true, "local.yml": true, "local.yaml": true, "settings.yml": true,
	"database.yml": true, "database.yaml": true, "secrets.yml": true, "secrets.yaml": true,
}

// isCodeSearchableFile 判断文件是否可被检索/读取：拒绝 .env 系列与密钥/证书，仅放行常见代码/配置扩展名。
// rel 为相对服务目录的路径，用于识别根目录下的运行时配置。
func isCodeSearchableFile(name string) bool {
	return isCodeSearchableFileAt("", name)
}

func isCodeSearchableFileAt(rel, name string) bool {
	lower := strings.ToLower(name)
	// 根目录下的运行时配置含数据库密码等，整体拒绝
	if !strings.Contains(filepath.ToSlash(rel), "/") && codeSearchRuntimeConfigs[lower] {
		return false
	}
	if strings.HasPrefix(lower, ".env") {
		// .env.example 等模板文件不含真实密钥，允许
		return strings.HasSuffix(lower, ".example")
	}
	if codeSearchSensitiveExts[filepath.Ext(lower)] {
		return false
	}
	// 无扩展名的特殊文件（Makefile/Dockerfile）及 go.mod/go.sum 这类扩展名不在白名单的文件
	if codeSearchSpecialFiles[lower] {
		return true
	}
	ext := strings.ToLower(filepath.Ext(lower))
	if ext == "" {
		return false
	}
	return codeSearchExts[ext]
}

// resolveServiceDir 解析服务目录为真实路径
func resolveServiceDir(serviceDir string) (string, error) {
	serviceDir = strings.TrimSpace(serviceDir)
	if serviceDir == "" {
		return "", errors.New("服务目录为空")
	}
	realDir, err := filepath.EvalSymlinks(serviceDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("服务目录不存在: %s", serviceDir)
		}
		return "", fmt.Errorf("无法访问服务目录: %v", err)
	}
	info, err := os.Stat(realDir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("服务目录无效: %s", serviceDir)
	}
	return realDir, nil
}

// SearchServiceCode 在服务目录内按正则全文搜索
func SearchServiceCode(ctx context.Context, serviceDir, query string, ignoreCase bool, maxResults int) (*CodeSearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("请提供搜索关键字或正则表达式")
	}
	if ignoreCase {
		query = "(?i)" + query
	}
	pattern, err := regexp.Compile(query)
	if err != nil {
		return nil, fmt.Errorf("正则表达式无效: %v", err)
	}
	if maxResults <= 0 || maxResults > codeSearchMaxResults {
		maxResults = codeSearchMaxResults
	}
	realDir, err := resolveServiceDir(serviceDir)
	if err != nil {
		return nil, err
	}

	result := &CodeSearchResult{Query: query, Matches: make([]CodeSearchMatch, 0)}
	err = filepath.WalkDir(realDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() {
			if path == realDir {
				return nil
			}
			if codeSearchSkippedDirs[strings.ToLower(d.Name())] {
				return fs.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(realDir, path)
		if relErr != nil || !isCodeSearchableFileAt(rel, d.Name()) {
			return nil
		}
		if result.FilesScanned >= codeSearchMaxFiles {
			result.Truncated = true
			return fs.SkipAll
		}
		if len(result.Matches) >= maxResults {
			result.Truncated = true
			return fs.SkipAll
		}
		return searchCodeFile(ctx, pattern, realDir, path, maxResults, result)
	})
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("搜索失败: %v", err)
	}
	if len(result.Matches) >= maxResults {
		result.Truncated = true
	}
	return result, nil
}

// searchCodeFile 扫描单个文件，把匹配行追加到结果
func searchCodeFile(ctx context.Context, pattern *regexp.Regexp, realDir, path string, maxResults int, result *CodeSearchResult) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > codeSearchMaxFileByte {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	result.FilesScanned++
	rel, err := filepath.Rel(realDir, path)
	if err != nil {
		return nil
	}
	rel = filepath.ToSlash(rel)

	// 先嗅探前 8KB，二进制文件直接跳过
	head := make([]byte, 8192)
	n, _ := io.ReadFull(f, head)
	if looksBinary(head[:n]) {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	lineNo := 0
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		lineNo++
		if !pattern.Match(scanner.Bytes()) {
			continue
		}
		result.Matches = append(result.Matches, CodeSearchMatch{
			File: rel,
			Line: lineNo,
			// 源码中常有硬编码的密钥/密码，返回给模型前脱敏
			Text: truncateRunes(redactLogLine(strings.TrimRight(scanner.Text(), "\r")), codeSearchMaxLineRunes),
		})
		if len(result.Matches) >= maxResults {
			result.Truncated = true
			return fs.SkipAll
		}
	}
	return nil
}

// truncateRunes 按字符数截断，避免切坏多字节字符
func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + "…"
}

// looksBinary 简单判断内容是否为二进制（含 NUL 字节）
func looksBinary(b []byte) bool {
	return bytes.IndexByte(b, 0) >= 0
}
