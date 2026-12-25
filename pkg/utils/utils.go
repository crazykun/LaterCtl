package utils

import (
	"context"
	"errors"
	"fmt"
	"later_ctl/app/config"
	"net"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	portListCache     map[string]map[string]interface{}
	portListCacheTime time.Time
	portListMutex     sync.RWMutex
	cacheDuration     = 1 * time.Second // 进一步优化缓存时间为1秒

	// 连接池优化
	tcpDialer = &net.Dialer{
		Timeout:   50 * time.Millisecond, // 减少超时时间
		KeepAlive: 30 * time.Second,
	}
)

// 命令安全验证正则
var (
	dangerousPatterns = []*regexp.Regexp{
		regexp.MustCompile(`[;&|><$\\]`),          // 危险字符
		regexp.MustCompile(`\b(rm|del|format)\b`), // 危险命令
		regexp.MustCompile(`\.\./`),               // 路径遍历
	}
)

func IntToString(i int) string {
	return strconv.Itoa(i)
}

// IsPortInUse 检查指定端口是否有进程监听。
// 服务 accept 队列已满或暂时不响应时 TCP 连接会超时，不能据此判定端口已释放。
func IsPortInUse(port string) (bool, error) {
	if err := validatePortString(port); err != nil {
		return false, err
	}

	// 正常服务优先走快速连接，连接失败时再用系统监听表复核
	conn, err := tcpDialer.Dial("tcp", "127.0.0.1:"+port)
	if err == nil {
		conn.Close()
		return true, nil
	}
	return isPortListening(port)
}

var systemPortListening = isPortListeningFromSystem

func isPortListening(port string) (bool, error) {
	listening, err := systemPortListening(port)
	if err == nil {
		return listening, nil
	}

	// 系统监听表不可用时保留原有连接探测兜底
	for _, addr := range []string{"0.0.0.0:" + port, "[::]:" + port} {
		conn, dialErr := tcpDialer.Dial("tcp", addr)
		if dialErr == nil {
			conn.Close()
			return true, nil
		}
	}
	return false, err
}

func isPortListeningFromSystem(port string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ss", "-H", "-ltn", "sport = :"+port).Output()
	if err == nil {
		return strings.TrimSpace(string(out)) != "", nil
	}

	// 没有 ss 时兼容 netstat，只检查 LISTEN，不使用可能过期的 PID 缓存
	out, netstatErr := exec.CommandContext(ctx, "netstat", "-nptl").Output()
	if netstatErr != nil {
		return false, fmt.Errorf("检查监听端口失败: ss: %v; netstat: %v", err, netstatErr)
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[5] != "LISTEN" {
			continue
		}
		address := fields[3]
		if idx := strings.LastIndex(address, ":"); idx >= 0 && address[idx+1:] == port {
			return true, nil
		}
	}
	return false, nil
}

// GetPortList 获取正在监听的端口列表 - 带缓存优化
func GetPortList() (map[string]map[string]interface{}, error) {
	portListMutex.RLock()
	if portListCache != nil && time.Since(portListCacheTime) < cacheDuration {
		defer portListMutex.RUnlock()
		return portListCache, nil
	}
	portListMutex.RUnlock()

	portListMutex.Lock()
	defer portListMutex.Unlock()

	// 双重检查
	if portListCache != nil && time.Since(portListCacheTime) < cacheDuration {
		return portListCache, nil
	}

	portList, err := getPortListFromSystem()
	if err != nil {
		return nil, err
	}

	portListCache = portList
	portListCacheTime = time.Now()
	return portList, nil
}

// getPortListFromSystem 从系统获取端口列表
func getPortListFromSystem() (map[string]map[string]interface{}, error) {
	portList := make(map[string]map[string]interface{})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "netstat", "-nptl")
	out, err := cmd.Output()
	if err != nil {
		return portList, fmt.Errorf("执行netstat命令失败: %v", err)
	}

	lines := strings.Split(string(out), "\n")
	if len(lines) < 3 {
		return portList, nil
	}

	cpid := os.Getpid()
	for _, line := range lines[2:] {
		if !strings.Contains(line, "LISTEN") {
			continue
		}

		parts := strings.Fields(line)
		if len(parts) < 7 {
			continue
		}

		address := parts[3]
		portParts := strings.Split(address, ":")
		port := portParts[len(portParts)-1]
		if port == "" {
			continue
		}

		var pid, processName string
		process := strings.SplitN(parts[6], "/", 2)
		if len(process) == 2 {
			if IntToString(cpid) == process[0] && port != config.GlobalConfig.Server.Port {
				pid = "0"
				processName = "starting..."
			} else {
				pid = process[0]
				processName = process[1]
			}
		}

		portList[port] = map[string]interface{}{
			"pid":     pid,
			"process": processName,
		}
	}

	return portList, nil
}

