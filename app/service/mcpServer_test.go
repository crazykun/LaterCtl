package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestNegotiateMCPProtocolVersion(t *testing.T) {
	cases := map[string][2]interface{}{
		"":           {mcpDefaultProtocol, true},
		"2025-03-26": {"2025-03-26", true},
		"2025-06-18": {"2025-06-18", true},
		"2024-11-05": {"", false},
		"garbage":    {"", false},
	}
	for input, want := range cases {
		got, ok := NegotiateMCPProtocolVersion(input)
		if got != want[0] || ok != want[1] {
			t.Errorf("NegotiateMCPProtocolVersion(%q) = (%q, %v), want (%v, %v)", input, got, ok, want[0], want[1])
		}
	}
}

func decodeRPC(t *testing.T, body []byte) map[string]interface{} {
	t.Helper()
	var out map[string]interface{}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("response is not JSON: %v\n%s", err, body)
	}
	return out
}

func TestMCPHandleInitialize(t *testing.T) {
	srv := NewMCPServer(nil)
	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	status, body := srv.Handle(context.Background(), []byte(req), "2025-06-18")
	if status != 200 {
		t.Fatalf("status = %d, want 200: %s", status, body)
	}
	out := decodeRPC(t, body)
	if out["jsonrpc"] != "2.0" || out["id"].(float64) != 1 {
		t.Errorf("bad envelope: %s", body)
	}
	result := out["result"].(map[string]interface{})
	if result["protocolVersion"] != "2025-06-18" {
		t.Errorf("protocolVersion = %v, want 2025-06-18", result["protocolVersion"])
	}
	if _, ok := result["capabilities"].(map[string]interface{})["tools"]; !ok {
		t.Error("capabilities.tools missing")
	}
	if result["serverInfo"].(map[string]interface{})["name"] == "" {
		t.Error("serverInfo.name missing")
	}
}

func TestMCPHandleProtocolVersionHeaderFallback(t *testing.T) {
	srv := NewMCPServer(nil)
	// 未带版本头时回退到 2025-03-26
	_, body := srv.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`), "")
	if got := decodeRPC(t, body)["result"].(map[string]interface{})["protocolVersion"]; got != mcpDefaultProtocol {
		t.Errorf("fallback protocolVersion = %v, want %s", got, mcpDefaultProtocol)
	}
	// 不支持的版本头 → 400
	status, body := srv.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`), "1999-01-01")
	if status != 400 {
		t.Fatalf("status = %d, want 400", status)
	}
	if decodeRPC(t, body)["error"].(map[string]interface{})["code"].(float64) != float64(JSONRPCInvalidRequest) {
		t.Errorf("expected -32600, got %s", body)
	}
}

func TestMCPHandleNotificationsAndPing(t *testing.T) {
	srv := NewMCPServer(nil)
	status, body := srv.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), "2025-06-18")
	if status != 202 || len(body) != 0 {
		t.Fatalf("notification should return 202 with empty body, got %d %q", status, body)
	}

	status, body = srv.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":2,"method":"ping"}`), "2025-06-18")
	if status != 200 {
		t.Fatalf("ping status = %d", status)
	}
	out := decodeRPC(t, body)
	if _, ok := out["result"]; !ok {
		t.Errorf("ping should return a result: %s", body)
	}
}

