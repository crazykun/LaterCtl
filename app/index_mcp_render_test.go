package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"later_ctl/app/config"
	"later_ctl/app/global"
)

// 首页必须渲染出顶部 MCP 按钮（位于操作日志与配置面板之间）
func TestIndexPageRendersMCPButton(t *testing.T) {
	config.GlobalConfig = &config.Config{}
	global.DatabaseClient = nil
	chdirRepoRoot(t)

	r := buildMainRouter()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, `id="mcp_btn"`) {
		t.Fatalf("index should render the MCP button, status=%d", w.Code)
	}
	// 顺序：操作日志 → MCP → 配置面板
	iLogs := strings.Index(body, `href="/logs"`)
	iMcp := strings.Index(body, `id="mcp_btn"`)
	iSettings := strings.Index(body, `href="/settings"`)
	if !(iLogs < iMcp && iMcp < iSettings) {
		t.Errorf("MCP button should sit between 操作日志 and 配置面板: logs=%d mcp=%d settings=%d", iLogs, iMcp, iSettings)
	}
	if !strings.Contains(body, "function openMcpDialog") || !strings.Contains(body, "mcpClientConfig") {
		t.Error("MCP dialog script missing from index page")
	}
	// 弹窗内的功能说明应列出全部工具
	for _, tool := range []string{"list_services", "get_service_status", "list_service_logs", "read_service_log", "search_service_code", "read_service_file"} {
		if !strings.Contains(body, "<code>"+tool+"</code>") {
			t.Errorf("MCP feature description should mention tool %s", tool)
		}
	}
	if !strings.Contains(body, "mcp-feature-note") {
		t.Error("MCP security boundary note missing from dialog")
	}
	// layui 只渲染 .layui-form 容器内的 switch；缺少该 class 时开关不会渲染、点击也不会触发事件
	if !strings.Contains(body, `class="mcp-dialog layui-form"`) {
		t.Error("MCP dialog container must carry layui-form class for switches to work")
	}
	// 管理操作开关及其接口调用必须存在；kill 不得作为 MCP 工具出现
	for _, want := range []string{"mcp_allow_control_switch", "mcp/allow-control", "mcpSetAllowControl"} {
		if !strings.Contains(body, want) {
			t.Errorf("MCP allow-control switch missing %s", want)
		}
	}
	for _, tool := range []string{"restart_service", "start_service", "stop_service", "update_service", "force_restart_service"} {
		if !strings.Contains(body, "<code>"+tool+"</code>") {
			t.Errorf("MCP feature description should mention control tool %s", tool)
		}
	}
	if strings.Contains(body, "<code>kill_service</code>") {
		t.Error("kill must not be documented as an MCP tool")
	}
	// 弹窗按页签拆分为「接入配置」「功能说明」，避免单页过长
	for _, want := range []string{`data-mcp-tab="setup"`, `data-mcp-tab="features"`, `data-mcp-panel="setup"`, `data-mcp-panel="features"`} {
		if !strings.Contains(body, want) {
			t.Errorf("MCP dialog tab markup missing %s", want)
		}
	}
}
