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

const defaultNotifyTemplate = `任务编号: {{if .TaskUrl}}[{{.TaskId}}]({{.TaskUrl}}){{else}}{{.TaskId}}{{end}}
发版说明: {{if .ReleaseNotes}}{{.ReleaseNotes}}{{else}}无{{end}}
服务: {{.ServiceName}} (ID: {{.ServiceId}})
分支: {{.Branch}}
操作: {{.ActionText}}
发布状态: {{.StatusText}}
时间: {{.Time}}{{if .Error}}
错误: {{.Error}}{{end}}`

// NotifyData 通知模板数据
type NotifyData struct {
	ServiceId     int64
	ServiceName   string
	Ref           string
	Branch        string
	CommitSha     string
	CommitShort   string
	TaskId        string
	TaskUrl       string
	ProjectPath   string
	ProjectUrl    string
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
}

// NotifyService 发送机器人通知
type NotifyService struct {
	client *http.Client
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
	title := notifyTitle(data)
	failed := data.Status == "failed"

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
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
			if sendErr := n.sendOne(ctx, target, title, body, failed, timeout); sendErr != nil {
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
func (n *NotifyService) sendOne(ctx context.Context, rawURL, title, body string, failed bool, timeout time.Duration) error {
	channel, err := detectNotifyChannel(rawURL)
	if err != nil {
		return err
	}

	payload, err := buildNotifyPayload(channel, title, truncateNotifyText(body, channel), failed)
	if err != nil {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, rawURL, bytes.NewReader(payload))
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
	if strings.TrimSpace(tmpl) == "" {
		tmpl = defaultNotifyTemplate
	}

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

func notifyTitle(data NotifyData) string {
	title := "服务更新成功"
	if data.Status == "failed" {
		title = "服务更新失败"
	}
	if data.ServiceName != "" {
		title += " - " + data.ServiceName
	}
	return title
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
