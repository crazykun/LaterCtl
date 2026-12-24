package service

import (
	"later_ctl/app/config"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// RepoWebURL 从服务项目目录的 git origin 远程地址推导可点击的仓库网页地址
func RepoWebURL(dir string) string {
	remote := readGitOriginURL(dir)
	if remote == "" {
		return ""
	}
	defaultRepo := ""
	if config.GlobalConfig != nil {
		defaultRepo = strings.TrimSpace(config.GlobalConfig.App.DefaultRepo)
	}
	return repoRemoteToWebURL(remote, defaultRepo)
}

// readGitOriginURL 读取项目目录 .git/config 中 [remote "origin"] 的 url
func readGitOriginURL(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	gitDir := filepath.Join(dir, ".git")
	info, err := os.Stat(gitDir)
	if err != nil {
		return ""
	}
	if !info.IsDir() {
		// worktree: .git 文件内容为 "gitdir: <path>"
		data, err := os.ReadFile(gitDir)
		if err != nil {
			return ""
		}
		line := strings.TrimSpace(string(data))
		if !strings.HasPrefix(line, "gitdir:") {
			return ""
		}
		p := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
		if p == "" {
			return ""
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		gitDir = filepath.Clean(p)
	}
	data, err := os.ReadFile(filepath.Join(gitDir, "config"))
	if err != nil {
		return ""
	}
	inOrigin := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			inOrigin = strings.EqualFold(trimmed, `[remote "origin"]`)
			continue
		}
		if !inOrigin {
			continue
		}
		idx := strings.Index(trimmed, "=")
		if idx <= 0 || !strings.EqualFold(strings.TrimSpace(trimmed[:idx]), "url") {
			continue
		}
		return strings.TrimSpace(trimmed[idx+1:])
	}
	return ""
}

// repoRemoteToWebURL 把 git 远程地址转成网页地址：支持 http(s)://、ssh://、git:// 和 scp 风格 user@host:path
func repoRemoteToWebURL(remote, defaultRepo string) string {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return ""
	}

	var host, repoPath string
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Hostname() == "" {
			return ""
		}
		host = u.Hostname()
		repoPath = strings.Trim(u.Path, "/")
		repoPath = strings.TrimSuffix(repoPath, ".git")
		if u.Scheme == "http" || u.Scheme == "https" {
			if repoPath == "" {
				return ""
			}
			webHost := host
			if port := u.Port(); port != "" {
				webHost = host + ":" + port
			}
			return u.Scheme + "://" + webHost + "/" + repoPath
		}
	} else {
		// scp 风格：[user@]host:path
		rest := remote
		if at := strings.LastIndex(rest, "@"); at >= 0 {
			rest = rest[at+1:]
		}
		colon := strings.Index(rest, ":")
		if colon <= 0 {
			return ""
		}
		host = rest[:colon]
		repoPath = strings.Trim(rest[colon+1:], "/")
		repoPath = strings.TrimSuffix(repoPath, ".git")
	}
	if host == "" || repoPath == "" {
		return ""
	}
	return repoWebScheme(host, defaultRepo) + "://" + host + "/" + repoPath
}

// repoWebScheme SSH/git 远程转网页时选协议：与默认仓库同主机时沿用默认仓库协议，否则 https
func repoWebScheme(host, defaultRepo string) string {
	if defaultRepo != "" {
		if u, err := url.Parse(defaultRepo); err == nil && u.Scheme != "" && strings.EqualFold(u.Hostname(), host) {
			return u.Scheme
		}
	}
	return "https"
}

// gitBranchWebURL 根据仓库网页地址与分支名生成分支提交历史页链接；
// 来源为 GitHub 或地址含 github.com 时用 /commits/，其余（含未知来源，如测试按钮模拟的 GitLab 推送）默认按 GitLab 用 /-/commits/。
// 分支名包含空格、方括号、圆括号时无法生成可靠的 markdown 链接，返回空串由调用方退回纯文本
func gitBranchWebURL(base, source, branch string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	branch = strings.TrimSpace(branch)
	if base == "" || branch == "" || !strings.Contains(base, "://") {
		return ""
	}
	if strings.ContainsAny(branch, " \t\r\n[]()") {
		return ""
	}
	if source == "github" || strings.Contains(strings.ToLower(base), "github.com") {
		return base + "/commits/" + branch
	}
	return base + "/-/commits/" + branch
}
