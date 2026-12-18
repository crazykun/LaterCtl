package controller

import (
	"go_service/app/common"
	"go_service/app/global"
	"go_service/app/service"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

const maxWebhookBodySize = 10 << 20 // 10MB

type WebhookController struct {
	webhookService *service.WebhookService
}

func NewWebhookController() *WebhookController {
	return &WebhookController{
		webhookService: service.NewWebhookService(global.GetDefaultDb()),
	}
}

// GitLab 接收 GitLab Webhook push 事件，自动更新项目并重启服务
func (w *WebhookController) GitLab(c *gin.Context) {
	serviceId, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || serviceId <= 0 {
		webhookError(c, common.NewBusinessError(common.ErrCodeInvalidParam, "无效的服务ID"))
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

	result, err := w.webhookService.HandleGitLabPush(
		c.Request.Context(),
		serviceId,
		c.GetHeader("X-Gitlab-Token"),
		body,
	)
	if err != nil {
		webhookError(c, err)
		return
	}

	common.Success(c, result)
}

// webhookError 返回Webhook错误，使用非2xx状态码便于GitLab识别失败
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
