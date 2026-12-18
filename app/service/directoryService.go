package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const DefaultProjectDirRoot = "/data/wwwroot"

// DirectoryItem 目录项
type DirectoryItem struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsGitRepo bool   `json:"is_git_repo"`
}

// DirectoryListResult 目录列表结果
type DirectoryListResult struct {
	Root      string          `json:"root"`
	Path      string          `json:"path"`
	Parent    string          `json:"parent"`
	IsGitRepo bool            `json:"is_git_repo"`
	Dirs      []DirectoryItem `json:"dirs"`
}

// ListDirectories 列出服务器指定目录下的子目录（限制在根目录内）
func ListDirectories(root, requested string) (*DirectoryListResult, error) {
	if strings.TrimSpace(root) == "" {
		root = DefaultProjectDirRoot
	}
	rootAbs, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return nil, fmt.Errorf("无效的根目录: %v", err)
	}
	rootInfo, err := os.Stat(rootAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("根目录不存在: %s", rootAbs)
		}
		return nil, fmt.Errorf("无法访问根目录: %v", err)
	}
	if !rootInfo.IsDir() {
		return nil, fmt.Errorf("根路径不是目录: %s", rootAbs)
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
		return nil, fmt.Errorf("无效的目录路径: %v", err)
	}
	if !isPathWithin(rootAbs, pathAbs) {
		return nil, fmt.Errorf("只能浏览 %s 下的目录", rootAbs)
	}

	realPath, err := filepath.EvalSymlinks(pathAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("目录不存在: %s", pathAbs)
		}
		return nil, fmt.Errorf("无法访问目录: %v", err)
	}
	if !isPathWithin(rootReal, realPath) {
		return nil, fmt.Errorf("只能浏览 %s 下的目录", rootAbs)
	}
	info, err := os.Stat(realPath)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("不是有效目录: %s", pathAbs)
	}

	entries, err := os.ReadDir(realPath)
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
		result.Dirs = append(result.Dirs, DirectoryItem{
			Name:      name,
			Path:      childPath,
			IsGitRepo: isGitRepoDir(childPath),
		})
	}
	return result, nil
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
