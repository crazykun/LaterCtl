package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"later_ctl/app/common"
	"later_ctl/app/model"
	"later_ctl/pkg/utils"
	"regexp"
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

// WebhookHeaders Webhook 请求头
type WebhookHeaders struct {
	GitLabToken     string
	GitHubEvent     string
	GitHubSignature string
}

type pushEvent struct {
	Ref         string
	After       string
	ProjectPath string
	ProjectUrl  string
	Source      string // webhook 来源：github / gitlab，用于生成对应风格的分支链接
}

// WebhookService 处理项目 Webhook：校验、拉取代码并重启服务
type WebhookService struct {
	serviceService *ServiceService
	commandService *CommandService
	logService     *LogService
	notifyService  *NotifyService
	notifyBatcher  *notifyBatcher

	stateMu      sync.Mutex
	serviceLocks map[int64]*sync.Mutex
	lastCommits  map[int64]string
}

func NewWebhookService(db *gorm.DB) *WebhookService {
	commandService := NewCommandService(db)
	notifyService := NewNotifyService()
	return &WebhookService{
		serviceService: NewServiceService(db),
		commandService: commandService,
		logService:     commandService.logService,
		notifyService:  notifyService,
		notifyBatcher:  newNotifyBatcher(notifyService),
		serviceLocks:   make(map[int64]*sync.Mutex),
		lastCommits:    make(map[int64]string),
	}
}

// HandleServiceWebhook 处理项目 Webhook（兼容 GitLab / GitHub push 事件）
func (w *WebhookService) HandleServiceWebhook(ctx context.Context, serviceID int64, pathToken string, headers WebhookHeaders, body []byte) (*model.WebhookResult, error) {
	service, err := w.serviceService.GetServiceById(ctx, serviceID)
	if err != nil {
		return nil, err
	}

	expectedToken, err := validateServiceWebhookToken(service, pathToken)
	if err != nil {
		return nil, err
	}

	event, ignoredReason, err := parseWebhookEvent(headers, body, expectedToken)
	if err != nil {
		return nil, err
	}

	result := &model.WebhookResult{
		ServiceId:   service.Id,
		ServiceName: service.Name,
	}
	if ignoredReason != "" {
		result.Ignored = true
		result.Reason = ignoredReason
		if event != nil {
			result.Ref = event.Ref
			result.CommitSha = event.After
			result.Branch = branchFromRef(event.Ref)
			result.ProjectPath = event.ProjectPath
			result.ProjectUrl = event.ProjectUrl
		}
		return result, nil
	}

	return w.processPushEvent(ctx, service, event)
}

func validateServiceWebhookToken(service *model.ServiceModel, pathToken string) (string, error) {
	expectedToken := strings.TrimSpace(service.WebhookToken)
	if expectedToken == "" {
		return "", common.NewBusinessError(common.ErrCodePermissionDenied, "服务尚未生成Webhook令牌")
	}
	if subtle.ConstantTimeCompare([]byte(pathToken), []byte(expectedToken)) != 1 {
		return "", common.NewBusinessError(common.ErrCodePermissionDenied, "无效的Webhook Token")
	}
	return expectedToken, nil
}

