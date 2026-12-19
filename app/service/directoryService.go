package service

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const DefaultProjectDirRoot = "/data/wwwroot"

// DirectoryItem 目录项
type DirectoryItem struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsGitRepo   bool   `json:"is_git_repo"`
	ProjectType string `json:"project_type"`
	ProjectName string `json:"project_name"`
}

// DirectoryListResult 目录列表结果
type DirectoryListResult struct {
	Root      string          `json:"root"`
	Path      string          `json:"path"`
	Parent    string          `json:"parent"`
	IsGitRepo bool            `json:"is_git_repo"`
	Dirs      []DirectoryItem `json:"dirs"`
}

// ProjectDetection 项目类型和推荐命令
type ProjectDetection struct {
	Dir                string `json:"dir"`
	ProjectType        string `json:"project_type"`
	ProjectName        string `json:"project_name"`
	SuggestedName      string `json:"suggested_name"`
	DetectedPort       int    `json:"detected_port"`
	CmdStart           string `json:"cmd_start"`
	CmdStop            string `json:"cmd_stop"`
	CmdRestart         string `json:"cmd_restart"`
	StartScript        string `json:"start_script"`
	StartScriptExists  bool   `json:"start_script_exists"`
	NeedGenerateScript bool   `json:"need_generate_script"`
}

const goStartScriptTemplate = `#!/bin/bash
set -e

cd "$(dirname "$0")"

APP_BIN="${APP_BIN:-}"
LOG_FILE="./logs/app.log"
mkdir -p "$(dirname "$LOG_FILE")"

if [ -z "$APP_BIN" ]; then
    for bin in app server main later_ctl api; do
        if [ -x "./$bin" ]; then
            APP_BIN="./$bin"
            break
        fi
    done
fi

if [ -z "$APP_BIN" ]; then
    echo "未找到可执行文件。请先编译，例如: go build -o app main.go" >&2
    exit 1
fi

nohup "$APP_BIN" >> "$LOG_FILE" 2>&1 &
echo $! > "./app.pid"
echo "started $APP_BIN (pid $!)"
`

// ListDirectories 列出服务器指定目录下的子目录（限制在根目录内）
func ListDirectories(root, requested string) (*DirectoryListResult, error) {
	rootAbs, pathAbs, err := resolveDirectory(root, requested)
	if err != nil {
		return nil, err
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootReal = rootAbs
	}

	entries, err := os.ReadDir(pathAbs)
	if err != nil {
		return nil, fmt.Errorf("读取目录失败: %v", err)
	}

	result := &DirectoryListResult{
		Root:      rootAbs,
		Path:      pathAbs,
		IsGitRepo: isGitRepoDir(pathAbs),
		Dirs:      make([]DirectoryItem, 0),
	}
	if pathAbs != rootAbs {
		result.Parent = filepath.Dir(pathAbs)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !entry.IsDir() {
			continue
		}
		childPath := filepath.Join(pathAbs, name)
		// 防止符号链接逃逸根目录
		if realChild, err := filepath.EvalSymlinks(childPath); err == nil && !isPathWithin(rootReal, realChild) {
			continue
		}
		item := DirectoryItem{
			Name:      name,
			Path:      childPath,
			IsGitRepo: isGitRepoDir(childPath),
		}
		if detection, err := DetectProjectTemplate(childPath); err == nil {
			item.ProjectType = detection.ProjectType
			item.ProjectName = detection.ProjectName
		}
		result.Dirs = append(result.Dirs, item)
	}
	return result, nil
}

// ResolveProjectDirectory 解析并校验项目目录，限制在默认根目录内
func ResolveProjectDirectory(requested string) (string, error) {
	_, pathAbs, err := resolveDirectory(DefaultProjectDirRoot, requested)
	return pathAbs, err
}

// DetectProjectDirectory 识别默认根目录下指定项目的类型和命令
func DetectProjectDirectory(requested string) (*ProjectDetection, error) {
	dir, err := ResolveProjectDirectory(requested)
	if err != nil {
		return nil, err
	}
	return DetectProjectTemplate(dir)
}