func TestMCPHandleErrors(t *testing.T) {
	srv := NewMCPServer(nil)
	// 解析失败
	status, body := srv.Handle(context.Background(), []byte(`{not json`), "")
	if status != 400 || decodeRPC(t, body)["error"].(map[string]interface{})["code"].(float64) != float64(JSONRPCParseError) {
		t.Errorf("parse error expected, got %d %s", status, body)
	}
	// jsonrpc 版本错误
	status, body = srv.Handle(context.Background(), []byte(`{"jsonrpc":"1.0","id":1,"method":"ping"}`), "")
	if status != 400 || decodeRPC(t, body)["error"].(map[string]interface{})["code"].(float64) != float64(JSONRPCInvalidRequest) {
		t.Errorf("invalid request expected, got %d %s", status, body)
	}
	// 未知方法 → -32601（HTTP 仍为 200，符合 JSON-RPC over HTTP 惯例）
	status, body = srv.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"resources/list"}`), "")
	if status != 200 || decodeRPC(t, body)["error"].(map[string]interface{})["code"].(float64) != float64(JSONRPCMethodNotFound) {
		t.Errorf("method not found expected, got %d %s", status, body)
	}
	// tools/call 缺少 name → -32602
	status, body = srv.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"arguments":{}}}`), "")
	if status != 200 || decodeRPC(t, body)["error"].(map[string]interface{})["code"].(float64) != float64(JSONRPCInvalidParams) {
		t.Errorf("invalid params expected, got %d %s", status, body)
	}
	// tools/call 未知工具 → isError=true（工具级错误，非协议错误）
	_, body = srv.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nope"}}`), "")
	result := decodeRPC(t, body)["result"].(map[string]interface{})
	if result["isError"] != true {
		t.Errorf("unknown tool should return isError=true, got %s", body)
	}
}

func TestMCPHandleToolsList(t *testing.T) {
	srv := NewMCPServer(nil)
	_, body := srv.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), "")
	tools := decodeRPC(t, body)["result"].(map[string]interface{})["tools"].([]interface{})
	if len(tools) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(tools))
	}
	names := map[string]bool{}
	for _, raw := range tools {
		tool := raw.(map[string]interface{})
		names[tool["name"].(string)] = true
		schema := tool["inputSchema"].(map[string]interface{})
		if schema["type"] != "object" {
			t.Errorf("tool %s inputSchema.type should be object", tool["name"])
		}
	}
	for _, want := range []string{"list_services", "get_service_status", "list_service_logs", "read_service_log", "search_service_code", "read_service_file"} {
		if !names[want] {
			t.Errorf("tool %s missing", want)
		}
	}
}

func TestMCPServerAuthenticateFailClosed(t *testing.T) {
	// db 为 nil（初始化模式）→ 一律拒绝
	if err := NewMCPServer(nil).Authenticate("Bearer anything"); err == nil {
		t.Fatal("expected auth failure when db is nil")
	}
}

func TestCheckMCPSettings(t *testing.T) {
	const token = "lctl_mcp_abcdefghijklmnop"
	// 未启用：无论是否带令牌一律拒绝
	if err := checkMCPSettings(MCPSettings{Enabled: false}, ""); err == nil {
		t.Error("disabled MCP must reject")
	}
	if err := checkMCPSettings(MCPSettings{Enabled: false, Token: token}, "Bearer "+token); err == nil {
		t.Error("disabled MCP must reject even with a valid token")
	}
	// 启用且不要求令牌（内网共用默认）：无 Authorization 也放行
	if err := checkMCPSettings(MCPSettings{Enabled: true}, ""); err != nil {
		t.Errorf("enabled without require_token should allow anonymous access, got %v", err)
	}
	// 已存有令牌但未开启校验（兼容旧配置）：仍放行，且带错令牌也不拒绝
	if err := checkMCPSettings(MCPSettings{Enabled: true, Token: token}, "Bearer wrong"); err != nil {
		t.Errorf("require_token=false should ignore the token header, got %v", err)
	}
	// 要求令牌：缺少 / 错误 / 正确
	secured := MCPSettings{Enabled: true, RequireToken: true, Token: token}
	if err := checkMCPSettings(secured, ""); err == nil {
		t.Error("require_token must reject missing token")
	}
	if err := checkMCPSettings(secured, "Bearer wrong"); err == nil {
		t.Error("require_token must reject wrong token")
	}
	if err := checkMCPSettings(secured, "bearer "+token); err != nil {
		t.Errorf("Bearer scheme should be case-insensitive, got %v", err)
	}
	if err := checkMCPSettings(secured, "Bearer "+token); err != nil {
		t.Errorf("valid token should pass, got %v", err)
	}
	// 要求令牌但尚未生成：拒绝
	if err := checkMCPSettings(MCPSettings{Enabled: true, RequireToken: true}, "Bearer "); err == nil {
		t.Error("require_token without a generated token must reject")
	}
}