// TestServiceWebhook 模拟一次 GitLab push 事件触发完整 Webhook 流程
func (w *WebhookService) TestServiceWebhook(ctx context.Context, serviceID int64, pathToken string) (*model.WebhookResult, error) {
	service, err := w.serviceService.GetServiceById(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	if _, err := validateServiceWebhookToken(service, pathToken); err != nil {
		return nil, err
	}
	if err := utils.IsValidDirectory(service.Dir); err != nil {
		return nil, common.WrapError(common.ErrCodeInvalidParam, "服务工作目录无效", err)
	}

	branch := strings.TrimSpace(service.WebhookBranch)
	if branch == "" {
		branch, err = w.currentBranch(ctx, service.Dir)
		if err != nil {
			return nil, common.WrapError(common.ErrCodeCommandFailed, "获取当前Git分支失败", err)
		}
	}

	headOutput, err := w.runGit(ctx, service.Dir, defaultBranchTimeout, "rev-parse", "HEAD")
	if err != nil {
		return nil, common.WrapError(common.ErrCodeCommandFailed, "获取当前提交失败", err)
	}
	headSha := strings.TrimSpace(headOutput)

	event := &pushEvent{
		Ref:   "refs/heads/" + branch,
		After: headSha,
	}
	return w.processPushEventWithOptions(ctx, service, event, true)
}

func parseWebhookEvent(headers WebhookHeaders, body []byte, serviceToken string) (*pushEvent, string, error) {
	if headers.GitHubEvent != "" || headers.GitHubSignature != "" {
		if headers.GitHubEvent == "ping" {
			return nil, "GitHub ping 事件", nil
		}
		if headers.GitHubSignature != "" {
			if err := verifyGitHubSignature(body, headers.GitHubSignature, serviceToken); err != nil {
				return nil, "", common.WrapError(common.ErrCodePermissionDenied, "GitHub Webhook 签名校验失败", err)
			}
		}
		if headers.GitHubEvent != "" && headers.GitHubEvent != "push" {
			return nil, fmt.Sprintf("忽略非push事件: %s", headers.GitHubEvent), nil
		}

		var payload model.GitHubWebhookPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, "", common.WrapError(common.ErrCodeInvalidParam, "解析GitHub Webhook数据失败", err)
		}
		after := payload.After
		if after == "" && payload.HeadCommit != nil {
			after = payload.HeadCommit.Id
		}
		return &pushEvent{
			Ref:         payload.Ref,
			After:       after,
			ProjectPath: payload.Repository.FullName,
			ProjectUrl:  payload.Repository.HtmlUrl,
			Source:      "github",
		}, "", nil
	}

	var payload model.GitLabWebhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, "", common.WrapError(common.ErrCodeInvalidParam, "解析Webhook数据失败", err)
	}
	if payload.ObjectKind != "" && payload.ObjectKind != "push" {
		return nil, fmt.Sprintf("忽略非push事件: %s", payload.ObjectKind), nil
	}
	return &pushEvent{
		Ref:         payload.Ref,
		After:       payload.After,
		ProjectPath: payload.Project.PathWithNamespace,
		ProjectUrl:  payload.Project.WebUrl,
		Source:      "gitlab",
	}, "", nil
}

func verifyGitHubSignature(body []byte, signature, secret string) error {
	const prefix = "sha256="
	signature = strings.TrimSpace(signature)
	if !strings.HasPrefix(signature, prefix) {
		return fmt.Errorf("不支持的签名格式")
	}
	provided := strings.ToLower(strings.TrimPrefix(signature, prefix))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(provided), []byte(expected)) {
		return fmt.Errorf("签名不匹配")
	}
	return nil
}

func (w *WebhookService) processPushEvent(ctx context.Context, service *model.ServiceModel, event *pushEvent) (*model.WebhookResult, error) {
	return w.processPushEventWithOptions(ctx, service, event, false)
}

