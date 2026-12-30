package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"later_ctl/app/config"

	"gorm.io/gorm"
)

// MCP Server：Streamable HTTP 无状态端点。令牌存 ctl_config(mcp)，未配置时拒绝一切请求（fail-closed）。

const (
	configKeyMCP     = "mcp"
	mcpTokenPrefix   = "lctl_mcp_"
	mcpMaxBodyBytes  = 1 << 20 // 1MB：JSON-RPC 请求体上限
	mcpRatePerMinute = 60      // 每个来源 IP 每分钟请求上限
)

// MCPSettings MCP 配置（存 ctl_config）
type MCPSettings struct {
	Enabled bool `json:"enabled"`
	// RequireToken 是否要求 Bearer 令牌。内网共用场景默认关闭：MCP 启用后凭地址即可访问；
	// 端点可能暴露到不可信网络时应开启
	RequireToken bool `json:"require_token"`
	// AllowControl 是否允许 AI 执行管理操作（重启 / 启动 / 停止 / 更新代码）。
	// 默认关闭：开启后管理工具才会出现在 tools/list 中
	AllowControl bool   `json:"allow_control"`
	Token        string `json:"token"`
}

// MCPServer 处理 MCP JSON-RPC 请求
type MCPServer struct {
	db    *gorm.DB
	tools *MCPTools

	rateMu    sync.Mutex
	rateTable map[string]*mcpRateBucket
}

type mcpRateBucket struct {
	count   int
	resetAt time.Time
}

// NewMCPServer 创建 MCP Server；db 为 nil 时（初始化模式）端点不可用
func NewMCPServer(db *gorm.DB) *MCPServer {
	return &MCPServer{
		db:        db,
		tools:     NewMCPTools(db),
		rateTable: make(map[string]*mcpRateBucket),
	}
}

// MCPServerInfo 对外暴露的连接信息（令牌仅在生成时返回一次完整值）
type MCPServerInfo struct {
	Enabled      bool   `json:"enabled"`
	RequireToken bool   `json:"require_token"`
	AllowControl bool   `json:"allow_control"`
	TokenSet     bool   `json:"token_set"`
	TokenHint    string `json:"token_hint"`
	Endpoint     string `json:"endpoint"`
}

// GetMCPSettings 读取 MCP 配置，未初始化时返回禁用状态
func GetMCPSettings(db *gorm.DB) MCPSettings {
	var settings MCPSettings
	if db == nil {
		return settings
	}
	found, err := getConfigValue(db, configKeyMCP, &settings)
	if err != nil || !found {
		return MCPSettings{}
	}
	return settings
}

// SaveMCPSettings 持久化 MCP 配置
func SaveMCPSettings(db *gorm.DB, settings MCPSettings) error {
	if db == nil {
		return errors.New("数据库未初始化")
	}
	return saveConfigValue(db, configKeyMCP, settings, "MCP 访问配置")
}

// GenerateMCPToken 生成新的随机访问令牌
func GenerateMCPToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return mcpTokenPrefix + hex.EncodeToString(buf), nil
}

// MCPServerInfoView 返回给前端的 MCP 状态
func MCPServerInfoView(db *gorm.DB, endpoint string) MCPServerInfo {
	settings := GetMCPSettings(db)
	return MCPServerInfo{
		Enabled:      settings.Enabled,
		RequireToken: settings.RequireToken,
		AllowControl: settings.AllowControl,
		TokenSet:     settings.Token != "",
		TokenHint:    tokenHint(settings.Token),
		Endpoint:     endpoint,
	}
}

func tokenHint(token string) string {
	if len(token) < 8 {
		return ""
	}
	return token[:8] + "…" + token[len(token)-4:]
}

// Authenticate 校验请求是否允许访问 MCP：
// 未启用一律拒绝；启用后默认不要求令牌，仅在开启「需要访问令牌」时校验 Bearer token
func (s *MCPServer) Authenticate(authorization string) error {
	if s.db == nil {
		return errors.New("MCP 未启用：数据库未初始化")
	}
	return checkMCPSettings(GetMCPSettings(s.db), authorization)
}

// checkMCPSettings 纯函数形式的鉴权判断，便于不依赖数据库测试
func checkMCPSettings(settings MCPSettings, authorization string) error {
	if !settings.Enabled {
		return errors.New("MCP 未启用")
	}
	if !settings.RequireToken {
		return nil
	}
	if settings.Token == "" {
		return errors.New("已要求访问令牌，但尚未生成令牌")
	}
	const prefix = "Bearer "
	if len(authorization) <= len(prefix) || !strings.EqualFold(authorization[:len(prefix)], prefix) {
		return errors.New("缺少 Bearer 令牌")
	}
	token := strings.TrimSpace(authorization[len(prefix):])
	if subtle.ConstantTimeCompare([]byte(token), []byte(settings.Token)) != 1 {
		return errors.New("令牌无效")
	}
	return nil
}

