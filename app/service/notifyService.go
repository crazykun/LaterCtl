package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"later_ctl/app/config"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"
)

// NotifyChannel 通知渠道类型
type NotifyChannel string

const (
	NotifyChannelFeishu   NotifyChannel = "feishu"
	NotifyChannelDingTalk NotifyChannel = "dingtalk"
	NotifyChannelWeCom    NotifyChannel = "wecom"
)

const defaultNotifyTitleTemplate = `{{if .ServiceName}}{{.ServiceName}} 更新{{else}}服务更新{{end}}{{if eq .Status "failed"}}失败{{else}}成功{{end}}`

const maxBatchTitleServices = 3

const defaultNotifyTemplate = `📦 **项目**：{{if .ProjectUrl}}[{{.ServiceName}}]({{.ProjectUrl}}){{else}}{{.ServiceName}}{{end}}
🔌 **端口**：{{.Port}}
👤 **操作人**：{{if .CommitAuthor}}{{.CommitAuthor}}{{else}}-{{end}}
📄 **变更内容**：{{if .ReleaseNotes}}{{.ReleaseNotes}}{{else}}无{{end}}
📁 **部署目录**：{{if .Dir}}{{.Dir}}{{else}}-{{end}}
{{if eq .Status "failed"}}❌{{else}}✅{{end}} **发布状态**：{{.StatusText}}
🕒 **时间**：{{.Time}}
🔗 **服务管理**：{{if .ConsoleUrl}}[打开控制台]({{.ConsoleUrl}}){{else}}无{{end}}{{if .Error}}
⚠️ **错误信息**：{{.Error}}{{end}}`

// NotifyData 通知模板数据
type NotifyData struct {
	ServiceId     int64
	ServiceName   string
	Port          int64
	Dir           string
	Ref           string
	Branch        string
	CommitSha     string
	CommitShort   string
	CommitAuthor  string
	TaskId        string
	TaskUrl       string
	ProjectPath   string
	ProjectUrl    string
	ConsoleUrl    string
	ReleaseNotes  string
	Action        string
	ActionText    string
	Status        string
	StatusText    string
	Updated       bool
	Error         string
	Output        string
	CommandOutput string
	Time          string
	ServiceCount  int
	SuccessCount  int
	FailedCount   int
	Services      []NotifyData // 同一次推送的聚合通知项目，单项目通知时为空
}

// NotifyService 发送机器人通知
type NotifyService struct {
	client *http.Client
}

type consoleBaseURLContextKey struct{}

// WithConsoleBaseURL 将当前 HTTP 请求的访问地址写入上下文，用于生成通知中的服务管理链接
func WithConsoleBaseURL(ctx context.Context, baseURL string) context.Context {
	baseURL = strings.TrimSpace(baseURL)
	if ctx == nil || baseURL == "" {
		return ctx
	}
	return context.WithValue(ctx, consoleBaseURLContextKey{}, baseURL)
}

func consoleBaseURLFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	baseURL, _ := ctx.Value(consoleBaseURLContextKey{}).(string)
	return strings.TrimSpace(baseURL)
}

// resolveConsoleBaseURL 优先使用通知配置中的服务管理地址，否则使用触发请求的访问地址
func resolveConsoleBaseURL(ctx context.Context) string {
	if config.GlobalConfig != nil {
		if baseURL := strings.TrimSpace(config.GlobalConfig.Notify.ConsoleURL); baseURL != "" {
			return baseURL
		}
	}
	return consoleBaseURLFromContext(ctx)
}

func normalizeConsoleURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("服务管理地址必须是以http://或https://开头的完整地址")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// buildServiceConsoleURL 生成服务管理页面链接，携带 service_id 以便定位到当前服务
func buildServiceConsoleURL(base string, serviceID int64) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/"
	if serviceID > 0 {
		q := u.Query()
		q.Set("service_id", strconv.FormatInt(serviceID, 10))
		u.RawQuery = q.Encode()
	} else {
		u.RawQuery = ""
	}
	u.Fragment = ""
	return u.String()
}

func NewNotifyService() *NotifyService {
	return &NotifyService{
		client: &http.Client{},
	}
}

// NotifyAsync 异步发送通知，不阻塞Webhook主流程
func (n *NotifyService) NotifyAsync(data NotifyData) {
	n.NotifyAsyncForService(data, "")
}

