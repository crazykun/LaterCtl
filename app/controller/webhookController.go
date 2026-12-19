package controller

import (
	"io"
	"later_ctl/app/common"
	"later_ctl/app/global"
	"later_ctl/app/service"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// requestBaseURL 从当前请求推导服务管理访问地址，优先使用反向代理透传的协议
func requestBaseURL(c *gin.Context) string {
	if c == nil || c.Request == nil || c.Request.Host == "" {
		return ""
	}
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	if proto := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")); proto != "" {
		proto = strings.ToLower(strings.TrimSpace(strings.Split(proto, ",")[0]))
		if proto == "http" || proto == "https" {
			scheme = proto
		}
	}
	return scheme + "://" + c.Request.Host
}

const maxWebhookBodySize = 10 << 20 // 10MB

type WebhookController struct {
	webhookService *service.WebhookService
}

func NewWebhookController() *WebhookController {
	return &WebhookController{
		webhookService: service.NewWebhookService(global.GetDefaultDb()),
	}
}

// Service 接收项目 Webhook（兼容 GitLab / GitHub push 事件）
func (w *WebhookController) Service(c *gin.Context) {
	serviceId, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || serviceId <= 0 {
		webhookError(c, common.NewBusinessError(common.ErrCodeInvalidParam, "无效的服务ID"))
		return
	}
	token := c.Param("token")
	if token == "" {
		webhookError(c, common.NewBusinessError(common.ErrCodePermissionDenied, "缺少Webhook Token"))
		return
	}

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxWebhookBodySize+1))
	if err != nil {
		webhookError(c, common.WrapError(common.ErrCodeInvalidParam, "读取请求体失败", err))
		return
	}
	if len(body) > maxWebhookBodySize {
		webhookError(c, common.NewBusinessError(common.ErrCodeInvalidParam, "请求体过大"))
		return
	}

	headers := service.WebhookHeaders{
		GitLabToken:     c.GetHeader("X-Gitlab-Token"),
		GitHubEvent:     c.GetHeader("X-GitHub-Event"),
		GitHubSignature: c.GetHeader("X-Hub-Signature-256"),
	}

	result, err := w.webhookService.HandleServiceWebhook(
		service.WithConsoleBaseURL(c.Request.Context(), requestBaseURL(c)),
		serviceId, token, headers, body)
	if err != nil {
		webhookError(c, err)
		return
	}

	common.Success(c, result)
}

// Test 模拟 GitLab Push 事件触发一次 Webhook
func (w *WebhookController) Test(c *gin.Context) {
	serviceId, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || serviceId <= 0 {
		webhookError(c, common.NewBusinessError(common.ErrCodeInvalidParam, "无效的服务ID"))
		return
	}
	token := c.Param("token")
	if token == "" {
		webhookError(c, common.NewBusinessError(common.ErrCodePermissionDenied, "缺少Webhook Token"))
		return
	}

	result, err := w.webhookService.TestServiceWebhook(
		service.WithConsoleBaseURL(c.Request.Context(), requestBaseURL(c)),
		serviceId, token)
	if err != nil {
		webhookError(c, err)
		return
	}
	common.Success(c, result)
}

// webhookError 返回Webhook错误，使用非2xx状态码便于平台识别失败
func webhookError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	code := 1
	msg := err.Error()

	if bizErr, ok := err.(*common.BusinessError); ok {
		code = bizErr.Code
		msg = bizErr.Message
		switch bizErr.Code {
		case common.ErrCodeInvalidParam:
			status = http.StatusBadRequest
		case common.ErrCodeServiceNotFound:
			status = http.StatusNotFound
		case common.ErrCodePermissionDenied:
			status = http.StatusUnauthorized
		}
	}

	c.JSON(status, common.Response{
		Code: code,
		Msg:  msg,
		Data: gin.H{},
	})
}
