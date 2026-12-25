package service

import (
	"context"
	"fmt"
	"later_ctl/app/common"
	"later_ctl/app/model"
	"later_ctl/pkg/utils"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"gorm.io/gorm"
)

type CommandService struct {
	db             *gorm.DB
	serviceService *ServiceService
	logService     *LogService
	mutex          sync.RWMutex
	commandTimeout time.Duration
}

func NewCommandService(db *gorm.DB) *CommandService {
	return &CommandService{
		db:             db,
		serviceService: NewServiceService(db),
		logService:     NewLogService(db),
		commandTimeout: 5 * time.Second, // 默认5秒超时
	}
}

// SetCommandTimeout 设置命令执行超时时间
func (c *CommandService) SetCommandTimeout(timeout time.Duration) {
	c.commandTimeout = timeout
}

// StartService 启动服务
func (c *CommandService) StartService(ctx context.Context, serviceId int64) (string, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	startTime := time.Now()

	// 获取服务信息
	service, err := c.serviceService.GetServiceById(ctx, serviceId)
	if err != nil {
		c.logService.LogOperation(ctx, serviceId, "start", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	if service.CmdStart == "" {
		err := common.NewBusinessError(common.ErrCodeInvalidParam, "启动命令未配置")
		c.logService.LogOperation(ctx, serviceId, "start", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	// 检查服务是否已在运行
	port := strconv.Itoa(int(service.Port))
	if isRunning, _ := utils.IsPortInUse(port); isRunning {
		err := common.NewBusinessError(common.ErrCodeServiceRunning, "服务已在运行")
		c.logService.LogOperation(ctx, serviceId, "start", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	// 执行启动命令
	output, err := c.executeCommand(ctx, service.CmdStart, service.Dir)
	if err != nil {
		c.logService.LogOperation(ctx, serviceId, "start", "failed", output, err.Error(), time.Since(startTime))
		return output, common.WrapError(common.ErrCodeCommandFailed, "启动服务失败", err)
	}

	// 等待服务启动完成
	if err := c.waitForServiceStart(port, 3*time.Second); err != nil {
		c.logService.LogOperation(ctx, serviceId, "start", "failed", output, err.Error(), time.Since(startTime))
		return output, common.WrapError(common.ErrCodeCommandFailed, "服务启动超时", err)
	}

	// 记录成功日志
	c.logService.LogOperation(ctx, serviceId, "start", "success", output, "", time.Since(startTime))
	return output, nil
}

// StopService 停止服务
func (c *CommandService) StopService(ctx context.Context, serviceId int64) (string, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	startTime := time.Now()

	// 获取服务信息
	service, err := c.serviceService.GetServiceById(ctx, serviceId)
	if err != nil {
		c.logService.LogOperation(ctx, serviceId, "stop", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	port := strconv.Itoa(int(service.Port))
	if service.IsCommandless() {
		err := common.NewBusinessError(common.ErrCodeInvalidParam, "该项目未配置启动/停止/重启命令，不支持停止服务")
		c.logService.LogOperation(ctx, serviceId, "stop", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}
	if isRunning, _ := utils.IsPortInUse(port); !isRunning {
		err := common.NewBusinessError(common.ErrCodeServiceStopped, "服务未运行")
		c.logService.LogOperation(ctx, serviceId, "stop", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	var output string
	var finalErr error

	// 优先使用停止命令
	if service.CmdStop != "" {
		output, err = c.executeCommand(ctx, service.CmdStop, service.Dir)
		if err != nil {
			// 停止命令失败，尝试强制终止
			killOutput, killErr := utils.Kill(port)
			output = fmt.Sprintf("停止命令失败(%v):\n%s\n强制终止输出:\n%s", err, output, killOutput)
			if killErr != nil {
				finalErr = common.WrapError(common.ErrCodeCommandFailed, "停止及强制终止服务失败", fmt.Errorf("停止命令: %v；强制终止: %v", err, killErr))
				c.logService.LogOperation(ctx, serviceId, "stop", "failed", output, finalErr.Error(), time.Since(startTime))
				return output, finalErr
			}
			output += "\n已按端口强制终止"
		}
	} else {
		// 没有停止命令，直接强制终止
		output, err = utils.Kill(port)
		if err != nil {
			finalErr = common.WrapError(common.ErrCodeCommandFailed, "强制终止服务失败", err)
			c.logService.LogOperation(ctx, serviceId, "stop", "failed", output, finalErr.Error(), time.Since(startTime))
			return output, finalErr
		}
	}

	// 等待服务停止完成
	if err := c.waitForServiceStop(port, 3*time.Second); err != nil {
		// 停止命令可能"假成功"（如 EasySwoole 缺少 pid 文件时打印提示但退出码为 0），
		// 端口仍被占用时按端口兜底强制终止一次
		killOutput, killErr := utils.Kill(port)
		output = fmt.Sprintf("%s\n停止后端口仍被占用，强制终止输出:\n%s", output, killOutput)
		if killErr == nil {
			if retryErr := c.waitForServiceStop(port, 3*time.Second); retryErr == nil {
				c.logService.LogOperation(ctx, serviceId, "stop", "success", output, "", time.Since(startTime))
				return output, nil
			}
		}
		if killErr != nil {
			finalErr = common.WrapError(common.ErrCodeCommandFailed, "服务停止超时且强制终止失败", fmt.Errorf("%v；%v", err, killErr))
		} else {
			finalErr = common.WrapError(common.ErrCodeCommandFailed, "服务停止超时", err)
		}
		c.logService.LogOperation(ctx, serviceId, "stop", "failed", output, finalErr.Error(), time.Since(startTime))
		return output, finalErr
	}

	// 记录成功日志
	c.logService.LogOperation(ctx, serviceId, "stop", "success", output, "", time.Since(startTime))
	return output, nil
}

// RestartService 重启服务
func (c *CommandService) RestartService(ctx context.Context, serviceId int64) (string, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	startTime := time.Now()

	// 获取服务信息
	service, err := c.serviceService.GetServiceById(ctx, serviceId)
	if err != nil {
		c.logService.LogOperation(ctx, serviceId, "restart", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	if service.IsCommandless() {
		err := common.NewBusinessError(common.ErrCodeInvalidParam, "该项目未配置启动/停止/重启命令，不支持重启服务")
		c.logService.LogOperation(ctx, serviceId, "restart", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	port := strconv.Itoa(int(service.Port))
	if isRunning, _ := utils.IsPortInUse(port); !isRunning {
		// 未运行时直接启动
		c.mutex.Unlock()
		startOutput, startErr := c.StartService(ctx, serviceId)
		c.mutex.Lock()
		if startErr != nil {
			c.logService.LogOperation(ctx, serviceId, "restart", "failed", startOutput, startErr.Error(), time.Since(startTime))
			return startOutput, startErr
		}
		output := fmt.Sprintf("服务未运行，直接启动:\n%s", startOutput)
		c.logService.LogOperation(ctx, serviceId, "restart", "success", output, "", time.Since(startTime))
		return output, nil
	}

	var output string
	// 优先使用重启命令
	if service.CmdRestart != "" {
		output, err = c.executeCommand(ctx, service.CmdRestart, service.Dir)
		if err != nil {
			bizErr := common.WrapError(common.ErrCodeCommandFailed, "重启服务失败", err)
			c.logService.LogOperation(ctx, serviceId, "restart", "failed", output, bizErr.Error(), time.Since(startTime))
			return output, bizErr
		}
		c.logService.LogOperation(ctx, serviceId, "restart", "success", output, "", time.Since(startTime))
	} else {
		// 没有重启命令，先停止再启动
		c.mutex.Unlock() // 临时释放锁避免死锁
		stopOutput, err := c.StopService(ctx, serviceId)
		if err != nil {
			c.mutex.Lock()
			c.logService.LogOperation(ctx, serviceId, "restart", "failed", stopOutput, err.Error(), time.Since(startTime))
			return stopOutput, err
		}

		// 等待端口释放
		if err := utils.WaitForPortFree(port, 5*time.Second); err != nil {
			c.mutex.Lock()
			bizErr := common.WrapError(common.ErrCodeCommandFailed, "等待端口释放失败", err)
			c.logService.LogOperation(ctx, serviceId, "restart", "failed", stopOutput, bizErr.Error(), time.Since(startTime))
			return stopOutput, bizErr
		}

		startOutput, err := c.StartService(ctx, serviceId)
		c.mutex.Lock()
		if err != nil {
			output = fmt.Sprintf("停止输出:\n%s\n启动输出:\n%s", stopOutput, startOutput)
			c.logService.LogOperation(ctx, serviceId, "restart", "failed", output, err.Error(), time.Since(startTime))
			return startOutput, err
		}
		output = fmt.Sprintf("停止输出:\n%s\n启动输出:\n%s", stopOutput, startOutput)
		c.logService.LogOperation(ctx, serviceId, "restart", "success", output, "", time.Since(startTime))
	}

	return output, nil
}

// ForceRestartService 强制重启服务
func (c *CommandService) ForceRestartService(ctx context.Context, serviceId int64) (string, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	startTime := time.Now()

	// 获取服务信息
	service, err := c.serviceService.GetServiceById(ctx, serviceId)
	if err != nil {
		c.logService.LogOperation(ctx, serviceId, "force_restart", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	if service.CmdStart == "" {
		err := common.NewBusinessError(common.ErrCodeInvalidParam, "启动命令未配置")
		c.logService.LogOperation(ctx, serviceId, "force_restart", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	port := strconv.Itoa(int(service.Port))
	var stopOutput string

	// 如果服务正在运行，强制终止
	if isRunning, _ := utils.IsPortInUse(port); isRunning {
		stopOutput, err = utils.Kill(port)
		if err != nil {
			bizErr := common.WrapError(common.ErrCodeCommandFailed, "强制终止服务失败", err)
			c.logService.LogOperation(ctx, serviceId, "force_restart", "failed", stopOutput, bizErr.Error(), time.Since(startTime))
			return stopOutput, bizErr
		}

		// 等待端口释放
		if err := utils.WaitForPortFree(port, 5*time.Second); err != nil {
			bizErr := common.WrapError(common.ErrCodeCommandFailed, "等待端口释放失败", err)
			c.logService.LogOperation(ctx, serviceId, "force_restart", "failed", stopOutput, bizErr.Error(), time.Since(startTime))
			return stopOutput, bizErr
		}
	}

	// 启动服务
	startOutput, err := c.executeCommand(ctx, service.CmdStart, service.Dir)
	if err != nil {
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "启动服务失败", err)
		c.logService.LogOperation(ctx, serviceId, "force_restart", "failed", startOutput, bizErr.Error(), time.Since(startTime))
		return startOutput, bizErr
	}

	// 等待服务启动完成
	if err := c.waitForServiceStart(port, 3*time.Second); err != nil {
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "服务启动超时", err)
		c.logService.LogOperation(ctx, serviceId, "force_restart", "failed", startOutput, bizErr.Error(), time.Since(startTime))
		return startOutput, bizErr
	}

	output := startOutput
	if stopOutput != "" {
		output = fmt.Sprintf("强制终止输出:\n%s\n启动输出:\n%s", stopOutput, startOutput)
	}
	c.logService.LogOperation(ctx, serviceId, "force_restart", "success", output, "", time.Since(startTime))
	return output, nil
}

// KillService 强制终止服务
func (c *CommandService) KillService(ctx context.Context, serviceId int64) (string, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	startTime := time.Now()

	// 获取服务信息
	service, err := c.serviceService.GetServiceById(ctx, serviceId)
	if err != nil {
		c.logService.LogOperation(ctx, serviceId, "kill", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	if service.IsCommandless() {
		err := common.NewBusinessError(common.ErrCodeInvalidParam, "该项目未配置启动/停止/重启命令，不支持强杀服务")
		c.logService.LogOperation(ctx, serviceId, "kill", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	port := strconv.Itoa(int(service.Port))
	if isRunning, _ := utils.IsPortInUse(port); !isRunning {
		err := common.NewBusinessError(common.ErrCodeServiceStopped, "服务未运行")
		c.logService.LogOperation(ctx, serviceId, "kill", "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	// 强制终止进程
	output, err := utils.Kill(port)
	if err != nil {
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "强制终止服务失败", err)
		c.logService.LogOperation(ctx, serviceId, "kill", "failed", output, bizErr.Error(), time.Since(startTime))
		return output, bizErr
	}

	c.logService.LogOperation(ctx, serviceId, "kill", "success", output, "", time.Since(startTime))
	return output, nil
}

// UpdateCode 更新项目代码，可根据服务配置在更新后自动重启
func (c *CommandService) UpdateCode(ctx context.Context, serviceId int64) (string, error) {
	return c.updateServiceCode(ctx, serviceId, false)
}

// ForceUpdateCode 强制更新：checkout -f、clean -f、pull，执行前置脚本后重启服务
func (c *CommandService) ForceUpdateCode(ctx context.Context, serviceId int64) (string, error) {
	return c.updateServiceCode(ctx, serviceId, true)
}

func (c *CommandService) updateServiceCode(ctx context.Context, serviceId int64, force bool) (string, error) {
	operation := "update_code"
	if force {
		operation = "force_update"
	}

	c.mutex.Lock()
	startTime := time.Now()

	service, err := c.serviceService.GetServiceById(ctx, serviceId)
	if err != nil {
		c.mutex.Unlock()
		c.logService.LogOperation(ctx, serviceId, operation, "failed", "", err.Error(), time.Since(startTime))
		return "", err
	}

	if err := utils.IsValidDirectory(service.Dir); err != nil {
		bizErr := common.WrapError(common.ErrCodeInvalidParam, "服务工作目录无效", err)
		c.logService.LogOperation(ctx, serviceId, operation, "failed", "", bizErr.Error(), time.Since(startTime))
		c.mutex.Unlock()
		return "", bizErr
	}

	var updateOutput string
	if force {
		updateOutput, err = c.forceUpdateGit(ctx, service.Dir)
	} else {
		updateOutput, err = utils.RunGit(ctx, service.Dir, 60*time.Second, "pull", "--ff-only")
	}
	updateOutput = strings.TrimSpace(updateOutput)
	if err != nil {
		if detail := strings.TrimSpace(updateOutput); detail != "" {
			err = fmt.Errorf("%v: %s", err, detail)
		}
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "更新项目失败", err)
		c.logService.LogOperation(ctx, serviceId, operation, "failed", updateOutput, bizErr.Error(), time.Since(startTime))
		c.mutex.Unlock()
		return updateOutput, bizErr
	}

	// 更新代码后、重启服务前执行项目配置的前置脚本
	hookOutput, hookErr := c.runPreRestartScript(ctx, service)
	hookOutput = strings.TrimSpace(hookOutput)
	if hookOutput != "" {
		updateOutput = fmt.Sprintf("%s\n重启前置脚本输出:\n%s", updateOutput, hookOutput)
	}
	if hookErr != nil {
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "执行重启前置脚本失败", hookErr)
		c.logService.LogOperation(ctx, serviceId, operation, "failed", updateOutput, bizErr.Error(), time.Since(startTime))
		c.mutex.Unlock()
		return updateOutput, bizErr
	}

	hasRestartCommand := strings.TrimSpace(service.CmdStart) != "" || strings.TrimSpace(service.CmdRestart) != ""
	autoRestart := service.AutoRestart
	if force {
		// 强制更新：只要配置了启动 / 重启命令就执行重启或启动
		autoRestart = hasRestartCommand
	} else if !hasRestartCommand {
		// PHP-FPM 等无需进程管理的项目：仅更新代码，不重启
		autoRestart = false
	}
	c.mutex.Unlock()

	output := updateOutput
	if autoRestart {
		port := strconv.Itoa(int(service.Port))
		running, _ := utils.IsPortInUse(port)

		var actionText string
		var restartOutput string
		if running {
			actionText = "重启"
			restartOutput, err = c.RestartService(ctx, serviceId)
		} else {
			actionText = "启动"
			restartOutput, err = c.StartService(ctx, serviceId)
		}

		if err != nil {
			bizErr := common.WrapError(common.ErrCodeCommandFailed, "服务"+actionText+"失败", err)
			combined := strings.TrimSpace(updateOutput + "\n" + restartOutput)
			c.logService.LogOperation(ctx, serviceId, operation, "failed", combined, bizErr.Error(), time.Since(startTime))
			return combined, bizErr
		}
		output = fmt.Sprintf("更新代码输出:\n%s\n%s输出:\n%s", updateOutput, actionText, restartOutput)
	} else {
		output = fmt.Sprintf("更新代码输出:\n%s", updateOutput)
	}

	c.logService.LogOperation(ctx, serviceId, operation, "success", output, "", time.Since(startTime))
	return output, nil
}

// forceUpdateGit 强制清理工作区后拉取代码
func (c *CommandService) forceUpdateGit(ctx context.Context, dir string) (string, error) {
	steps := [][]string{
		{"checkout", "-f"},
		{"clean", "-f"},
		{"pull", "--ff-only"},
	}
	var outputs []string
	for _, args := range steps {
		out, err := utils.RunGit(ctx, dir, 60*time.Second, args...)
		if trimmed := strings.TrimSpace(out); trimmed != "" {
			outputs = append(outputs, fmt.Sprintf("$ git %s\n%s", strings.Join(args, " "), trimmed))
		}
		if err != nil {
			return strings.Join(outputs, "\n"), fmt.Errorf("git %s 失败: %v", strings.Join(args, " "), err)
		}
	}
	return strings.Join(outputs, "\n"), nil
}

// runPreRestartScript 执行更新代码后、重启服务前的前置脚本
func (c *CommandService) runPreRestartScript(ctx context.Context, service *model.ServiceModel) (string, error) {
	command := strings.TrimSpace(service.PreRestartCmd)
	if command == "" {
		return "", nil
	}
	return c.executeCommandWithTimeout(ctx, command, service.Dir, 60*time.Second)
}

// BatchOperation 批量操作服务 - 优化版本
func (c *CommandService) BatchOperation(ctx context.Context, serviceIds []int64, operation string) []map[string]interface{} {
	results := make([]map[string]interface{}, len(serviceIds))

	// 限制并发数量，避免系统过载
	maxConcurrency := 5
	if len(serviceIds) < maxConcurrency {
		maxConcurrency = len(serviceIds)
	}

	semaphore := make(chan struct{}, maxConcurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex

	for i, serviceId := range serviceIds {
		wg.Add(1)
		go func(index int, id int64) {
			defer wg.Done()

			// 获取信号量
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			result := map[string]interface{}{
				"service_id": id,
				"success":    false,
				"message":    "",
				"output":     "",
				"duration":   0,
			}

			startTime := time.Now()
			var output string
			var err error

			// 为每个操作创建带超时的上下文
			opCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()

			switch operation {
			case "start":
				output, err = c.StartService(opCtx, id)
			case "stop":
				output, err = c.StopService(opCtx, id)
			case "restart":
				output, err = c.RestartService(opCtx, id)
			case "kill":
				output, err = c.KillService(opCtx, id)
			case "update":
				output, err = c.UpdateCode(opCtx, id)
			default:
				err = fmt.Errorf("不支持的操作: %s", operation)
			}

			duration := time.Since(startTime)
			result["duration"] = duration.Milliseconds()

			if err != nil {
				if bizErr, ok := err.(*common.BusinessError); ok {
					result["message"] = bizErr.Message
				} else {
					result["message"] = err.Error()
				}
			} else {
				result["success"] = true
				result["message"] = "操作成功"
				result["output"] = output
			}

			mu.Lock()
			results[index] = result
			mu.Unlock()
		}(i, serviceId)
	}

	wg.Wait()
	return results
}

// executeCommand 执行命令 - 安全优化版本
func (c *CommandService) executeCommand(ctx context.Context, command, workDir string) (string, error) {
	timeout := c.commandTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return c.executeCommandWithTimeout(ctx, command, workDir, timeout)
}

// executeCommandWithTimeout 使用指定超时执行命令
func (c *CommandService) executeCommandWithTimeout(ctx context.Context, command, workDir string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if command == "" {
		return "", fmt.Errorf("命令不能为空")
	}

	// 验证命令安全性
	if err := utils.ValidateCommand(command); err != nil {
		return "", fmt.Errorf("命令安全验证失败: %v", err)
	}

	// 验证工作目录
	if workDir != "" {
		if err := utils.IsValidDirectory(workDir); err != nil {
			return "", fmt.Errorf("工作目录验证失败: %v", err)
		}
	}

	// 清理命令
	command = utils.SanitizeCommand(command)

	// 创建带超时的上下文
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd

	// 根据命令类型选择执行方式
	if strings.Contains(command, "&&") || strings.Contains(command, "||") || strings.Contains(command, ";") {
		// 复杂命令，使用bash执行
		cmd = exec.CommandContext(cmdCtx, "bash", "-c", command)
	} else {
		// 简单命令，直接分割参数
		args := strings.Fields(command)
		if len(args) == 0 {
			return "", fmt.Errorf("无效的命令")
		}
		cmd = exec.CommandContext(cmdCtx, args[0], args[1:]...)
	}

	// 设置工作目录
	if workDir != "" {
		cmd.Dir = workDir
	}

	// 设置子进程独立于父进程
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true, // 创建新进程组
	}

	// 设置环境变量限制
	// systemd 等无登录环境可能缺少 HOME，git 凭据/配置依赖 HOME，缺失时补当前用户主目录
	cmdEnv := os.Environ()
	hasHome := false
	for _, item := range cmdEnv {
		if strings.HasPrefix(item, "HOME=") && strings.TrimPrefix(item, "HOME=") != "" {
			hasHome = true
			break
		}
	}
	if !hasHome {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cmdEnv = append(cmdEnv, "HOME="+home)
		}
	}
	cmd.Env = append(cmdEnv,
		"PATH=/usr/local/bin:/usr/bin:/bin", // 限制PATH
		"SHELL=/bin/bash",                   // 固定shell
	)

	// 使用临时文件收集输出，避免守护进程继承 stdout 管道导致 CombinedOutput 永久等待
	outFile, err := os.CreateTemp("", "laterctl-cmd-*")
	if err != nil {
		return "", fmt.Errorf("创建命令输出文件失败: %v", err)
	}
	defer func() {
		outFile.Close()
		os.Remove(outFile.Name())
	}()
	cmd.Stdout = outFile
	cmd.Stderr = outFile

	// 执行命令
	runErr := cmd.Run()
	// 先关闭写端再读取输出
	outFile.Close()
	output, _ := os.ReadFile(outFile.Name())
	outStr := string(output)

	if runErr != nil {
		// 检查是否是超时错误
		if cmdCtx.Err() == context.DeadlineExceeded {
			return outStr, fmt.Errorf("命令执行超时: %v", runErr)
		}
		return outStr, fmt.Errorf("命令执行失败: %v", runErr)
	}

	return outStr, nil
}

// waitForServiceStart 等待服务启动
func (c *CommandService) waitForServiceStart(port string, timeout time.Duration) error {
	start := time.Now()
	for time.Since(start) < timeout {
		if isRunning, _ := utils.IsPortInUse(port); isRunning {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("等待服务启动超时")
}

// waitForServiceStop 等待服务停止
func (c *CommandService) waitForServiceStop(port string, timeout time.Duration) error {
	start := time.Now()
	for time.Since(start) < timeout {
		if isRunning, _ := utils.IsPortInUse(port); !isRunning {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("等待服务停止超时")
}