// NotifyAsyncForService 异步发送通知，优先使用项目配置的通知地址
func (n *NotifyService) NotifyAsyncForService(data NotifyData, serviceURLs string) {
	if config.GlobalConfig == nil {
		return
	}
	cfg := config.GlobalConfig.Notify
	urls := parseNotifyURLs(serviceURLs)
	if len(urls) > 0 {
		cfg.Enabled = true
		cfg.URLs = urls
	}
	if !cfg.Enabled || len(cfg.URLs) == 0 {
		return
	}

	cfgCopy := cfg
	cfgCopy.URLs = append([]string(nil), cfg.URLs...)

	go func() {
		if errs := n.Send(context.Background(), data, &cfgCopy); len(errs) > 0 {
			log.Printf("消息通知发送完成，失败 %d/%d 条", len(errs), len(cfgCopy.URLs))
		}
	}()
}

func parseNotifyURLs(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';' || r == ' ' || r == '\t'
	})
	urls := make([]string, 0, len(parts))
	for _, item := range parts {
		item = strings.TrimSpace(item)
		if item != "" {
			urls = append(urls, item)
		}
	}
	return urls
}

// Send 向配置的所有机器人地址发送通知
func (n *NotifyService) Send(ctx context.Context, data NotifyData, cfg *config.NotifyConfig) []error {
	if cfg == nil || !cfg.Enabled {
		return nil
	}

	data = prepareNotifyData(data)
	data.TaskUrl = buildTaskURL(data, cfg.CIURLTemplate)

	body, err := renderNotifyMessage(cfg.Template, data)
	if err != nil {
		log.Printf("渲染通知消息模板失败: %v", err)
		return []error{err}
	}
	title := renderNotifyTitle(cfg.TitleTemplate, data)
	failed := data.Status == "failed"

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	// 解析提交作者 @ 映射，匹配不到时保持纯文本行为
	var mention *NotifyUserMention
	if mentions, err := ParseNotifyUserMap(cfg.UserMap); err != nil {
		log.Printf("解析通知@映射配置失败: %v", err)
	} else {
		mention = findNotifyMention(mentions, data.CommitAuthor)
	}

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	for _, rawURL := range cfg.URLs {
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" {
			continue
		}
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			if sendErr := n.sendOne(ctx, target, data, title, body, failed, timeout, mention, cfg); sendErr != nil {
				wrapped := fmt.Errorf("通知地址 %s 发送失败: %w", maskNotifyURL(target), sendErr)
				log.Printf("%v", wrapped)
				mu.Lock()
				errs = append(errs, wrapped)
				mu.Unlock()
			}
		}(rawURL)
	}
	wg.Wait()

	return errs
}

// sendOne 向单个机器人地址发送消息
func (n *NotifyService) sendOne(ctx context.Context, rawURL string, data NotifyData, title, body string, failed bool, timeout time.Duration, mention *NotifyUserMention, cfg *config.NotifyConfig) error {
	channel, err := detectNotifyChannel(rawURL)
	if err != nil {
		return err
	}

	body = applyNotifyMention(body, mention, channel)
	if channel == NotifyChannelFeishu {
		return n.sendFeishuCard(ctx, rawURL, data, title, body, timeout, mention, cfg)
	}
	payload, err := buildNotifyPayload(channel, title, truncateNotifyText(body, channel), failed)
	if err != nil {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return n.postNotifyPayload(reqCtx, rawURL, channel, payload)
}

func (n *NotifyService) postNotifyPayload(ctx context.Context, rawURL string, channel NotifyChannel, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("创建请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")

	client := n.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("读取响应失败: %w", err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncateNotifyBytes(strings.TrimSpace(string(respBody)), 300))
	}

	return checkNotifyResponse(channel, respBody)
}

// detectNotifyChannel 根据机器人地址识别渠道
func detectNotifyChannel(rawURL string) (NotifyChannel, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u == nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("无效的Webhook地址")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("Webhook地址必须以http://或https://开头")
	}

	host := strings.ToLower(u.Hostname())
	path := strings.ToLower(u.Path)

	switch {
	case strings.Contains(host, "feishu") || strings.Contains(host, "larksuite") ||
		strings.Contains(path, "/open-apis/bot/v2/hook"):
		return NotifyChannelFeishu, nil
	case strings.Contains(host, "dingtalk") || strings.Contains(path, "/robot/send"):
		return NotifyChannelDingTalk, nil
	case strings.Contains(host, "qyapi.weixin.qq.com") || strings.Contains(host, "weixin.qq.com") ||
		strings.Contains(path, "/cgi-bin/webhook/send"):
		return NotifyChannelWeCom, nil
	default:
		return "", fmt.Errorf("无法识别的通知渠道: %s", host)
	}
}