// DetectProjectTemplate 根据项目文件识别启动 / 停止 / 重启命令
func DetectProjectTemplate(dir string) (*ProjectDetection, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("目录不存在: %s", dir)
		}
		return nil, fmt.Errorf("无法访问目录: %v", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("不是有效目录: %s", dir)
	}

	cleanDir := filepath.Clean(dir)
	detection := &ProjectDetection{
		Dir:           dir,
		ProjectType:   "unknown",
		ProjectName:   "未知项目",
		SuggestedName: filepath.Base(cleanDir),
	}

	switch {
	case fileExists(filepath.Join(dir, "go.mod")):
		detection.ProjectType = "go"
		detection.ProjectName = "Go 项目"
		if isGoZeroProject(dir) {
			detection.ProjectName = "Go 项目（go-zero）"
			detection.DetectedPort = detectGoZeroPort(dir)
		}
		detection.CmdStart = "./start.sh"
		detection.StartScript = filepath.Join(dir, "start.sh")
		detection.StartScriptExists = fileExists(detection.StartScript)
		detection.NeedGenerateScript = !detection.StartScriptExists
	case fileExists(filepath.Join(dir, "easyswoole")) || composerRequiresEasyswoole(filepath.Join(dir, "composer.json")):
		detection.ProjectType = "easyswoole"
		detection.ProjectName = "EasySwoole 项目"
		detection.DetectedPort = detectEasySwooleDevPort(dir)
		phpBin := detectPHPBinary()
		detection.CmdStart = phpBin + " easyswoole server start -d"
		detection.CmdStop = phpBin + " easyswoole server stop"
		// 部分 EasySwoole 版本不支持 server restart；
		// 重启命令留空时，LaterCtl 会使用「停止 + 启动」
		detection.CmdRestart = ""
	case fileExists(filepath.Join(dir, "composer.json")) ||
		fileExists(filepath.Join(dir, "index.php")) ||
		fileExists(filepath.Join(dir, "public", "index.php")):
		detection.ProjectType = "php"
		detection.ProjectName = "PHP-FPM 项目"
		// PHP-FPM 项目由 PHP-FPM / Nginx 托管，不需要启动、停止、重启命令
		detection.CmdStart = ""
		detection.CmdStop = ""
		detection.CmdRestart = ""
	}

	return detection, nil
}

var (
	easySwooleMainPortPattern = regexp.MustCompile(`(?s)['"]MAIN_SERVER['"]\s*=>\s*\[.*?['"]PORT['"]\s*=>\s*(\d+)`)
	easySwoolePortPattern     = regexp.MustCompile(`['"]PORT['"]\s*=>\s*(\d+)`)
)

// detectEasySwooleDevPort 从 EasySwoole dev.php 中读取 MAIN_SERVER 端口
func detectEasySwooleDevPort(dir string) int {
	data, err := os.ReadFile(filepath.Join(dir, "dev.php"))
	if err != nil {
		return 0
	}
	content := string(data)
	for _, pattern := range []*regexp.Regexp{easySwooleMainPortPattern, easySwoolePortPattern} {
		matches := pattern.FindStringSubmatch(content)
		if len(matches) < 2 {
			continue
		}
		if port, err := strconv.Atoi(matches[1]); err == nil && port > 0 && port <= 65535 {
			return port
		}
	}
	return 0
}

// isGoZeroProject 判断 go.mod 是否使用 go-zero
func isGoZeroProject(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "go-zero")
}

// detectGoZeroPort 从 go-zero 常见配置文件（etc/*.yaml 等）提取端口
func detectGoZeroPort(dir string) int {
	files := goZeroConfigFiles(dir)
	for _, file := range files {
		info, err := os.Stat(file)
		if err != nil || info.IsDir() || info.Size() > 2*1024*1024 {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if port := extractGoZeroPort(data); port > 0 {
			return port
		}
	}
	return 0
}

func goZeroConfigFiles(dir string) []string {
	var files []string
	seen := make(map[string]bool)
	addIfConfig := func(path string) {
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".yaml" && ext != ".yml" && ext != ".json" {
			return
		}
		if !seen[path] {
			seen[path] = true
			files = append(files, path)
		}
	}

	for _, sub := range []string{"etc", "conf"} {
		base := filepath.Join(dir, sub)
		if info, err := os.Stat(base); err != nil || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			addIfConfig(path)
			return nil
		})
	}
	for _, pattern := range []string{"*.yaml", "*.yml", "*.json"} {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, path := range matches {
			addIfConfig(path)
		}
	}
	sort.Strings(files)
	return files
}

