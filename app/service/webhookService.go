package service

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"go_service/app/common"
	"go_service/app/config"
	"go_service/app/model"
	"go_service/pkg/utils"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

const (
	gitZeroSHA           = "0000000000000000000000000000000000000000"
	webhookLogOperation  = "webhook_update"
	defaultGitTimeout    = 60 * time.Second
	defaultBranchTimeout = 10 * time.Second
	webhookDiffMaxLength = 2000
)

// WebhookService 处理 GitLab Webhook：校验、拉取代码并重启服务
type WebhookService struct {
	serviceService *ServiceService
	commandService *CommandService
	logService     *LogService
	notifyService  *NotifyService

	stateMu      sync.Mutex
	serviceLocks map[int64]*sync.Mutex
	lastCommits  map[int64]string
}

func NewWebhookService(db *gorm.DB) *WebhookService {
	commandService := NewCommandService(db)
	return &WebhookService{
		serviceService: NewServiceService(db),
		commandService: commandService,
		logService:     commandService.logService,
		notifyService:  NewNotifyService(),
		serviceLocks:   make(map[int64]*sync.Mutex),
		lastCommits:    make(map[int64]string),
	}
}

// HandleGitLabPush 处理 GitLab push 事件
func (w *WebhookService) HandleGitLabPush(ctx context.Context, serviceID int64, token string, body []byte) (*model.WebhookResult, error) {
	cfg := config.GlobalConfig.Webhook
	if err := validateWebhookRequest(&cfg, token); err != nil {
		return nil, err
	}

	var payload model.GitLabWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, common.WrapError(common.ErrCodeInvalidParam, "解析GitLab Webhook数据失败", err)
	}

	service, err := w.serviceService.GetServiceById(ctx, serviceID)
	if err != nil {
		return nil, err
	}

	result := &model.WebhookResult{
		ServiceId:   serviceID,
		ServiceName: service.Name,
		Ref:         payload.Ref,
		CommitSha:   payload.After,
		Branch:      branchFromRef(payload.Ref),
		ProjectPath: payload.Project.PathWithNamespace,
		ProjectUrl:  payload.Project.WebUrl,
	}

	if payload.ObjectKind != "" && payload.ObjectKind != "push" {
		result.Ignored = true
		result.Reason = fmt.Sprintf("忽略非push事件: %s", payload.ObjectKind)
		return result, nil
	}

	if payload.After == gitZeroSHA {
		result.Ignored = true
		result.Reason = "分支被删除，跳过更新"
		return result, nil
	}

	if result.Branch == "" {
		result.Ignored = true
		result.Reason = "非分支推送事件，跳过更新"
		return result, nil
	}

	if cfg.Branch != "" && result.Branch != cfg.Branch {
		result.Ignored = true
		result.Reason = fmt.Sprintf("推送分支 %s 与配置分支 %s 不一致", result.Branch, cfg.Branch)
		return result, nil
	}

	unlock := w.lockService(serviceID)
	defer unlock()

	if payload.After != "" && w.isProcessed(serviceID, payload.After) {
		result.Ignored = true
		result.Reason = "该提交已处理，跳过重复推送"
		return result, nil
	}

	if err := utils.IsValidDirectory(service.Dir); err != nil {
		bizErr := common.WrapError(common.ErrCodeInvalidParam, "服务工作目录无效", err)
		w.logService.LogOperation(ctx, serviceID, webhookLogOperation, "failed", "", bizErr.Error(), 0)
		w.notifyUpdate(result, bizErr)
		return result, bizErr
	}

	currentBranch, err := w.currentBranch(ctx, service.Dir)
	if err != nil {
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "获取当前Git分支失败", err)
		w.logService.LogOperation(ctx, serviceID, webhookLogOperation, "failed", "", bizErr.Error(), 0)
		w.notifyUpdate(result, bizErr)
		return result, bizErr
	}
	if currentBranch != result.Branch {
		result.Ignored = true
		result.Reason = fmt.Sprintf("推送分支 %s 与工作目录当前分支 %s 不一致", result.Branch, currentBranch)
		return result, nil
	}

	startTime := time.Now()

	pullOutput, err := w.pullProject(ctx, service.Dir, cfg.Timeout)
	result.Output = strings.TrimSpace(pullOutput)
	if err != nil {
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "更新项目失败", err)
		w.logService.LogOperation(ctx, serviceID, webhookLogOperation, "failed", pullOutput, bizErr.Error(), time.Since(startTime))
		w.notifyUpdate(result, bizErr)
		return result, bizErr
	}
	result.Updated = true
	result.ReleaseNotes = w.lastCommitMessage(ctx, service.Dir)

	port := strconv.Itoa(int(service.Port))
	running, _ := utils.IsPortInUse(port)

	var commandOutput string
	if running {
		result.Action = "restart"
		commandOutput, err = w.commandService.RestartService(ctx, serviceID)
	} else {
		result.Action = "start"
		commandOutput, err = w.commandService.StartService(ctx, serviceID)
	}
	result.CommandOutput = strings.TrimSpace(commandOutput)

	if err != nil {
		actionText := "重启"
		if result.Action == "start" {
			actionText = "启动"
		}
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "服务"+actionText+"失败", err)
		w.logService.LogOperation(ctx, serviceID, webhookLogOperation, "failed",
			pullOutput+"\n"+commandOutput, bizErr.Error(), time.Since(startTime))
		w.notifyUpdate(result, bizErr)
		return result, bizErr
	}

	w.markProcessed(serviceID, payload.After)
	w.logService.LogOperation(ctx, serviceID, webhookLogOperation, "success",
		pullOutput+"\n"+commandOutput, "", time.Since(startTime))
	w.notifyUpdate(result, nil)

	return result, nil
}