func buildNotifyPayload(channel NotifyChannel, title, body string, failed bool) ([]byte, error) {
	switch channel {
	case NotifyChannelFeishu:
		headerColor := "green"
		if failed {
			headerColor = "red"
		}
		return json.Marshal(map[string]interface{}{
			"msg_type": "interactive",
			"card": map[string]interface{}{
				"config": map[string]interface{}{
					"wide_screen_mode": true,
				},
				"header": map[string]interface{}{
					"template": headerColor,
					"title": map[string]string{
						"tag":     "plain_text",
						"content": title,
					},
				},
				"elements": []interface{}{
					map[string]interface{}{
						"tag": "div",
						"text": map[string]string{
							"tag":     "lark_md",
							"content": body,
						},
					},
				},
			},
		})
	case NotifyChannelDingTalk:
		prefix := "✅"
		if failed {
			prefix = "❌"
		}
		displayTitle := prefix + " " + title
		return json.Marshal(map[string]interface{}{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"title": displayTitle,
				"text":  "### " + displayTitle + "\n\n" + body,
			},
		})
	case NotifyChannelWeCom:
		prefix := "✅"
		color := "info"
		if failed {
			prefix = "❌"
			color = "warning"
		}
		content := fmt.Sprintf("### <font color=\"%s\">%s %s</font>\n\n%s", color, prefix, title, body)
		return json.Marshal(map[string]interface{}{
			"msgtype": "markdown",
			"markdown": map[string]string{
				"content": content,
			},
		})
	default:
		return nil, fmt.Errorf("不支持的通知渠道: %s", channel)
	}
}

