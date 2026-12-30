package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"later_ctl/app/config"
	"later_ctl/app/global"
)

// 构建主路由并探测 MCP 端点：Gin 路由冲突会在注册时 panic，鉴权在无数据库时必须 fail-closed
func TestMainRouterRegistersMCPRoutes(t *testing.T) {
	config.GlobalConfig = &config.Config{}
	config.GlobalConfig.Server.Port = "10000"
	global.DatabaseClient = nil

	chdirRepoRoot(t)

	r := buildMainRouter()

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/mcp", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/v1/mcp = %d, want 405 (无状态服务不提供 SSE): %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/mcp", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("POST /api/v1/mcp without db = %d, want 401 (fail-closed): %s", w.Code, w.Body.String())
	}
	if www := w.Header().Get("WWW-Authenticate"); www == "" {
		t.Error("401 响应应携带 WWW-Authenticate 头")
	}
}

// chdirRepoRoot 模板与静态资源按仓库根目录相对路径加载，测试进程的工作目录是 app/。
// 同一进程内的多个测试共享工作目录，已切换时不再重复拼接。
func chdirRepoRoot(t *testing.T) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("获取工作目录失败: %v", err)
	}
	if filepath.Base(wd) != "app" {
		return
	}
	if err := os.Chdir(filepath.Join(wd, "..")); err != nil {
		t.Fatalf("切换到仓库根目录失败: %v", err)
	}
}
