package app

import (
	"fmt"
	"later_ctl/app/config"
	"later_ctl/app/controller"
	"later_ctl/app/global"
	"later_ctl/app/middleware"
	"later_ctl/app/service"
	"log"
	"net"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
)

// handlerSwitcher 支持在初始化完成后无重启切换路由
type handlerSwitcher struct {
	mu      sync.RWMutex
	handler http.Handler
}

func (s *handlerSwitcher) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	h := s.handler
	s.mu.RUnlock()
	if h == nil {
		http.NotFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
}

func (s *handlerSwitcher) Set(h http.Handler) {
	s.mu.Lock()
	s.handler = h
	s.mu.Unlock()
}

func RunHttp() {
	global.InitConfig()

	var startupErr error
	if err := global.InitDatabase(); err != nil {
		startupErr = err
	} else if err := global.CheckDatabaseTables(); err != nil {
		startupErr = err
	} else {
		applyDatabaseRuntimeConfig()
	}

	// 设置Gin模式
	if config.GlobalConfig.App.Mode == "release" {
		gin.SetMode(gin.ReleaseMode)
	}

	host := config.GlobalConfig.Server.Host
	if host == "" {
		host = "0.0.0.0"
	}
	addr := net.JoinHostPort(host, config.GlobalConfig.Server.Port)

	var handler http.Handler
	if startupErr == nil {
		handler = buildMainRouter()
		log.Printf("服务管理工具启动成功，访问地址: http://%s", addr)
	} else {
		log.Printf("数据库未就绪: %v，进入初始化模式，访问地址: http://%s", startupErr, addr)
		switcher := &handlerSwitcher{}
		initService := service.NewInitService(func() {
			applyDatabaseRuntimeConfig()
			switcher.Set(buildMainRouter())
			log.Printf("数据库初始化完成，已切换到正常模式")
		})
		switcher.Set(buildInitRouter(controller.NewInitController(initService)))
		handler = switcher
	}

	if err := http.ListenAndServe(addr, handler); err != nil {
		log.Fatalf("启动HTTP服务失败: %v", err)
	}
}

// applyDatabaseRuntimeConfig 从数据库加载关键配置，并在配置文件热加载后重新应用数据库配置
func applyDatabaseRuntimeConfig() {
	db := global.GetDefaultDb()
	if db == nil || config.GlobalConfig == nil {
		return
	}
	if err := service.LoadRuntimeConfigFromDB(db); err != nil {
		log.Printf("从数据库加载配置失败，继续使用配置文件配置: %v", err)
	}
	config.RegisterReloadHook(func(cfg *config.Config) {
		if err := service.ApplyDatabaseConfig(global.GetDefaultDb(), cfg); err != nil {
			log.Printf("配置文件变更后应用数据库配置失败: %v", err)
		}
	})
}

// newBaseRouter 创建带通用中间件的基础路由
func newBaseRouter() *gin.Engine {
	r := gin.New()

	r.Use(gin.Recovery())
	r.Use(middleware.ExceptErr())
	r.Use(middleware.HttpInterceptor())
	r.Use(middleware.Cors())
	r.Use(middleware.ServerContextHandler())
	r.Use(middleware.Logger())

	// 日志
	r.Use(gin.LoggerWithFormatter(func(param gin.LogFormatterParams) string {
		return fmt.Sprintf("[GIN] %s | %3d | %13v | %15s | %-7s  %s\n",
			param.TimeStamp.Format("2006-01-02 15:04:05"),
			param.StatusCode,
			param.Latency,
			param.ClientIP,
			param.Method,
			param.Path,
		)
	}))

	// 静态文件和模板
	r.Static("/static", "./static")
	r.LoadHTMLGlob("template/*")
	return r
}