func checkNotifyResponse(channel NotifyChannel, body []byte) error {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return nil
	}

	var resp struct {
		Code          int    `json:"code"`
		Msg           string `json:"msg"`
		StatusCode    int    `json:"StatusCode"`
		StatusMessage string `json:"StatusMessage"`
		ErrCode       int    `json:"errcode"`
		ErrMsg        string `json:"errmsg"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("解析通知响应失败: %v, body: %s", err, truncateNotifyBytes(trimmed, 300))
	}

	switch channel {
	case NotifyChannelFeishu:
		if resp.Code != 0 {
			return fmt.Errorf("飞书返回错误(%d): %s", resp.Code, resp.Msg)
		}
		if resp.StatusCode != 0 {
			return fmt.Errorf("飞书返回错误(%d): %s", resp.StatusCode, resp.StatusMessage)
		}
	case NotifyChannelDingTalk, NotifyChannelWeCom:
		if resp.ErrCode != 0 {
			return fmt.Errorf("渠道返回错误(%d): %s", resp.ErrCode, resp.ErrMsg)
		}
	}
	return nil
}

func renderNotifyMessage(tmpl string, data NotifyData) (string, error) {
	if len(data.Services) > 1 {
		return renderBatchNotifyMessage(data), nil
	}
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == defaultNotifyTemplate {
		tmpl = ""
	}
	if tmpl == "" {
		tmpl = defaultNotifyTemplate
	}
	return executeNotifyTemplate(tmpl, data)
}

// executeNotifyTemplate 执行用户附加模板，不套用单项目或聚合默认正文
func executeNotifyTemplate(tmpl string, data NotifyData) (string, error) {
	t, err := template.New("notify").Parse(tmpl)
	if err != nil {
		return "", fmt.Errorf("解析消息模板失败: %w", err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("渲染消息模板失败: %w", err)
	}
	return strings.TrimSpace(buf.String()), nil
}

func prepareNotifyData(data NotifyData) NotifyData {
	if len(data.Services) > 1 {
		data = prepareBatchNotifyData(data)
	}
	if data.CommitShort == "" && data.CommitSha != "" {
		data.CommitShort = data.CommitSha
		if len(data.CommitShort) > 8 {
			data.CommitShort = data.CommitShort[:8]
		}
	}
	if data.TaskId == "" {
		data.TaskId = data.CommitShort
	}
	if data.ActionText == "" {
		data.ActionText = notifyActionText(data.Action)
	}
	if data.StatusText == "" {
		switch data.Status {
		case "success":
			data.StatusText = "成功"
		case "failed":
			data.StatusText = "失败"
		default:
			data.StatusText = data.Status
		}
	}
	if data.Time == "" {
		data.Time = time.Now().Format("2006-01-02 15:04:05")
	}
	return data
}

// buildTaskURL 根据配置模板生成CI任务地址，未配置时回退到项目提交页面
func buildTaskURL(data NotifyData, tmpl string) string {
	tmpl = strings.TrimSpace(tmpl)
	if tmpl != "" {
		t, err := template.New("ci_url").Parse(tmpl)
		if err == nil {
			var buf bytes.Buffer
			if execErr := t.Execute(&buf, data); execErr == nil {
				if u := strings.TrimSpace(buf.String()); u != "" {
					return u
				}
			} else {
				log.Printf("渲染CI地址模板失败: %v", execErr)
			}
		} else {
			log.Printf("解析CI地址模板失败: %v", err)
		}
	}

	projectURL := strings.TrimRight(strings.TrimSpace(data.ProjectUrl), "/")
	if projectURL == "" || data.CommitSha == "" {
		return ""
	}
	if strings.Contains(strings.ToLower(projectURL), "github.com") {
		return projectURL + "/commit/" + data.CommitSha + "/checks"
	}
	return projectURL + "/-/commit/" + data.CommitSha
}

func prepareBatchNotifyData(data NotifyData) NotifyData {
	succeeded := 0
	failed := 0
	data.Services = append([]NotifyData(nil), data.Services...)
	for i := range data.Services {
		data.Services[i] = prepareNotifyData(data.Services[i])
		if data.Services[i].Status == "failed" {
			failed++
		} else {
			succeeded++
		}
	}
	data.ServiceCount = len(data.Services)
	data.SuccessCount = succeeded
	data.FailedCount = failed
	data.ServiceName = batchNotifyTitleNames(data)
	data.Ref = commonBatchValue(data.Services, func(item NotifyData) string { return item.Ref })
	data.Branch = commonBatchValue(data.Services, func(item NotifyData) string { return item.Branch })
	data.CommitSha = commonBatchValue(data.Services, func(item NotifyData) string { return item.CommitSha })
	data.CommitShort = commonBatchValue(data.Services, func(item NotifyData) string { return item.CommitShort })
	data.CommitAuthor = commonBatchValue(data.Services, func(item NotifyData) string { return item.CommitAuthor })
	data.ProjectPath = commonBatchValue(data.Services, func(item NotifyData) string { return item.ProjectPath })
	data.ProjectUrl = commonBatchValue(data.Services, func(item NotifyData) string { return item.ProjectUrl })
	data.ReleaseNotes = commonBatchValue(data.Services, func(item NotifyData) string { return item.ReleaseNotes })
	if len(data.Services) > 0 && data.ReleaseNotes != data.Services[0].ReleaseNotes {
		data.ReleaseNotes = "各项目变更内容见下方项目明细"
	}
	if failed > 0 {
		data.Status = "failed"
	} else {
		data.Status = "success"
	}
	return data
}

func commonBatchValue(items []NotifyData, value func(NotifyData) string) string {
	if len(items) == 0 {
		return ""
	}
	first := value(items[0])
	for _, item := range items[1:] {
		if value(item) != first {
			return ""
		}
	}
	return first
}

// renderNotifyTitle 按配置的标题模板渲染通知标题，模板为空或渲染失败时使用默认标题
func renderNotifyTitle(tmpl string, data NotifyData) string {
	tmpl = strings.TrimSpace(tmpl)
	if len(data.Services) > 1 && (tmpl == "" || tmpl == defaultNotifyTitleTemplate) {
		return batchNotifyTitle(data)
	}
	if tmpl == "" {
		tmpl = defaultNotifyTitleTemplate
	}
	t, err := template.New("notify_title").Parse(tmpl)
	if err != nil {
		return notifyTitle(data)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return notifyTitle(data)
	}
	title := strings.TrimSpace(buf.String())
	if len(data.Services) > maxBatchTitleServices {
		title = strings.ReplaceAll(title, "等 更新", "等更新")
	}
	if title == "" {
		return notifyTitle(data)
	}
	return title
}

func batchNotifyServiceNames(items []NotifyData) string {
	names := make([]string, 0, maxBatchTitleServices)
	for _, item := range items {
		if len(names) >= maxBatchTitleServices {
			break
		}
		if name := notifyDisplayValue(item.ServiceName); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "服务汇总"
	}
	return strings.Join(names, " / ")
}

func batchNotifyTitleNames(data NotifyData) string {
	names := batchNotifyServiceNames(data.Services)
	if len(data.Services) > maxBatchTitleServices {
		names += " 等"
	}
	return names
}

func batchNotifyTitle(data NotifyData) string {
	separator := " "
	if len(data.Services) > maxBatchTitleServices {
		separator = ""
	}
	if data.FailedCount > 0 {
		return fmt.Sprintf("%s%s更新失败（%d 个失败）", data.ServiceName, separator, data.FailedCount)
	}
	return data.ServiceName + separator + "更新成功"
}

// renderBatchNotifyMessage 同一次推送只展示一份公共信息，各项目使用独立引用块
func renderBatchNotifyMessage(data NotifyData) string {
	var b strings.Builder
	fmt.Fprintf(&b, "📄 **变更内容**：%s\n", notifyDisplayValue(data.ReleaseNotes))
	if data.FailedCount > 0 {
		fmt.Fprintf(&b, "❌ **发布状态**：%d 个成功，%d 个失败\n", data.SuccessCount, data.FailedCount)
	} else {
		fmt.Fprintf(&b, "✅ **发布状态**：全部成功（%d 个项目）\n", data.SuccessCount)
	}
	for _, item := range data.Services {
		statusIcon := "✅"
		if item.Status == "failed" {
			statusIcon = "❌"
		}
		b.WriteString("\n")
		fmt.Fprintf(&b, "> 📦 **%s** · %s %s\n", item.ServiceName, statusIcon, item.StatusText)
		fmt.Fprintf(&b, "> 🔌 **端口**：%d\n", item.Port)
		fmt.Fprintf(&b, "> 📁 **部署目录**：%s\n", notifyDisplayValue(item.Dir))
		if data.ReleaseNotes != item.ReleaseNotes {
			fmt.Fprintf(&b, "> 📄 **变更内容**：%s\n", notifyDisplayValue(item.ReleaseNotes))
		}
		if data.CommitAuthor != item.CommitAuthor && item.CommitAuthor != "" {
			fmt.Fprintf(&b, "> 👤 **操作人**：%s\n", item.CommitAuthor)
		}
		if item.Error != "" {
			fmt.Fprintf(&b, "> ⚠️ **错误信息**：%s\n", item.Error)
		}
	}
	if consoleURL := batchConsoleURL(data.Services); consoleURL != "" {
		fmt.Fprintf(&b, "\n🔗 **服务管理**：[打开控制台](%s)", consoleURL)
	}
	fmt.Fprintf(&b, "\n👤 **操作人**：%s", notifyDisplayValue(data.CommitAuthor))
	fmt.Fprintf(&b, "\n🕒 **时间**：%s", data.Time)
	return b.String()
}

// batchConsoleURL 汇总卡片只保留一个控制台入口，不携带单项目定位参数
func batchConsoleURL(items []NotifyData) string {
	for _, item := range items {
		if item.ConsoleUrl != "" {
			return buildServiceConsoleURL(item.ConsoleUrl, 0)
		}
	}
	return ""
}

func notifyDisplayValue(value string) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return "-"
}

func notifyTitle(data NotifyData) string {
	actionText := "更新成功"
	if data.Status == "failed" {
		actionText = "更新失败"
	}
	if data.ServiceName != "" {
		return data.ServiceName + " " + actionText
	}
	return "服务" + actionText
}

func notifyActionText(action string) string {
	switch action {
	case "restart":
		return "重启服务"
	case "start":
		return "启动服务"
	case "pull":
		return "拉取代码"
	case "update":
		return "更新代码"
	case "force_update":
		return "强制更新"
	default:
		return "更新服务"
	}
}

func truncateNotifyText(text string, channel NotifyChannel) string {
	maxBytes := 26000
	switch channel {
	case NotifyChannelWeCom:
		maxBytes = 3600
	case NotifyChannelDingTalk:
		maxBytes = 18000
	}
	return truncateNotifyBytes(text, maxBytes)
}

func truncateNotifyBytes(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	const suffix = "\n...(内容过长已截断)"
	limit := maxBytes - len(suffix)
	if limit < 0 {
		limit = 0
	}
	for limit > 0 && (text[limit]&0xC0) == 0x80 {
		limit--
	}
	return text[:limit] + suffix
}

func maskNotifyURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "invalid-url"
	}
	return u.Scheme + "://" + u.Host + "/***"
}

// NotifyUserMention 提交作者与机器人 @ 标识的映射，渠道字段留空表示该渠道不 @
type NotifyUserMention struct {
	Author         string // Git 用户名或邮箱
	FeishuID       string // 飞书 OpenID / UserID
	DingTalkMobile string // 钉钉注册手机号
	WeComUserID    string // 企业微信 UserID
}

// ParseNotifyUserMap 解析@映射配置，每行: Git用户名 | 飞书UserID | 钉钉手机号 | 企微UserID（后三列按需填写，#开头为注释）
func ParseNotifyUserMap(raw string) ([]NotifyUserMention, error) {
	entries := make([]NotifyUserMention, 0, 8)
	for i, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "|")
		for j := range fields {
			fields[j] = strings.TrimSpace(fields[j])
		}
		if fields[0] == "" {
			return nil, fmt.Errorf("第 %d 行缺少 Git 用户名", i+1)
		}
		entry := NotifyUserMention{Author: fields[0]}
		if len(fields) > 1 {
			entry.FeishuID = fields[1]
		}
		if len(fields) > 2 {
			entry.DingTalkMobile = fields[2]
		}
		if len(fields) > 3 {
			entry.WeComUserID = fields[3]
		}
		if entry.FeishuID == "" && entry.DingTalkMobile == "" && entry.WeComUserID == "" {
			return nil, fmt.Errorf("第 %d 行未填写任何 @ 标识（飞书UserID / 钉钉手机号 / 企微UserID）", i+1)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// findNotifyMention 按提交作者查找映射（忽略大小写与首尾空白）
func findNotifyMention(entries []NotifyUserMention, author string) *NotifyUserMention {
	author = strings.TrimSpace(author)
	if author == "" || len(entries) == 0 {
		return nil
	}
	for i := range entries {
		if strings.EqualFold(strings.TrimSpace(entries[i].Author), author) {
			return &entries[i]
		}
	}
	return nil
}

// notifyMentionTag 按渠道生成对应的 @ 语法标签
func notifyMentionTag(mention *NotifyUserMention, channel NotifyChannel) string {
	if mention == nil {
		return ""
	}
	switch channel {
	case NotifyChannelFeishu:
		if mention.FeishuID != "" {
			return fmt.Sprintf("<at id=%s></at>", mention.FeishuID)
		}
	case NotifyChannelDingTalk:
		if mention.DingTalkMobile != "" {
			return "@" + mention.DingTalkMobile
		}
	case NotifyChannelWeCom:
		if mention.WeComUserID != "" {
			return fmt.Sprintf("<@%s>", mention.WeComUserID)
		}
	}
	return ""
}

// applyNotifyMention 把渠道 @ 标签加到消息「操作人」行内作者名后面；
// 操作人行没有作者名时在该行尾附加；消息中没有操作人行时在末尾补一行操作人
func applyNotifyMention(body string, mention *NotifyUserMention, channel NotifyChannel) string {
	tag := notifyMentionTag(mention, channel)
	if tag == "" {
		return body
	}
	author := strings.TrimSpace(mention.Author)
	if author == "" {
		return body
	}

	if lineStart, lineEnd := findNotifyOperatorLine(body); lineStart >= 0 {
		line := body[lineStart:lineEnd]
		if strings.Contains(line, author) {
			line = strings.Replace(line, author, author+" "+tag, 1)
		} else {
			line = line + " " + tag
		}
		return body[:lineStart] + line + body[lineEnd:]
	}

	if strings.Contains(body, author) {
		return strings.Replace(body, author, author+" "+tag, 1)
	}
	return body + "\n👤 **操作人**：" + author + " " + tag
}

// findNotifyOperatorLine 定位消息中「操作人」所在行的起止偏移，不存在时返回 (-1, -1)
func findNotifyOperatorLine(body string) (int, int) {
	idx := strings.Index(body, "操作人")
	if idx < 0 {
		return -1, -1
	}
	start := strings.LastIndex(body[:idx], "\n") + 1
	if nl := strings.Index(body[start:], "\n"); nl >= 0 {
		return start, start + nl
	}
	return start, len(body)
}