func Kill(port string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return killWithContext(ctx, port)
}

func killWithContext(ctx context.Context, port string) (string, error) {
	if err := validatePortString(port); err != nil {
		return "", err
	}

	pids, err := listeningPortPIDs(ctx, port)
	if err != nil {
		return "", err
	}

	// EasySwoole 等多进程服务会由多个 worker 共享监听 socket，必须全部终止
	termOutput, _ := signalPIDs(pids, syscall.SIGTERM)
	select {
	case <-time.After(2 * time.Second):
	case <-ctx.Done():
		return termOutput, fmt.Errorf("等待进程退出超时: %v", ctx.Err())
	}
	if inUse, _ := IsPortInUse(port); !inUse {
		clearPortListCache()
		return termOutput, nil
	}

	// TERM 后仍占用端口时，重新获取存活 PID，避免再次向已退出的旧 PID 发信号
	remainingPIDs, lookupErr := listeningPortPIDs(ctx, port)
	if lookupErr != nil {
		// 进程刚退出、监听 socket 尚在关闭时可能暂时查不到 PID，等待端口最终状态
		if waitErr := waitForPortFreeContext(ctx, port, 3*time.Second); waitErr == nil {
			clearPortListCache()
			return termOutput, nil
		}
		return termOutput, fmt.Errorf("获取强制终止进程失败: %v", lookupErr)
	}
	killOutput, killErr := signalPIDs(remainingPIDs, syscall.SIGKILL)
	output := strings.TrimSpace(termOutput + "\n" + killOutput)
	if killErr != nil {
		return output, fmt.Errorf("强制终止进程失败: %v", killErr)
	}
	if err := waitForPortFreeContext(ctx, port, 3*time.Second); err != nil {
		return output, fmt.Errorf("终止进程后端口仍被占用: %v", err)
	}
	clearPortListCache()
	return output, nil
}

var listeningPortPIDs = findListeningPortPIDs

// findListeningPortPIDs 获取共享监听端口的全部进程；netstat 只显示一个 PID，优先使用 ss
func findListeningPortPIDs(ctx context.Context, port string) ([]int, error) {
	if err := validatePortString(port); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ss", "-H", "-ltnp", "sport = :"+port).CombinedOutput()
	if err == nil {
		pids := parseSSPortPIDs(string(out))
		if len(pids) > 0 {
			return validateKillPIDs(pids)
		}
	}

	// 没有 ss 或未返回进程信息时兼容原有 netstat 路径
	clearPortListCache()
	portList, listErr := GetPortList()
	if listErr != nil {
		if err != nil {
			return nil, fmt.Errorf("获取端口进程失败: ss: %v; netstat: %v", err, listErr)
		}
		return nil, fmt.Errorf("获取端口列表失败: %v", listErr)
	}
	info, ok := portList[port]
	if !ok {
		return nil, errors.New("端口未被占用")
	}
	pidStr, _ := info["pid"].(string)
	pid, parseErr := strconv.Atoi(pidStr)
	if parseErr != nil || pid <= 0 {
		return nil, errors.New("无法获取进程ID")
	}
	return validateKillPIDs([]int{pid})
}

var ssPIDPattern = regexp.MustCompile(`\bpid=(\d+)\b`)

func parseSSPortPIDs(output string) []int {
	seen := make(map[int]struct{})
	pids := make([]int, 0, 4)
	for _, match := range ssPIDPattern.FindAllStringSubmatch(output, -1) {
		pid, err := strconv.Atoi(match[1])
		if err != nil || pid <= 0 {
			continue
		}
		if _, ok := seen[pid]; ok {
			continue
		}
		seen[pid] = struct{}{}
		pids = append(pids, pid)
	}
	return pids
}