// Handle 处理一次 MCP 请求（已通过鉴权）。返回 HTTP 状态码与响应体
func (s *MCPServer) Handle(ctx context.Context, body []byte, protocolVersion string) (int, []byte) {
	version, ok := NegotiateMCPProtocolVersion(protocolVersion)
	if !ok {
		resp := mcpError(nil, JSONRPCInvalidRequest, "不支持的 MCP 协议版本: "+protocolVersion, nil)
		return 400, mustJSON(resp)
	}

	var req JSONRPCRequest
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		return 400, mustJSON(mcpError(nil, JSONRPCParseError, "解析 JSON 失败", err.Error()))
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return 400, mustJSON(mcpError(req.ID, JSONRPCInvalidRequest, "无效的 JSON-RPC 请求", nil))
	}

	// 通知：接受后返回 202 无响应体
	if req.IsNotification() {
		return 202, nil
	}

	switch req.Method {
	case MCPMethodInitialize:
		return 200, mustJSON(mcpResult(req.ID, s.initializeResult(version)))
	case MCPMethodPing:
		return 200, mustJSON(mcpResult(req.ID, map[string]interface{}{}))
	case MCPMethodToolsList:
		defs := s.tools.Definitions()
		tools := make([]map[string]interface{}, 0, len(defs))
		for _, def := range defs {
			tools = append(tools, map[string]interface{}{
				"name":        def.Name,
				"description": def.Description,
				"inputSchema": def.InputSchema,
			})
		}
		return 200, mustJSON(mcpResult(req.ID, map[string]interface{}{"tools": tools}))
	case MCPMethodToolsCall:
		return 200, mustJSON(s.callTool(ctx, req))
	default:
		return 200, mustJSON(mcpError(req.ID, JSONRPCMethodNotFound, "不支持的方法: "+req.Method, nil))
	}
}

func (s *MCPServer) initializeResult(version string) map[string]interface{} {
	name, appVersion := MCPServerName, "1.0.0"
	if config.GlobalConfig != nil {
		if v := strings.TrimSpace(config.GlobalConfig.App.Name); v != "" {
			name = v
		}
		if v := strings.TrimSpace(config.GlobalConfig.App.Version); v != "" {
			appVersion = v
		}
	}
	return map[string]interface{}{
		"protocolVersion": version,
		"capabilities":    map[string]interface{}{"tools": map[string]interface{}{"listChanged": false}},
		"serverInfo": map[string]interface{}{
			"name":    name,
			"title":   "LaterCtl 服务管理",
			"version": appVersion,
		},
		"instructions": "LaterCtl 服务管理 MCP。使用 list_services 获取服务 id/name，再用 list_service_logs 发现运行日志文件，read_service_log 读取日志尾部（支持 keyword 过滤）。get_service_status 查看服务状态与操作历史。search_service_code 在服务代码中全文搜索（正则），read_service_file 读取代码文件片段查看上下文。若提供了 restart_service / start_service / stop_service / update_service 等管理工具，它们会改变服务运行状态，调用前必须先向用户确认。",
	}
}

func (s *MCPServer) callTool(ctx context.Context, req JSONRPCRequest) *JSONRPCResponse {
	var params struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return mcpError(req.ID, JSONRPCInvalidParams, "参数格式错误", err.Error())
		}
	}
	if params.Name == "" {
		return mcpError(req.ID, JSONRPCInvalidParams, "缺少工具名称 name", nil)
	}
	result := s.tools.Call(ctx, params.Name, params.Arguments)
	return mcpResult(req.ID, result)
}

// AllowRate 简单固定窗口限流（按来源 IP）
func (s *MCPServer) AllowRate(key string) bool {
	now := time.Now()
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	bucket, ok := s.rateTable[key]
	if !ok || now.After(bucket.resetAt) {
		s.rateTable[key] = &mcpRateBucket{count: 1, resetAt: now.Add(time.Minute)}
		if len(s.rateTable) > 1000 {
			s.rateTable = make(map[string]*mcpRateBucket)
		}
		return true
	}
	if bucket.count >= mcpRatePerMinute {
		return false
	}
	bucket.count++
	return true
}

func mustJSON(v interface{}) []byte {
	data, _ := json.Marshal(v)
	return data
}

// ReadMCPBody 读取并限制请求体大小
func ReadMCPBody(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, mcpMaxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > mcpMaxBodyBytes {
		return nil, errors.New("请求体过大")
	}
	return body, nil
}
