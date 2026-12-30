package service

import (
	"encoding/json"
	"fmt"
	"strings"
)

// MCP Streamable HTTP 传输：单端点接收 JSON-RPC 2.0，无会话状态（stateless），
// 每个请求独立处理并以 application/json 返回，不使用 SSE。

const (
	MCPProtocolVersion  = "2025-06-18"
	mcpDefaultProtocol  = "2025-03-26" // 客户端未带 MCP-Protocol-Version 时的兼容版本
	MCPServerName       = "laterctl"
	MCPMethodInitialize = "initialize"
	MCPMethodToolsList  = "tools/list"
	MCPMethodToolsCall  = "tools/call"
	MCPMethodPing       = "ping"
)

// JSON-RPC 2.0 标准错误码
const (
	JSONRPCParseError     = -32700
	JSONRPCInvalidRequest = -32600
	JSONRPCMethodNotFound = -32601
	JSONRPCInvalidParams  = -32602
	JSONRPCInternalError  = -32603
)

// JSONRPCRequest JSON-RPC 2.0 请求（id 为 nil 表示通知）
type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// JSONRPCResponse JSON-RPC 2.0 响应
type JSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

// JSONRPCError JSON-RPC 2.0 错误对象
type JSONRPCError struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

func (e *JSONRPCError) Error() string {
	return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message)
}

// IsNotification 判断是否为通知（无 id）
func (r *JSONRPCRequest) IsNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// mcpError 构造 JSON-RPC 错误响应
func mcpError(id json.RawMessage, code int, message string, data interface{}) *JSONRPCResponse {
	return &JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &JSONRPCError{Code: code, Message: message, Data: data},
	}
}

// mcpResult 构造 JSON-RPC 成功响应
func mcpResult(id json.RawMessage, result interface{}) *JSONRPCResponse {
	return &JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

// NegotiateMCPProtocolVersion 根据客户端请求的协议版本协商服务端响应版本
// 未携带时按规范回退到 2025-03-26；不支持的版本返回 false
func NegotiateMCPProtocolVersion(requested string) (string, bool) {
	requested = strings.TrimSpace(requested)
	switch requested {
	case "":
		return mcpDefaultProtocol, true
	case "2025-03-26", "2025-06-18":
		return requested, true
	}
	return "", false
}

// MCPToolDefinition MCP tool 定义（JSON Schema 入参）
type MCPToolDefinition struct {
	Name        string                                           `json:"name"`
	Description string                                           `json:"description"`
	InputSchema map[string]interface{}                           `json:"inputSchema"`
	Handler     func(args map[string]interface{}) *MCPToolResult `json:"-"`
}

// MCPToolResult tools/call 的返回结果
type MCPToolResult struct {
	Content []MCPTextContent `json:"content"`
	IsError bool             `json:"isError"`
}

// MCPTextContent 文本内容块
type MCPTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// mcpText 构造文本结果
func mcpText(text string) *MCPToolResult {
	return &MCPToolResult{Content: []MCPTextContent{{Type: "text", Text: text}}}
}

// mcpErrorResult 构造 is_error=true 的工具级错误（协议层仍是 200）
func mcpErrorResult(message string) *MCPToolResult {
	return &MCPToolResult{Content: []MCPTextContent{{Type: "text", Text: message}}, IsError: true}
}

// mcpJSONResult 把任意结构序列化为文本结果（模型可直接读取）
func mcpJSONResult(v interface{}) *MCPToolResult {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return mcpErrorResult("序列化结果失败: " + err.Error())
	}
	return mcpText(string(data))
}
