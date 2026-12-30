package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// 日志自动发现：LaterCtl 不保存业务服务的运行日志，服务由 nohup 拉起后各自写文件，
// 这里按服务目录自动找出 log/Log/logs/*.log 等常见落点，供 MCP 查询。

const (
	logDiscoverMaxDepth   = 3                // 相对服务目录的最大扫描深度
	logDiscoverMaxFiles   = 200              // 单个服务最多返回的日志文件数
	logDiscoverCacheTTL   = 10 * time.Second // 目录扫描结果缓存时间
	logDiscoverMaxEntries = 20000            // 单次扫描最多处理的目录项，防止超大目录阻塞
)

// LogFileInfo 自动发现的日志文件
type LogFileInfo struct {
	Path        string    `json:"path"`         // 相对服务目录的路径，MCP 读取时作为 file 参数
	Name        string    `json:"name"`         // 文件名
	Size        int64     `json:"size"`         // 字节数
	ModTime     time.Time `json:"mod_time"`     // 最后修改时间
	IsDefault   bool      `json:"is_default"`   // 是否为默认日志（logs/app.log 等）
	DisplayName string    `json:"display_name"` // 展示用名称
}

type logDiscoverCacheEntry struct {
	files    []LogFileInfo
	expireAt time.Time
}

var (
	logDiscoverCacheMu sync.Mutex
	logDiscoverCache   = map[string]logDiscoverCacheEntry{}
)

// logDirNames 常见日志目录名（小写比较）
var logDirNames = map[string]bool{
	"logs": true,
	"log":  true,
}

// logDirHints 不叫 log 但通常放日志的目录（相对服务目录）
var logDirHints = []string{"runtime", "storage/logs", "var/log"}

// logFileExts 日志文件扩展名（小写比较）
var logFileExts = map[string]bool{
	".log":   true,
	".out":   true,
	".err":   true,
	".trace": true,
}

// skipDirNames 扫描时跳过的目录
var skipDirNames = map[string]bool{
	"vendor":            true,
	"node_modules":      true,
	".git":              true,
	"cache":             true,
	"caches":            true,
	"dist":              true,
	"storage/framework": true,
}

// rotatedLogPattern 匹配 *.log.YYYY-MM-DD、*.log.1、*.log-20260101.gz 等轮转文件
var rotatedLogPattern = regexp.MustCompile(`(?i)\.log(\.\d{4}-?\d{2}-?\d{2}|[-.]\d+)(\.gz)?$`)

// defaultLogFileNames 共享启动脚本与常见框架的默认日志文件名（小写比较）
var defaultLogFileNames = map[string]bool{
	"app.log":    true,
	"error.log":  true,
	"debug.log":  true,
	"stderr.log": true,
	"nohup.out":  true,
}

// DiscoverServiceLogs 扫描服务目录，返回按修改时间倒序的日志文件列表（结果缓存 10 秒）
func DiscoverServiceLogs(ctx context.Context, serviceDir string) ([]LogFileInfo, error) {
	serviceDir = strings.TrimSpace(serviceDir)
	if serviceDir == "" {
		return nil, errors.New("服务目录为空")
	}
	realDir, err := filepath.EvalSymlinks(serviceDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("服务目录不存在: %s", serviceDir)
		}
		return nil, fmt.Errorf("无法访问服务目录: %v", err)
	}
	info, err := os.Stat(realDir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("服务目录无效: %s", serviceDir)
	}

	now := time.Now()
	logDiscoverCacheMu.Lock()
	if entry, ok := logDiscoverCache[realDir]; ok && now.Before(entry.expireAt) {
		files := entry.files
		logDiscoverCacheMu.Unlock()
		return files, nil
	}
	logDiscoverCacheMu.Unlock()

	files, err := scanServiceLogFiles(ctx, realDir)
	if err != nil {
		return nil, err
	}

	logDiscoverCacheMu.Lock()
	logDiscoverCache[realDir] = logDiscoverCacheEntry{files: files, expireAt: time.Now().Add(logDiscoverCacheTTL)}
	if len(logDiscoverCache) > 500 {
		// 服务数量远小于上限时不会触发，避免长期运行无限增长
		for key := range logDiscoverCache {
			delete(logDiscoverCache, key)
			break
		}
	}
	logDiscoverCacheMu.Unlock()
	return files, nil
}