func (w *WebhookService) processPushEventWithOptions(ctx context.Context, service *model.ServiceModel, event *pushEvent, skipDedupe bool) (*model.WebhookResult, error) {
	result := &model.WebhookResult{
		ServiceId:   service.Id,
		ServiceName: service.Name,
		Ref:         event.Ref,
		CommitSha:   event.After,
		Branch:      branchFromRef(event.Ref),
		ProjectPath: event.ProjectPath,
		ProjectUrl:  event.ProjectUrl,
	}

	if event.After == gitZeroSHA {
		result.Ignored = true
		result.Reason = "分支被删除，跳过更新"
		return result, nil
	}

	if result.Branch == "" {
		result.Ignored = true
		result.Reason = "非分支推送事件，跳过更新"
		return result, nil
	}

	configuredBranch := strings.TrimSpace(service.WebhookBranch)
	if configuredBranch != "" && result.Branch != configuredBranch {
		result.Ignored = true
		result.Reason = fmt.Sprintf("推送分支 %s 与配置分支 %s 不一致", result.Branch, configuredBranch)
		return result, nil
	}

	unlock := w.lockService(service.Id)
	defer unlock()

	if !skipDedupe && event.After != "" && w.isProcessed(service.Id, event.After) {
		result.Ignored = true
		result.Reason = "该提交已处理，跳过重复推送"
		return result, nil
	}

	if err := utils.IsValidDirectory(service.Dir); err != nil {
		bizErr := common.WrapError(common.ErrCodeInvalidParam, "服务工作目录无效", err)
		w.logService.LogOperation(ctx, service.Id, webhookLogOperation, "failed", "", bizErr.Error(), 0)
		w.notifyUpdate(ctx, result, service, bizErr)
		return result, bizErr
	}

	currentBranch, err := w.currentBranch(ctx, service.Dir)
	if err != nil {
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "获取当前Git分支失败", err)
		w.logService.LogOperation(ctx, service.Id, webhookLogOperation, "failed", "", bizErr.Error(), 0)
		w.notifyUpdate(ctx, result, service, bizErr)
		return result, bizErr
	}
	if currentBranch != result.Branch {
		result.Ignored = true
		result.Reason = fmt.Sprintf("推送分支 %s 与工作目录当前分支 %s 不一致", result.Branch, currentBranch)
		return result, nil
	}

	startTime := time.Now()

	pullOutput, err := w.pullProject(ctx, service.Dir, defaultGitTimeout)
	if err != nil {
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "更新项目失败", err)
		result.Output = strings.TrimSpace(pullOutput)
		w.logService.LogOperation(ctx, service.Id, webhookLogOperation, "failed", pullOutput, bizErr.Error(), time.Since(startTime))
		w.notifyUpdate(ctx, result, service, bizErr)
		return result, bizErr
	}

	if strings.TrimSpace(service.PreRestartCmd) != "" {
		hookOutput, hookErr := w.commandService.runPreRestartScript(ctx, service)
		if trimmed := strings.TrimSpace(hookOutput); trimmed != "" {
			pullOutput = fmt.Sprintf("%s\n重启前置脚本输出:\n%s", strings.TrimSpace(pullOutput), trimmed)
		}
		if hookErr != nil {
			bizErr := common.WrapError(common.ErrCodeCommandFailed, "执行重启前置脚本失败", hookErr)
			result.Output = strings.TrimSpace(pullOutput)
			w.logService.LogOperation(ctx, service.Id, webhookLogOperation, "failed", pullOutput, bizErr.Error(), time.Since(startTime))
			w.notifyUpdate(ctx, result, service, bizErr)
			return result, bizErr
		}
	}

	pullOutput = strings.TrimSpace(pullOutput)
	result.Output = pullOutput
	result.Updated = true
	branchBase := strings.TrimSpace(result.ProjectUrl)
	if branchBase == "" {
		branchBase = RepoWebURL(service.Dir)
	}
	result.ReleaseNotes = w.releaseNotes(ctx, service.Dir, gitBranchWebURL(branchBase, event.Source, result.Branch))
	result.CommitAuthor = w.lastCommitAuthor(ctx, service.Dir)

	hasRestartCommand := strings.TrimSpace(service.CmdStart) != "" || strings.TrimSpace(service.CmdRestart) != ""
	if !service.AutoRestart || !hasRestartCommand {
		result.Action = "update"
		w.markProcessed(service.Id, event.After)
		w.logService.LogOperation(ctx, service.Id, webhookLogOperation, "success", pullOutput, "", time.Since(startTime))
		w.notifyUpdate(ctx, result, service, nil)
		return result, nil
	}

	port := strconv.Itoa(int(service.Port))
	running, _ := utils.IsPortInUse(port)

	var commandOutput string
	if running {
		result.Action = "restart"
		commandOutput, err = w.commandService.RestartService(ctx, service.Id)
	} else {
		result.Action = "start"
		commandOutput, err = w.commandService.StartService(ctx, service.Id)
	}
	result.CommandOutput = strings.TrimSpace(commandOutput)

	if err != nil {
		actionText := "重启"
		if result.Action == "start" {
			actionText = "启动"
		}
		bizErr := common.WrapError(common.ErrCodeCommandFailed, "服务"+actionText+"失败", err)
		w.logService.LogOperation(ctx, service.Id, webhookLogOperation, "failed",
			pullOutput+"\n"+commandOutput, bizErr.Error(), time.Since(startTime))
		w.notifyUpdate(ctx, result, service, bizErr)
		return result, bizErr
	}

	w.markProcessed(service.Id, event.After)
	w.logService.LogOperation(ctx, service.Id, webhookLogOperation, "success",
		pullOutput+"\n"+commandOutput, "", time.Since(startTime))
	w.notifyUpdate(ctx, result, service, nil)

	return result, nil
}

