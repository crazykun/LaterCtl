package controller

import (
	"net/http"
	"strings"

	"later_ctl/app/common"
	"later_ctl/app/config"
	"later_ctl/app/global"
	"later_ctl/app/service"

	"github.com/gin-gonic/gin"
)

// McpController MCP 端点与其管理接口
type McpController struct {
	server *service.MCPServer
}

func NewMcpController() *McpController {
	return &McpController{server: service.NewMCPServer(global.GetDefaultDb())}
}

// Serve 处理 MCP Streamable HTTP 请求：鉴权 → 限流 → JSON-RPC 分发
func (m *McpController) Serve(c *gin.Context) {
	if c.Request.Method == http.MethodGet {
		// 无状态服务不提供 SSE 长连接，GET 按 spec 返回 405
		c.Header("Allow", "POST")
		c.JSON(http.StatusMethodNotAllowed, gin.H{"jsonrpc": "2.0", "error": gin.H{
			"code": -32601, "message": "此 MCP 服务仅支持 POST（Streamable HTTP，无状态）"}})
		return
	}

	if err := m.server.Authenticate(c.GetHeader("Authorization")); err != nil {
		c.Header("WWW-Authenticate", `Bearer realm="laterctl-mcp"`)
		c.JSON(http.StatusUnauthorized, gin.H{"jsonrpc": "2.0", "error": gin.H{
			"code": -32001, "message": "未授权: " + err.Error()}})
		return
	}

	if !m.server.AllowRate(clientKey(c)) {
		c.JSON(http.StatusTooManyRequests, gin.H{"jsonrpc": "2.0", "error": gin.H{
			"code": -32002, "message": "请求过于频繁，请稍后重试"}})
		return
	}

	body, err := service.ReadMCPBody(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"jsonrpc": "2.0", "error": gin.H{
			"code": -32700, "message": "读取请求体失败: " + err.Error()}})
		return
	}

	status, resp := m.server.Handle(c.Request.Context(), body, c.GetHeader("MCP-Protocol-Version"))
	c.Data(status, "application/json; charset=utf-8", resp)
}

// clientKey 限流维度：优先代理透传的真实 IP
func clientKey(c *gin.Context) string {
	if ip := strings.TrimSpace(c.GetHeader("X-Forwarded-For")); ip != "" {
		return strings.Split(ip, ",")[0]
	}
	return c.ClientIP()
}

// Info 返回 MCP 启用状态与连接地址（不含完整令牌）
func (m *McpController) Info(c *gin.Context) {
	common.Success(c, service.MCPServerInfoView(global.GetDefaultDb(), mcpEndpoint(c)))
}

// mcpEndpoint 生成 MCP 端点地址：优先 server.service_url，其次请求来源
func mcpEndpoint(c *gin.Context) string {
	base := ""
	if config.GlobalConfig != nil {
		base = strings.TrimSpace(config.GlobalConfig.Server.ServiceURL)
	}
	if base == "" {
		base = requestBaseURL(c)
	}
	if base == "" {
		return "/api/v1/mcp"
	}
	return strings.TrimRight(base, "/") + "/api/v1/mcp"
}

// ResetToken 生成新令牌；旧令牌立即失效。是否要求令牌由「需要访问令牌」开关单独控制
func (m *McpController) ResetToken(c *gin.Context) {
	settings := service.GetMCPSettings(global.GetDefaultDb())
	token, err := service.GenerateMCPToken()
	if err != nil {
		common.HandleBusinessError(c, err)
		return
	}
	settings.Token = token
	if err := service.SaveMCPSettings(global.GetDefaultDb(), settings); err != nil {
		common.HandleBusinessError(c, common.WrapError(common.ErrCodeDatabaseError, "保存 MCP 配置失败", err))
		return
	}
	common.Success(c, gin.H{
		"token":         token,
		"enabled":       settings.Enabled,
		"require_token": settings.RequireToken,
		"endpoint":      mcpEndpoint(c),
	})
}

// Toggle 启用或停用 MCP
func (m *McpController) Toggle(c *gin.Context) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	settings := service.GetMCPSettings(global.GetDefaultDb())
	settings.Enabled = req.Enabled
	// 要求令牌但尚未生成时不能启用，否则端点会对所有请求返回 401 且无法使用
	if req.Enabled && settings.RequireToken && settings.Token == "" {
		common.Error(c, "已开启「需要访问令牌」，请先生成令牌")
		return
	}
	if err := service.SaveMCPSettings(global.GetDefaultDb(), settings); err != nil {
		common.HandleBusinessError(c, common.WrapError(common.ErrCodeDatabaseError, "保存 MCP 配置失败", err))
		return
	}
	common.Success(c, gin.H{"enabled": settings.Enabled})
}

// SetAllowControl 开关「允许 AI 执行管理操作」：开启后 MCP 才会暴露重启 / 启动 / 停止 / 更新代码等工具
func (m *McpController) SetAllowControl(c *gin.Context) {
	var req struct {
		AllowControl bool `json:"allow_control"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	settings := service.GetMCPSettings(global.GetDefaultDb())
	settings.AllowControl = req.AllowControl
	if err := service.SaveMCPSettings(global.GetDefaultDb(), settings); err != nil {
		common.HandleBusinessError(c, common.WrapError(common.ErrCodeDatabaseError, "保存 MCP 配置失败", err))
		return
	}
	common.Success(c, gin.H{"allow_control": settings.AllowControl})
}

// SetRequireToken 开关「需要访问令牌」：开启后请求必须携带有效 Bearer 令牌
func (m *McpController) SetRequireToken(c *gin.Context) {
	var req struct {
		RequireToken bool `json:"require_token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.Error(c, "参数错误: "+err.Error())
		return
	}
	settings := service.GetMCPSettings(global.GetDefaultDb())
	if req.RequireToken && settings.Token == "" {
		common.Error(c, "请先生成访问令牌，再开启令牌校验")
		return
	}
	settings.RequireToken = req.RequireToken
	if err := service.SaveMCPSettings(global.GetDefaultDb(), settings); err != nil {
		common.HandleBusinessError(c, common.WrapError(common.ErrCodeDatabaseError, "保存 MCP 配置失败", err))
		return
	}
	common.Success(c, gin.H{"require_token": settings.RequireToken})
}
