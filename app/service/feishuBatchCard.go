package service

import (
	"context"
	"encoding/json"
	"fmt"
	"later_ctl/app/config"
	"log"
	"strings"
	"time"
)

// sendFeishuCard 优先发送结构化卡片；旧客户端不支持新组件时回退到兼容卡片。
func (n *NotifyService) sendFeishuCard(ctx context.Context, rawURL string, data NotifyData, title, body string, timeout time.Duration, mention *NotifyUserMention, cfg *config.NotifyConfig) error {
	payload, err := buildFeishuCard(data, title, mention, cfg)
	if err != nil {
		return err
	}
	structuredCtx, structuredCancel := context.WithTimeout(ctx, timeout)
	structuredErr := n.postNotifyPayload(structuredCtx, rawURL, NotifyChannelFeishu, payload)
	structuredCancel()
	if structuredErr == nil {
		return nil
	}
	log.Printf("飞书结构化卡片发送失败，使用兼容格式重试: %v", structuredErr)

	fallback, err := buildNotifyPayload(NotifyChannelFeishu, title, truncateNotifyText(body, NotifyChannelFeishu), data.Status == "failed")
	if err != nil {
		return err
	}
	fallbackCtx, fallbackCancel := context.WithTimeout(ctx, timeout)
	defer fallbackCancel()
	return n.postNotifyPayload(fallbackCtx, rawURL, NotifyChannelFeishu, fallback)
}

func buildFeishuCard(data NotifyData, title string, mention *NotifyUserMention, cfg *config.NotifyConfig) ([]byte, error) {
	var feishuTemplate string
	var fields config.FeishuFields
	if cfg != nil {
		feishuTemplate = cfg.FeishuTemplate
		fields = cfg.FeishuFields
	}
	if len(data.Services) == 0 {
		data.Services = []NotifyData{data}
		data.ServiceCount = 1
		if data.Status == "failed" {
			data.FailedCount = 1
		} else {
			data.SuccessCount = 1
		}
	}
	headerColor := "green"
	statusColor := "green"
	statusText := fmt.Sprintf("全部成功 · %d/%d", data.SuccessCount, data.ServiceCount)
	if len(data.Services) == 1 {
		statusText = "成功"
		if data.FailedCount > 0 {
			statusText = "失败"
		}
	}
	if data.FailedCount > 0 {
		headerColor = "orange"
		statusColor = "orange"
		statusText = fmt.Sprintf("部分失败 · %d 成功 / %d 失败", data.SuccessCount, data.FailedCount)
		if data.SuccessCount == 0 {
			headerColor = "red"
			statusColor = "red"
			statusText = fmt.Sprintf("全部失败 · %d/%d", data.FailedCount, data.ServiceCount)
			if len(data.Services) == 1 {
				statusText = "失败"
			}
		}
	}

	elements := make([]interface{}, 0, 10)
	if feishuFieldEnabled(fields.Repository) || feishuFieldEnabled(fields.Branch) {
		repository := ""
		branch := ""
		if feishuFieldEnabled(fields.Repository) {
			repository = feishuRepositoryMarkdown(data)
		}
		if feishuFieldEnabled(fields.Branch) {
			branch = "🌿 **分支**\n" + notifyDisplayValue(data.Branch)
		}
		if repository != "" && branch != "" {
			elements = append(elements, feishuMarkdownColumnSet(repository, branch))
		} else {
			elements = append(elements, feishuMarkdown(repository+branch))
		}
	}
	elements = append(elements, feishuMarkdown("📝 **变更内容**\n"+notifyDisplayValue(data.ReleaseNotes)))
	if feishuTemplate != "" {
		content, err := executeNotifyTemplate(feishuTemplate, data)
		if err != nil {
			log.Printf("渲染飞书附加模板失败: %v", err)
			content = "⚠️ 飞书附加模板渲染失败，请检查配置"
		}
		if content != "" {
			elements = append(elements, feishuMarkdown(content))
		}
	}
	elements = append(elements, feishuMarkdown(fmt.Sprintf("**发布状态**　<font color='%s'>%s</font>", statusColor, statusText)))
	if failures := feishuBatchFailureSummary(data.Services); failures != "" {
		elements = append(elements, feishuMarkdown("<font color='red'>**失败摘要**</font>\n"+failures))
	}
	elements = append(elements, feishuBatchServiceTable(data.Services, fields))
	consoleURL := batchConsoleURL(data.Services)
	if len(data.Services) == 1 {
		consoleURL = data.Services[0].ConsoleUrl
	}
	if consoleURL != "" {
		elements = append(elements, feishuConsoleButton(consoleURL))
	}

	if feishuFieldEnabled(fields.Operator) {
		operator := notifyDisplayValue(data.CommitAuthor)
		if tag := notifyMentionTag(mention, NotifyChannelFeishu); tag != "" {
			operator += " " + tag
		}
		elements = append(elements, feishuMarkdown("👤 "+operator))
	}
	if feishuFieldEnabled(fields.Time) {
		footer := map[string]interface{}{
			"tag": "div",
			"text": map[string]interface{}{
				"tag":        "plain_text",
				"content":    "🕒 " + data.Time,
				"text_size":  "notation",
				"text_color": "grey",
			},
			"margin": "4px 0 0 0",
		}
		elements = append(elements, footer)
	}

	return json.Marshal(map[string]interface{}{
		"msg_type": "interactive",
		"card": map[string]interface{}{
			"schema": "2.0",
			"config": map[string]interface{}{"update_multi": true},
			"header": map[string]interface{}{
				"template": headerColor,
				"title":    map[string]string{"tag": "plain_text", "content": title},
			},
			"body": map[string]interface{}{
				"direction": "vertical",
				"padding":   "12px 16px 12px 16px",
				"elements":  elements,
			},
		},
	})
}

