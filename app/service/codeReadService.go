package service

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	codeReadDefaultLines = 200 // 默认读取行数
	codeReadMaxLines     = 400 // 单次最多读取行数
)

// CodeFileResult 文件片段读取结果
type CodeFileResult struct {
	File       string   `json:"file"`        // 相对服务目录
	TotalLines int      `json:"total_lines"` // 文件总行数
	StartLine  int      `json:"start_line"`  // 本次读取的起始行（1 起）
	EndLine    int      `json:"end_line"`    // 本次读取的结束行
	Lines      []string `json:"lines"`       // 行内容（不带行号）
	Truncated  bool     `json:"truncated"`   // 单行被截断或未读到文件末尾
}

// ResolveServiceCodeFile 校验 file 参数并返回绝对路径。
// 只允许访问服务目录内、通过 isCodeSearchableFile 的常规文件；拒绝绝对路径、路径穿越与符号链接逃逸。
func ResolveServiceCodeFile(serviceDir, file string) (string, string, error) {
	file = strings.TrimSpace(file)
	file = strings.TrimPrefix(file, "./")
	if file == "" {
		return "", "", errors.New("请提供文件路径（来自 search_service_code 的 file 字段）")
	}
	if filepath.IsAbs(file) {
		return "", "", errors.New("不允许使用绝对路径")
	}
	clean := filepath.Clean(filepath.FromSlash(file))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", "", errors.New("不允许访问服务目录之外的路径")
	}

	realDir, err := resolveServiceDir(serviceDir)
	if err != nil {
		return "", "", err
	}
	// 逐段校验目录名，避免通过已被跳过的目录（如 vendor）或符号链接绕过
	rel := filepath.ToSlash(clean)
	for _, seg := range strings.Split(rel, "/") {
		lower := strings.ToLower(seg)
		if codeSearchSkippedDirs[lower] {
			return "", "", fmt.Errorf("不允许访问目录: %s", seg)
		}
	}
	name := filepath.Base(clean)
	if !isCodeSearchableFileAt(rel, name) {
		return "", "", fmt.Errorf("出于安全考虑，不允许读取该文件: %s", rel)
	}

	abs := filepath.Join(realDir, clean)
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", fmt.Errorf("文件不存在: %s", rel)
		}
		return "", "", fmt.Errorf("无法访问文件: %s", rel)
	}
	if !isPathWithin(realDir, realPath) {
		return "", "", errors.New("不允许访问服务目录之外的路径")
	}
	info, err := os.Stat(realPath)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("不是可读取的常规文件: %s", rel)
	}
	return rel, realPath, nil
}

// ReadServiceCodeFile 按行读取文件片段（行号从 1 起）
func ReadServiceCodeFile(serviceDir, file string, startLine, lines int) (*CodeFileResult, error) {
	rel, abs, err := ResolveServiceCodeFile(serviceDir, file)
	if err != nil {
		return nil, err
	}
	if startLine < 1 {
		startLine = 1
	}
	if lines <= 0 {
		lines = codeReadDefaultLines
	}
	if lines > codeReadMaxLines {
		lines = codeReadMaxLines
	}

	f, err := os.Open(abs)
	if err != nil {
		return nil, fmt.Errorf("打开文件失败: %v", err)
	}
	defer f.Close()

	result := &CodeFileResult{File: rel, StartLine: startLine, Lines: make([]string, 0, lines)}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		if lineNo < startLine {
			continue
		}
		if len(result.Lines) >= lines {
			result.Truncated = true
			// 继续计数以得到准确的 total_lines
			continue
		}
		text := strings.TrimRight(scanner.Text(), "\r")
		// 源码中常有硬编码的密钥/密码，返回给模型前脱敏
		text = redactLogLine(text)
		if len([]rune(text)) > codeSearchMaxLineRunes*4 {
			text = truncateRunes(text, codeSearchMaxLineRunes*4)
			result.Truncated = true
		}
		result.Lines = append(result.Lines, text)
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("读取文件失败: %v", err)
	}
	result.TotalLines = lineNo
	if len(result.Lines) > 0 {
		result.EndLine = startLine + len(result.Lines) - 1
	} else {
		// 起始行超出文件范围时，不返回无效的区间
		result.StartLine = 0
	}
	return result, nil
}