// buildInitRouter 首次启动数据库未就绪时的初始化路由
func buildInitRouter(initController *controller.InitController) *gin.Engine {
	r := newBaseRouter()

	r.GET("/", initController.Index)

	api := r.Group("/api/v1")
	{
		api.GET("/init/status", initController.Status)
		api.POST("/init/test", initController.Test)
		api.POST("/init", initController.Initialize)
	}

	// 数据库未初始化时也允许进入配置面板修改配置
	registerSettingsRoutes(r, api, controller.NewSettingsController())

	return r
}

// registerSettingsRoutes 注册配置面板页面与接口
func registerSettingsRoutes(r *gin.Engine, api *gin.RouterGroup, settingsController *controller.SettingsController) {
	r.GET("/settings", settingsController.Index)

	api.GET("/settings", settingsController.Get)
	api.GET("/settings/templates", settingsController.GetTemplates)
	api.POST("/settings/basic", settingsController.SaveBasic)
	api.POST("/settings/database", settingsController.SaveDatabase)
	api.POST("/settings/notify", settingsController.SaveNotify)
	api.POST("/settings/notify/test", settingsController.TestNotify)
	api.POST("/settings/templates", settingsController.SaveTemplates)
}

// buildMainRouter 正常模式路由
func buildMainRouter() *gin.Engine {
	r := newBaseRouter()

	// 首页
	r.GET("/", controller.NewServiceController().Index)
	logController := controller.NewLogController()
	r.GET("/logs", logController.Index)

	// API路由组
	api := r.Group("/api/v1")
	{
		api.GET("/logs", logController.List)
		// 系统信息
		api.GET("/system/info", controller.NewSystemController().Info)
		// 服务管理
		services := api.Group("/service")
		{
			serviceController := controller.NewServiceController()
			services.POST("/add", serviceController.Add)
			services.GET("/findById/:id", serviceController.FindById)
			services.GET("/findByName/:key", serviceController.FindByName)
			services.POST("/delete/:id", serviceController.DeleteById)
			services.GET("/all", serviceController.FindAll)
			services.GET("/dirs", serviceController.ListDirectories)
			services.GET("/detect", serviceController.DetectProject)
			services.POST("/script", serviceController.GenerateStartScript)
			services.GET("/logs/:id", serviceController.Logs)
			services.POST("/update", serviceController.Update)
		}

		// 服务操作
		cmd := api.Group("/cmd")
		{
			cmdController := controller.NewCmdController()
			cmd.POST("/start/:id", cmdController.Start)
			cmd.POST("/stop/:id", cmdController.Stop)
			cmd.POST("/restart/:id", cmdController.Restart)
			cmd.POST("/force-restart/:id", cmdController.ForcedRestart)
			cmd.POST("/kill/:id", cmdController.Kill)
			cmd.POST("/update/:id", cmdController.Update)
			cmd.POST("/force-update/:id", cmdController.ForceUpdate)
		}

		// 批量操作
		batch := api.Group("/batch")
		{
			batchController := controller.NewBatchController()
			batch.POST("/operation", batchController.BatchOperation)
			batch.POST("/start-all", batchController.StartAll)
			batch.POST("/stop-all", batchController.StopAll)
		}

		// 项目 Webhook（兼容 GitLab / GitHub）
		webhook := api.Group("/webhook")
		{
			webhookController := controller.NewWebhookController()
			webhook.POST("/service/:id/:token", webhookController.Service)
			webhook.POST("/service/:id/:token/test", webhookController.Test)
		}

		// MCP（Streamable HTTP，只读日志查询）；管理接口供首页 MCP 弹窗使用
		mcpController := controller.NewMcpController()
		api.Any("/mcp", mcpController.Serve)
		api.GET("/mcp/info", mcpController.Info)
		api.POST("/mcp/token", mcpController.ResetToken)
		api.POST("/mcp/toggle", mcpController.Toggle)
		api.POST("/mcp/require-token", mcpController.SetRequireToken)
		api.POST("/mcp/allow-control", mcpController.SetAllowControl)
	}

	registerSettingsRoutes(r, api, controller.NewSettingsController())

	return r
}