// extractGoZeroPort 解析 go-zero YAML/JSON 配置顶层 Port / ListenOn
func extractGoZeroPort(data []byte) int {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || len(root.Content) == 0 {
		return 0
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return 0
	}

	var listenOnPort int
	for i := 0; i+1 < len(doc.Content); i += 2 {
		key := strings.ToLower(strings.TrimSpace(doc.Content[i].Value))
		value := strings.TrimSpace(doc.Content[i+1].Value)
		switch key {
		case "port":
			if port := parsePortNumber(value); port > 0 {
				return port
			}
		case "listenon":
			if port := parseListenOnPort(value); port > 0 {
				listenOnPort = port
			}
		}
	}
	return listenOnPort
}

func parsePortNumber(value string) int {
	port, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || port <= 0 || port > 65535 {
		return 0
	}
	return port
}

func parseListenOnPort(value string) int {
	value = strings.Trim(strings.TrimSpace(value), `"'`)
	if idx := strings.LastIndex(value, ":"); idx >= 0 {
		value = value[idx+1:]
	}
	return parsePortNumber(value)
}

// GenerateGoStartScript 为默认项目根目录下的 Go 项目生成通用启动脚本；已存在时不覆盖
func GenerateGoStartScript(requested string) (string, bool, error) {
	dir, err := ResolveProjectDirectory(requested)
	if err != nil {
		return "", false, err
	}
	return GenerateGoStartScriptAt(dir)
}

// GenerateGoStartScriptAt 为指定 Go 项目目录生成通用启动脚本；已存在时不覆盖
func GenerateGoStartScriptAt(dir string) (string, bool, error) {
	if !fileExists(filepath.Join(dir, "go.mod")) {
		return "", false, fmt.Errorf("目录不是 Go 项目: %s", dir)
	}

	scriptPath := filepath.Join(dir, "start.sh")
	if fileExists(scriptPath) {
		return scriptPath, false, nil
	}
	if err := os.WriteFile(scriptPath, []byte(goStartScriptTemplate), 0755); err != nil {
		return scriptPath, false, fmt.Errorf("生成启动脚本失败: %v", err)
	}
	return scriptPath, true, nil
}

// resolveDirectory 校验并解析 root 下实际访问的目录
func resolveDirectory(root, requested string) (string, string, error) {
	if strings.TrimSpace(root) == "" {
		root = DefaultProjectDirRoot
	}
	rootAbs, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return "", "", fmt.Errorf("无效的根目录: %v", err)
	}
	rootInfo, err := os.Stat(rootAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", fmt.Errorf("根目录不存在: %s", rootAbs)
		}
		return "", "", fmt.Errorf("无法访问根目录: %v", err)
	}
	if !rootInfo.IsDir() {
		return "", "", fmt.Errorf("根路径不是目录: %s", rootAbs)
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootReal = rootAbs
	}

	target := strings.TrimSpace(requested)
	if target == "" {
		target = rootAbs
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(rootAbs, target)
	}
	pathAbs, err := filepath.Abs(filepath.Clean(target))
	if err != nil {
		return "", "", fmt.Errorf("无效的目录路径: %v", err)
	}
	if !isPathWithin(rootAbs, pathAbs) {
		return "", "", fmt.Errorf("只能浏览 %s 下的目录", rootAbs)
	}

	realPath, err := filepath.EvalSymlinks(pathAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", fmt.Errorf("目录不存在: %s", pathAbs)
		}
		return "", "", fmt.Errorf("无法访问目录: %v", err)
	}
	if !isPathWithin(rootReal, realPath) {
		return "", "", fmt.Errorf("只能浏览 %s 下的目录", rootAbs)
	}
	info, err := os.Stat(realPath)
	if err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("不是有效目录: %s", pathAbs)
	}

	return rootAbs, pathAbs, nil
}

func isPathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

func isGitRepoDir(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func composerRequiresEasyswoole(composerFile string) bool {
	data, err := os.ReadFile(composerFile)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "easyswoole/easyswoole")
}

// detectPHPBinary 自动选择服务器上版本最高的 PHP CLI
func detectPHPBinary() string {
	matches, _ := filepath.Glob("/usr/local/php*/bin/php")
	bestPath := "php"
	bestVersion := int64(-1)

	for _, path := range matches {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}
		parts := strings.Split(filepath.Base(filepath.Dir(filepath.Dir(path))), "php")
		if len(parts) != 2 {
			continue
		}
		version, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || version <= bestVersion {
			continue
		}
		bestVersion = version
		bestPath = path
	}
	return bestPath
}