func TestMCPTokenFormat(t *testing.T) {
	token, err := GenerateMCPToken()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, mcpTokenPrefix) || len(token) != len(mcpTokenPrefix)+48 {
		t.Errorf("unexpected token format: %q", token)
	}
	other, _ := GenerateMCPToken()
	if token == other {
		t.Error("tokens should be unique")
	}
}

func TestMCPReadBodyLimit(t *testing.T) {
	body, err := ReadMCPBody(strings.NewReader(`{"jsonrpc":"2.0"}`))
	if err != nil || len(body) == 0 {
		t.Fatalf("small body should pass: %v", err)
	}
	big := strings.NewReader(`{"x":"` + strings.Repeat("a", mcpMaxBodyBytes+10) + `"}`)
	if _, err := ReadMCPBody(big); err == nil {
		t.Fatal("oversized body should be rejected")
	}
}

func TestMCPRateLimit(t *testing.T) {
	srv := NewMCPServer(nil)
	for i := 0; i < mcpRatePerMinute; i++ {
		if !srv.AllowRate("1.2.3.4") {
			t.Fatalf("request %d should be allowed", i+1)
		}
	}
	if srv.AllowRate("1.2.3.4") {
		t.Error("request beyond limit should be rejected")
	}
	if !srv.AllowRate("5.6.7.8") {
		t.Error("other client should not be affected")
	}
}

func TestMCPErrorAndResultHelpers(t *testing.T) {
	r := mcpError(json.RawMessage(`7`), JSONRPCInternalError, "boom", "detail")
	if r.Error == nil || r.Error.Code != JSONRPCInternalError || string(r.ID) != "7" {
		t.Errorf("unexpected error response: %+v", r)
	}
	res := mcpText("hello")
	if len(res.Content) != 1 || res.Content[0].Type != "text" || res.IsError {
		t.Errorf("unexpected text result: %+v", res)
	}
	if !mcpErrorResult("bad").IsError {
		t.Error("mcpErrorResult should set IsError")
	}
}

// 管理工具默认不暴露：tools/list 看不到，直接调用也被拒绝
func TestMCPControlToolsHiddenByDefault(t *testing.T) {
	tools := NewMCPTools(nil)
	tools.controlEnabledFn = func() bool { return false }

	for _, def := range tools.Definitions() {
		if strings.HasPrefix(def.Name, "restart_") || strings.HasPrefix(def.Name, "start_") ||
			strings.HasPrefix(def.Name, "stop_") || strings.HasPrefix(def.Name, "update_") ||
			strings.HasPrefix(def.Name, "force_") {
			t.Errorf("control tool %s must not be listed when allow_control is off", def.Name)
		}
	}
	for _, name := range []string{"restart_service", "start_service", "stop_service", "update_service", "force_restart_service"} {
		res := tools.Call(context.Background(), name, map[string]interface{}{"service": "1"})
		if !res.IsError {
			t.Errorf("Call(%s) must be rejected when allow_control is off", name)
		}
	}
}

// 开启后管理工具出现，且强杀（kill）始终不暴露
func TestMCPControlToolsExposedWhenEnabled(t *testing.T) {
	tools := NewMCPTools(nil)
	tools.controlEnabledFn = func() bool { return true }

	names := map[string]bool{}
	for _, def := range tools.Definitions() {
		names[def.Name] = true
		if def.Description == "" || def.InputSchema["type"] != "object" {
			t.Errorf("tool %s has incomplete definition", def.Name)
		}
	}
	for _, want := range []string{"restart_service", "start_service", "stop_service", "update_service", "force_restart_service"} {
		if !names[want] {
			t.Errorf("control tool %s should be listed when enabled", want)
		}
	}
	for _, banned := range []string{"kill_service", "force_kill_service", "delete_service"} {
		if names[banned] {
			t.Errorf("destructive tool %s must never be exposed", banned)
		}
	}
	// 管理工具的说明必须要求 AI 先确认
	for _, def := range tools.Definitions() {
		if strings.HasSuffix(def.Name, "_service") && !strings.Contains(def.Description, "确认") {
			t.Errorf("control tool %s should instruct the model to confirm first", def.Name)
		}
	}
}
