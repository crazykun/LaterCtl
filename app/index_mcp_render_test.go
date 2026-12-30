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
}