// notifyUpdate 异步推送服务更新通知
func (w *WebhookService) notifyUpdate(result *model.WebhookResult, err error) {
	if w.notifyService == nil || result == nil {
		return
	}

	data := NotifyData{
		ServiceId:     result.ServiceId,
		ServiceName:   result.ServiceName,
		Ref:           result.Ref,
		Branch:        result.Branch,
		CommitSha:     result.CommitSha,
		ProjectPath:   result.ProjectPath,
		ProjectUrl:    result.ProjectUrl,
		ReleaseNotes:  result.ReleaseNotes,
		Action:        result.Action,
		Updated:       result.Updated,
		Output:        result.Output,
		CommandOutput: result.CommandOutput,
	}
	if data.Action == "" {
		data.Action = "update"
	}
	if err != nil {
		data.Status = "failed"
		data.Error = err.Error()
	} else {
		data.Status = "success"
	}
	w.notifyService.NotifyAsync(data)
}

// validateWebhookRequest 校验Webhook是否启用及Token是否有效
func validateWebhookRequest(cfg *config.WebhookConfig, token string) error {
	if !cfg.Enabled {
		return common.NewBusinessError(common.ErrCodePermissionDenied, "Webhook功能未启用")
	}
	if cfg.SecretToken == "" {
		return common.NewBusinessError(common.ErrCodePermissionDenied, "Webhook密钥未配置")
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(cfg.SecretToken)) != 1 {
		return common.NewBusinessError(common.ErrCodePermissionDenied, "无效的Webhook Token")
	}
	return nil
}

// branchFromRef 从 refs/heads/xxx 中提取分支名
func branchFromRef(ref string) string {
	const prefix = "refs/heads/"
	if !strings.HasPrefix(ref, prefix) {
		return ""
	}
	branch := strings.TrimPrefix(ref, prefix)
	if branch == "" {
		return ""
	}
	return branch
}

// lockService 获取指定服务的互斥锁，避免同一服务的并发Webhook相互干扰
func (w *WebhookService) lockService(serviceID int64) func() {
	w.stateMu.Lock()
	mu, ok := w.serviceLocks[serviceID]
	if !ok {
		mu = &sync.Mutex{}
		w.serviceLocks[serviceID] = mu
	}
	w.stateMu.Unlock()

	mu.Lock()
	return mu.Unlock
}

func (w *WebhookService) isProcessed(serviceID int64, sha string) bool {
	w.stateMu.Lock()
	defer w.stateMu.Unlock()
	return w.lastCommits[serviceID] == sha
}

func (w *WebhookService) markProcessed(serviceID int64, sha string) {
	if sha == "" {
		return
	}
	w.stateMu.Lock()
	w.lastCommits[serviceID] = sha
	w.stateMu.Unlock()
}

// currentBranch 获取服务工作目录当前检出的分支
func (w *WebhookService) currentBranch(ctx context.Context, dir string) (string, error) {
	output, err := w.runGit(ctx, dir, defaultBranchTimeout, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	branch := strings.TrimSpace(output)
	if branch == "" || branch == "HEAD" {
		return "", fmt.Errorf("工作目录处于detached HEAD状态，无法确定当前分支")
	}
	return branch, nil
}

// lastCommitMessage 获取最新提交的说明，用于发版说明
func (w *WebhookService) lastCommitMessage(ctx context.Context, dir string) string {
	output, err := w.runGit(ctx, dir, defaultBranchTimeout, "log", "-1", "--pretty=format:%s")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(output)
}

// pullProject 在服务目录执行 git pull --ff-only
func (w *WebhookService) pullProject(ctx context.Context, dir string, timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = defaultGitTimeout
	}
	return w.runGit(ctx, dir, timeout, "pull", "--ff-only")
}

// runGit 在指定目录执行git命令
func (w *WebhookService) runGit(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	if timeout <= 0 {
		timeout = defaultGitTimeout
	}

	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	gitArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(cmdCtx, "git", gitArgs...)

	// 禁止交互式凭据提示，避免命令挂起
	env := make([]string, 0, len(os.Environ())+1)
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "GIT_TERMINAL_PROMPT=") {
			continue
		}
		env = append(env, item)
	}
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0")

	output, err := cmd.CombinedOutput()
	outStr := string(output)
	if err != nil {
		if cmdCtx.Err() == context.DeadlineExceeded {
			return outStr, fmt.Errorf("git命令执行超时(%s)", timeout)
		}
		detail := strings.TrimSpace(outStr)
		if detail != "" {
			return outStr, fmt.Errorf("%v: %s", err, truncateString(detail, webhookDiffMaxLength))
		}
		return outStr, err
	}

	return outStr, nil
}