// notifyUpdate 异步推送服务更新通知
func (w *WebhookService) notifyUpdate(ctx context.Context, result *model.WebhookResult, service *model.ServiceModel, err error) {
	if w.notifyService == nil || result == nil {
		return
	}
	if service != nil && !service.NotificationsEnabled() {
		return
	}

	port := int64(0)
	if service != nil {
		port = service.Port
	}
	data := NotifyData{
		ServiceId:     result.ServiceId,
		ServiceName:   result.ServiceName,
		Port:          port,
		Dir:           service.Dir,
		Ref:           result.Ref,
		Branch:        result.Branch,
		CommitSha:     result.CommitSha,
		CommitAuthor:  result.CommitAuthor,
		ProjectPath:   result.ProjectPath,
		ProjectUrl:    result.ProjectUrl,
		ConsoleUrl:    buildServiceConsoleURL(resolveConsoleBaseURL(ctx), result.ServiceId),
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
	serviceURLs := ""
	if service != nil {
		serviceURLs = service.NotifyUrls
	}
	if w.notifyBatcher != nil {
		w.notifyBatcher.Add(data, serviceURLs)
		return
	}
	w.notifyService.NotifyAsyncForService(data, serviceURLs)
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

var mergeBranchPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^merge (?:remote-tracking )?branch ['"]([^'"]+)['"]`),
	regexp.MustCompile(`(?i)^merge pull request #\d+ from [^/\s]+/(.+)$`),
}

func extractMergeBranch(subject string) string {
	subject = strings.TrimSpace(subject)
	for _, pattern := range mergeBranchPatterns {
		matches := pattern.FindStringSubmatch(subject)
		if len(matches) < 2 {
			continue
		}
		branch := strings.TrimSpace(matches[1])
		branch = strings.TrimPrefix(branch, "origin/")
		return branch
	}
	return ""
}

func parseGitSubjects(output string, limit int) []string {
	if limit <= 0 {
		limit = 1
	}
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	messages := make([]string, 0, limit)
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			messages = append(messages, line)
			if len(messages) >= limit {
				break
			}
		}
	}
	return messages
}

// releaseNotes 生成发版说明：普通提交取提交说明，merge 提交提取合入分支及实际变更提交；
// branchURL 非空时合入分支渲染为可点击的分支提交历史链接
func (w *WebhookService) releaseNotes(ctx context.Context, dir, branchURL string) string {
	output, err := w.runGit(ctx, dir, defaultBranchTimeout, "log", "-1", "--pretty=format:%s%x00%P")
	if err != nil {
		return ""
	}
	output = strings.TrimSpace(output)
	if output == "" {
		return ""
	}
	parts := strings.SplitN(output, "\x00", 2)
	subject := strings.TrimSpace(parts[0])
	if subject == "" {
		return ""
	}
	var parents []string
	if len(parts) == 2 {
		parents = strings.Fields(parts[1])
	}
	if len(parents) < 2 {
		return subject
	}

	branch := extractMergeBranch(subject)
	var messages []string
	rangeSpec := parents[0] + ".." + parents[1]
	if logOutput, logErr := w.runGit(ctx, dir, defaultBranchTimeout, "log", "--no-merges", "-n", "2", "--pretty=format:%s", rangeSpec); logErr == nil {
		messages = parseGitSubjects(logOutput, 2)
	}
	if len(messages) == 0 {
		if logOutput, logErr := w.runGit(ctx, dir, defaultBranchTimeout, "log", "-1", "--pretty=format:%s", parents[1]); logErr == nil {
			messages = parseGitSubjects(logOutput, 1)
		}
	}
	if len(messages) == 0 {
		return subject
	}
	change := strings.Join(messages, "；")
	if branch != "" {
		if branchURL != "" {
			return fmt.Sprintf("%s（[%s](%s)）", change, branch, branchURL)
		}
		return fmt.Sprintf("%s（%s）", change, branch)
	}
	return change
}

// lastCommitAuthor 获取最新提交的提交人
func (w *WebhookService) lastCommitAuthor(ctx context.Context, dir string) string {
	output, err := w.runGit(ctx, dir, defaultBranchTimeout, "log", "-1", "--pretty=format:%an")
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
	outStr, err := utils.RunGit(ctx, dir, timeout, args...)
	if err != nil {
		detail := strings.TrimSpace(outStr)
		if detail != "" {
			return outStr, fmt.Errorf("%v: %s", err, truncateString(detail, webhookDiffMaxLength))
		}
		return outStr, err
	}
	return outStr, nil
}