func feishuRepositoryMarkdown(data NotifyData) string {
	name := data.ProjectPath
	if name == "" {
		name = data.ProjectUrl
	}
	if name == "" {
		name = "-"
	}
	if data.ProjectUrl != "" {
		name = fmt.Sprintf("[%s](%s)", name, data.ProjectUrl)
	}
	return "📦 **仓库**\n" + name
}

func feishuFieldEnabled(field *bool) bool {
	return field == nil || *field
}

func feishuBatchServiceTable(items []NotifyData, fields config.FeishuFields) map[string]interface{} {
	rows := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		status := "green"
		statusText := "成功"
		if item.Status == "failed" {
			status = "red"
			statusText = "失败"
		}
		rows = append(rows, map[string]interface{}{
			"service": "**" + escapeFeishuMarkdown(item.ServiceName) + "**",
			"port":    item.Port,
			"status": []map[string]string{{
				"text":  statusText,
				"color": status,
			}},
			"directory": "`" + escapeFeishuMarkdown(notifyDisplayValue(item.Dir)) + "`",
		})
	}
	pageSize := len(rows)
	if pageSize > 10 {
		pageSize = 10
	}
	if pageSize < 1 {
		pageSize = 1
	}
	columns := []map[string]interface{}{
		{"name": "service", "display_name": "项目", "data_type": "lark_md", "width": "auto"},
	}
	if feishuFieldEnabled(fields.Port) {
		columns = append(columns, map[string]interface{}{"name": "port", "display_name": "端口", "data_type": "number", "width": "auto"})
	}
	columns = append(columns, map[string]interface{}{"name": "status", "display_name": "状态", "data_type": "options", "width": "auto"})
	if feishuFieldEnabled(fields.Directory) {
		columns = append(columns, map[string]interface{}{"name": "directory", "display_name": "部署目录", "data_type": "lark_md", "width": "auto"})
	}
	return map[string]interface{}{
		"tag":                 "table",
		"page_size":           pageSize,
		"row_height":          "low",
		"freeze_first_column": true,
		"header_style": map[string]interface{}{
			"text_align":       "left",
			"text_size":        "normal",
			"background_style": "grey",
			"text_color":       "grey",
			"bold":             true,
			"lines":            1,
		},
		"columns": columns,
		"rows":    rows,
	}
}

func feishuBatchFailureSummary(items []NotifyData) string {
	var lines []string
	for _, item := range items {
		if item.Status != "failed" {
			continue
		}
		line := "**" + escapeFeishuMarkdown(item.ServiceName) + "**"
		if item.Error != "" {
			line += "：" + truncateNotifyBytes(strings.TrimSpace(item.Error), 300)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func escapeFeishuMarkdown(value string) string {
	return strings.NewReplacer("`", "\\`", "\r\n", "\n", "\r", "\n").Replace(value)
}

func feishuMarkdown(content string) map[string]interface{} {
	return map[string]interface{}{
		"tag":        "markdown",
		"content":    content,
		"text_align": "left",
		"margin":     "8px 0 0 0",
	}
}

func feishuMarkdownColumnSet(left, right string) map[string]interface{} {
	column := func(content string) map[string]interface{} {
		return map[string]interface{}{
			"tag":              "column",
			"width":            "weighted",
			"weight":           1,
			"vertical_align":   "top",
			"vertical_spacing": "4px",
			"elements":         []interface{}{feishuMarkdown(content)},
		}
	}
	return map[string]interface{}{
		"tag":                "column_set",
		"flex_mode":          "bisect",
		"horizontal_spacing": "12px",
		"columns":            []interface{}{column(left), column(right)},
	}
}

func feishuConsoleButton(consoleURL string) map[string]interface{} {
	return map[string]interface{}{
		"tag":   "button",
		"text":  map[string]string{"tag": "plain_text", "content": "打开控制台  →"},
		"type":  "default",
		"size":  "small",
		"width": "default",
		"behaviors": []map[string]string{{
			"type":        "open_url",
			"default_url": consoleURL,
		}},
		"margin": "12px 0 0 0",
	}
}