// scanServiceLogFiles 遍历服务目录收集日志文件，不可读的子目录直接跳过
func scanServiceLogFiles(ctx context.Context, realDir string) ([]LogFileInfo, error) {
	var collected []LogFileInfo
	entries := 0
	err := filepath.WalkDir(realDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		entries++
		if entries > logDiscoverMaxEntries {
			return fs.SkipAll
		}

		rel, relErr := filepath.Rel(realDir, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		depth := strings.Count(rel, "/") + 1

		if d.IsDir() {
			if depth >= logDiscoverMaxDepth || skipDirNames[rel] || skipDirNames[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}

		if !isServiceLogFile(rel, d.Name()) {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		collected = append(collected, buildLogFileInfo(rel, info))
		if len(collected) >= logDiscoverMaxFiles {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}

	sort.Slice(collected, func(i, j int) bool {
		if collected[i].ModTime.Equal(collected[j].ModTime) {
			return collected[i].Path < collected[j].Path
		}
		return collected[i].ModTime.After(collected[j].ModTime)
	})
	return collected, nil
}

// isServiceLogFile 判断文件是否为日志：*.log/*.out 等扩展名、轮转文件，或位于 log/logs 目录内
func isServiceLogFile(rel, name string) bool {
	lowerRel := strings.ToLower(rel)
	lowerName := strings.ToLower(name)
	if strings.HasPrefix(lowerName, ".") {
		return false
	}
	if logFileExts[filepath.Ext(lowerName)] || rotatedLogPattern.MatchString(lowerName) {
		return true
	}
	// 日志目录内无扩展名或非常规扩展名的文件也算日志（如 logs/20240101、Log/server-1）
	if idx := strings.LastIndex(lowerRel, "/"); idx >= 0 {
		for _, seg := range strings.Split(lowerRel[:idx], "/") {
			if logDirNames[seg] || isLogHintDir(lowerRel[:idx]) {
				return true
			}
		}
	}
	return false
}

// isLogHintDir 判断相对目录是否为 runtime、storage/logs 等惯用日志目录
func isLogHintDir(lowerDir string) bool {
	for _, hint := range logDirHints {
		if lowerDir == hint || strings.HasPrefix(lowerDir, hint+"/") {
			return true
		}
	}
	return false
}

// buildLogFileInfo 组装日志文件信息；路径统一为相对服务目录的 slash 形式
func buildLogFileInfo(rel string, info os.FileInfo) LogFileInfo {
	return LogFileInfo{
		Path:        rel,
		Name:        filepath.Base(rel),
		Size:        info.Size(),
		ModTime:     info.ModTime(),
		IsDefault:   defaultLogFileNames[strings.ToLower(filepath.Base(rel))],
		DisplayName: rel,
	}
}

// ResolveServiceLogFile 校验 file 参数并返回绝对路径：只允许访问服务目录内、已发现的日志文件
func ResolveServiceLogFile(ctx context.Context, serviceDir, file string) (*LogFileInfo, string, error) {
	files, err := DiscoverServiceLogs(ctx, serviceDir)
	if err != nil {
		return nil, "", err
	}
	file = strings.TrimSpace(file)
	if file == "" {
		// 未指定文件时优先返回默认日志，否则取最近修改的文件
		for i := range files {
			if files[i].IsDefault {
				return &files[i], filepath.Join(serviceDir, filepath.FromSlash(files[i].Path)), nil
			}
		}
		if len(files) > 0 {
			return &files[0], filepath.Join(serviceDir, filepath.FromSlash(files[0].Path)), nil
		}
		return nil, "", errors.New("未发现日志文件")
	}
	file = strings.TrimPrefix(file, "./")
	for i := range files {
		if files[i].Path == file {
			abs := filepath.Join(serviceDir, filepath.FromSlash(files[i].Path))
			return &files[i], abs, nil
		}
	}
	return nil, "", fmt.Errorf("日志文件不存在或不在允许范围内: %s", file)
}