func validateKillPIDs(pids []int) ([]int, error) {
	if len(pids) == 0 {
		return nil, errors.New("无法获取进程ID")
	}
	for _, pid := range pids {
		if pid == 1 || pid == os.Getpid() {
			return nil, errors.New("不能终止系统关键进程")
		}
	}
	return pids, nil
}

func signalPIDs(pids []int, signal syscall.Signal) (string, error) {
	var outputs []string
	var errs []string
	for _, pid := range pids {
		if err := syscall.Kill(pid, signal); err != nil && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, fmt.Sprintf("PID %d: %v", pid, err))
			continue
		}
		outputs = append(outputs, fmt.Sprintf("已向 PID %d 发送 %s", pid, signal))
	}
	if len(errs) > 0 {
		return strings.Join(outputs, "\n"), errors.New(strings.Join(errs, "；"))
	}
	return strings.Join(outputs, "\n"), nil
}

// WaitForPortFree 等待端口释放
func WaitForPortFree(port string, timeout time.Duration) error {
	return waitForPortFreeContext(context.Background(), port, timeout)
}

func waitForPortFreeContext(ctx context.Context, port string, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		inUse, _ := IsPortInUse(port)
		if !inUse {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("等待端口释放被取消: %v", ctx.Err())
		case <-timer.C:
			return errors.New("等待端口释放超时")
		case <-ticker.C:
		}
	}
}

// ValidatePort 验证端口号是否有效
func ValidatePort(port int64) error {
	if port <= 0 || port > 65535 {
		return errors.New("端口号必须在1-65535之间")
	}
	if port < 1024 {
		return errors.New("建议使用1024以上的端口号")
	}
	return nil
}

// GetProcessByPort 根据端口获取进程信息
func GetProcessByPort(port string) (map[string]interface{}, error) {
	portList, err := GetPortList()
	if err != nil {
		return nil, err
	}

	if info, ok := portList[port]; ok {
		return info, nil
	}

	return nil, errors.New("端口未被占用")
}

// validatePortString 验证端口字符串
func validatePortString(port string) error {
	if port == "" {
		return errors.New("端口号不能为空")
	}

	portNum, err := strconv.Atoi(port)
	if err != nil {
		return errors.New("端口号必须为数字")
	}

	return ValidatePort(int64(portNum))
}

// clearPortListCache 清除端口列表缓存
func clearPortListCache() {
	portListMutex.Lock()
	defer portListMutex.Unlock()
	portListCache = nil
}

// ValidateCommand 验证命令安全性 - 增强版本
func ValidateCommand(command string) error {
	if command == "" {
		return errors.New("命令不能为空")
	}

	// 长度限制
	if len(command) > 1000 {
		return errors.New("命令长度不能超过1000字符")
	}

	// 检查危险模式
	for _, pattern := range dangerousPatterns {
		if pattern.MatchString(command) {
			return fmt.Errorf("命令包含危险字符或操作")
		}
	}

	// 检查绝对路径和相对路径安全性
	if strings.Contains(command, "../") || strings.Contains(command, "..\\") {
		return errors.New("命令不能包含路径遍历字符")
	}

	// 检查是否包含敏感文件路径
	sensitivePaths := []string{"/etc/passwd", "/etc/shadow", "/proc/", "/sys/"}
	for _, path := range sensitivePaths {
		if strings.Contains(command, path) {
			return errors.New("命令不能访问敏感系统路径")
		}
	}

	return nil
}

// SanitizeCommand 清理命令字符串
func SanitizeCommand(command string) string {
	// 移除多余空格
	command = strings.TrimSpace(command)
	command = regexp.MustCompile(`\s+`).ReplaceAllString(command, " ")
	return command
}

// IsValidDirectory 验证目录是否存在且可访问
func IsValidDirectory(dir string) error {
	if dir == "" {
		return errors.New("目录路径不能为空")
	}

	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("目录不存在: %s", dir)
		}
		return fmt.Errorf("无法访问目录: %v", err)
	}

	if !info.IsDir() {
		return fmt.Errorf("路径不是目录: %s", dir)
	}

	return nil
}

