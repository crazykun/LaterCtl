package service

import (
	"fmt"
	"later_ctl/app/config"
	"os"
	"runtime"
	"strings"
	"time"
)

// processStartedAt 记录 LaterCtl 进程启动时间（包初始化时）
var processStartedAt = time.Now()

// SystemInfo 服务器与运行环境基本信息
type SystemInfo struct {
	Hostname      string `json:"hostname"`
	OS            string `json:"os"`
	Kernel        string `json:"kernel"`
	Arch          string `json:"arch"`
	NumCPU        int    `json:"num_cpu"`
	GoVersion     string `json:"go_version"`
	AppName       string `json:"app_name"`
	AppVersion    string `json:"app_version"`
	StartedAt     string `json:"started_at"`
	Uptime        string `json:"uptime"`
	UptimeSeconds int64  `json:"uptime_seconds"`
}

// GetSystemInfo 获取服务器基本信息与 LaterCtl 运行时长
func GetSystemInfo() SystemInfo {
	uptime := time.Since(processStartedAt)
	if uptime < 0 {
		uptime = 0
	}
	info := SystemInfo{
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		NumCPU:        runtime.NumCPU(),
		GoVersion:     runtime.Version(),
		StartedAt:     processStartedAt.Format("2006-01-02 15:04:05"),
		Uptime:        formatUptime(uptime),
		UptimeSeconds: int64(uptime.Seconds()),
	}
	if hostname, err := os.Hostname(); err == nil {
		info.Hostname = hostname
	}
	if osName := readOSPrettyName(); osName != "" {
		info.OS = osName
	}
	if kernel, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		info.Kernel = strings.TrimSpace(string(kernel))
	}
	if config.GlobalConfig != nil {
		info.AppName = strings.TrimSpace(config.GlobalConfig.App.Name)
		info.AppVersion = strings.TrimSpace(config.GlobalConfig.App.Version)
	}
	return info
}

// readOSPrettyName 读取 /etc/os-release 的 PRETTY_NAME
func readOSPrettyName() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			v := strings.TrimPrefix(line, "PRETTY_NAME=")
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

// formatUptime 把运行时长格式化为「X天X小时X分」
func formatUptime(d time.Duration) string {
	total := int64(d / time.Second)
	days := total / 86400
	hours := (total % 86400) / 3600
	mins := (total % 3600) / 60
	secs := total % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%d天%d小时%d分", days, hours, mins)
	case hours > 0:
		return fmt.Sprintf("%d小时%d分", hours, mins)
	case mins > 0:
		return fmt.Sprintf("%d分%d秒", mins, secs)
	default:
		return fmt.Sprintf("%d秒", secs)
	}
}