// GetSystemStats 获取系统统计信息
func GetSystemStats() map[string]interface{} {
	stats := make(map[string]interface{})

	// 获取负载信息
	if loadavg, err := os.ReadFile("/proc/loadavg"); err == nil {
		parts := strings.Fields(string(loadavg))
		if len(parts) >= 3 {
			stats["load_1m"] = parts[0]
			stats["load_5m"] = parts[1]
			stats["load_15m"] = parts[2]
		}
	}

	// 获取内存信息
	if meminfo, err := os.ReadFile("/proc/meminfo"); err == nil {
		lines := strings.Split(string(meminfo), "\n")
		for _, line := range lines {
			if strings.HasPrefix(line, "MemTotal:") {
				parts := strings.Fields(line)
				if len(parts) >= 2 {
					stats["memory_total"] = parts[1] + " kB"
				}
			} else if strings.HasPrefix(line, "MemAvailable:") {
				parts := strings.Fields(line)
				if len(parts) >= 2 {
					stats["memory_available"] = parts[1] + " kB"
				}
			}
		}
	}

	// 获取CPU使用率
	if cpustat, err := os.ReadFile("/proc/stat"); err == nil {
		lines := strings.Split(string(cpustat), "\n")
		if len(lines) > 0 && strings.HasPrefix(lines[0], "cpu ") {
			stats["cpu_info"] = strings.Fields(lines[0])[1:5] // user, nice, system, idle
		}
	}

	// 获取磁盘使用情况
	if diskUsage := getDiskUsage("/"); diskUsage != nil {
		stats["disk_usage"] = diskUsage
	}

	stats["timestamp"] = time.Now().Unix()
	return stats
}

// getDiskUsage 获取磁盘使用情况
func getDiskUsage(path string) map[string]interface{} {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "df", "-h", path)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	lines := strings.Split(string(out), "\n")
	if len(lines) < 2 {
		return nil
	}

	fields := strings.Fields(lines[1])
	if len(fields) >= 5 {
		return map[string]interface{}{
			"total": fields[1],
			"used":  fields[2],
			"avail": fields[3],
			"use%":  fields[4],
		}
	}

	return nil
}

// BatchPortCheck 批量检查端口状态
func BatchPortCheck(ports []string) map[string]bool {
	result := make(map[string]bool)
	var wg sync.WaitGroup
	var mu sync.Mutex

	for _, port := range ports {
		wg.Add(1)
		go func(p string) {
			defer wg.Done()
			inUse, _ := IsPortInUse(p)
			mu.Lock()
			result[p] = inUse
			mu.Unlock()
		}(port)
	}

	wg.Wait()
	return result
}

// GetNetworkConnections 获取网络连接信息
func GetNetworkConnections() (map[string]int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ss", "-tuln")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("获取网络连接失败: %v", err)
	}

	connections := make(map[string]int)
	lines := strings.Split(string(out), "\n")

	for _, line := range lines[1:] { // 跳过标题行
		if strings.TrimSpace(line) == "" {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) >= 2 {
			protocol := fields[0]
			connections[protocol]++
		}
	}

	return connections, nil
}

// RunGit 在指定目录执行 git 命令，禁止交互式凭据提示
func RunGit(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}

	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	gitArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(cmdCtx, "git", gitArgs...)

	env := make([]string, 0, len(os.Environ())+2)
	hasHome := false
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "GIT_TERMINAL_PROMPT=") {
			continue
		}
		if strings.HasPrefix(item, "HOME=") && strings.TrimPrefix(item, "HOME=") != "" {
			hasHome = true
		}
		env = append(env, item)
	}
	// systemd 等无登录环境可能缺少 HOME，导致 git 读不到 ~/.gitconfig / ~/.git-credentials
	if !hasHome {
		if home := fallbackHomeDir(); home != "" {
			env = append(env, "HOME="+home)
		}
	}
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0")

	output, err := cmd.CombinedOutput()
	outStr := string(output)
	if err != nil {
		if cmdCtx.Err() == context.DeadlineExceeded {
			return outStr, fmt.Errorf("git命令执行超时(%s)", timeout)
		}
		return outStr, err
	}
	return outStr, nil
}

// fallbackHomeDir 在 HOME 缺失时推断用户主目录（优先当前用户 passwd 项）
func fallbackHomeDir() string {
	if u, err := user.Current(); err == nil && u != nil && u.HomeDir != "" {
		return u.HomeDir
	}
	if home := os.Getenv("USERPROFILE"); home != "" {
		return home
	}
	return ""
}
