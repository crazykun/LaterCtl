package service

import (
	"context"
	"database/sql"
	"fmt"
	"later_ctl/app/common"
	"later_ctl/app/config"
	"later_ctl/app/global"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
)

var databaseNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

const createServiceTableSQL = "CREATE TABLE IF NOT EXISTS `ctl_service` (" +
	"`id` int(11) NOT NULL AUTO_INCREMENT," +
	"`name` varchar(255) NOT NULL DEFAULT '' COMMENT '英文标识名称'," +
	"`title` varchar(255) NOT NULL DEFAULT '' COMMENT '名称'," +
	"`dir` varchar(255) NOT NULL DEFAULT '' COMMENT '目录'," +
	"`cmd_start` varchar(500) NOT NULL DEFAULT '' COMMENT '启动脚本'," +
	"`cmd_stop` varchar(500) NOT NULL DEFAULT '' COMMENT '关闭脚本'," +
	"`cmd_restart` varchar(500) NOT NULL DEFAULT '' COMMENT '重启脚本'," +
	"`pre_restart_cmd` varchar(500) DEFAULT '' COMMENT '更新代码后、重启服务前执行的脚本'," +
	"`port` int(11) NOT NULL DEFAULT 0 COMMENT '端口'," +
	"`health_check_url` varchar(500) DEFAULT '' COMMENT '健康检查URL'," +
	"`auto_restart` tinyint(1) DEFAULT 0 COMMENT '是否自动重启'," +
	"`notify_enabled` tinyint(1) NOT NULL DEFAULT 1 COMMENT '是否发送更新通知'," +
	"`status` tinyint(1) NOT NULL DEFAULT 1 COMMENT '记录状态: 1正常 0已删除'," +
	"`max_restart_count` int(11) DEFAULT 3 COMMENT '最大重启次数'," +
	"`restart_interval` int(11) DEFAULT 30 COMMENT '重启间隔(秒)'," +
	"`remark` varchar(500) NOT NULL DEFAULT '' COMMENT '备注'," +
	"`webhook_token` varchar(100) NOT NULL DEFAULT '' COMMENT 'Webhook访问令牌'," +
	"`webhook_branch` varchar(100) NOT NULL DEFAULT 'dev' COMMENT 'Webhook允许分支'," +
	"`notify_urls` text COMMENT '通知机器人地址(每行一个)'," +
	"`created_at` datetime NOT NULL DEFAULT current_timestamp() COMMENT '添加时间'," +
	"`updated_at` datetime NOT NULL DEFAULT current_timestamp() ON UPDATE current_timestamp() COMMENT '修改时间'," +
	"PRIMARY KEY (`id`)" +
	") ENGINE=InnoDB DEFAULT CHARSET=utf8mb3"

const createServiceLogTableSQL = "CREATE TABLE IF NOT EXISTS `ctl_service_log` (" +
	"`id` bigint(20) NOT NULL AUTO_INCREMENT," +
	"`service_id` bigint(20) NOT NULL COMMENT '服务ID'," +
	"`operation` varchar(50) NOT NULL COMMENT '操作类型'," +
	"`status` varchar(20) NOT NULL COMMENT '操作状态'," +
	"`output` text COMMENT '操作输出'," +
	"`error` text COMMENT '错误信息'," +
	"`duration` bigint(20) DEFAULT 0 COMMENT '执行时长(毫秒)'," +
	"`created_at` datetime NOT NULL DEFAULT current_timestamp() COMMENT '创建时间'," +
	"PRIMARY KEY (`id`)," +
	"KEY `idx_service_id` (`service_id`)," +
	"KEY `idx_operation` (`operation`)," +
	"KEY `idx_status` (`status`)," +
	"KEY `idx_created_at` (`created_at`)" +
	") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='服务操作日志表'"

// InitDatabaseRequest 数据库初始化请求
type InitDatabaseRequest struct {
	Host     string `json:"host" binding:"required"`
	Port     int    `json:"port" binding:"required,min=1,max=65535"`
	User     string `json:"user" binding:"required"`
	Password string `json:"password"`
	Name     string `json:"name" binding:"required"`
}

// InitService 数据库初始化服务
type InitService struct {
	mu            sync.Mutex
	onInitialized func()
}

func NewInitService(onInitialized func()) *InitService {
	return &InitService{onInitialized: onInitialized}
}

// Status 返回初始化页面使用的当前数据库配置（不包含密码）
func (s *InitService) Status() map[string]interface{} {
	cfg := config.GlobalConfig.Database["default"]
	return map[string]interface{}{
		"host": cfg.Host,
		"port": cfg.Port,
		"user": cfg.User,
		"name": cfg.Name,
	}
}

// TestConnection 测试MySQL连接是否可用
func (s *InitService) TestConnection(ctx context.Context, req *InitDatabaseRequest) error {
	req.normalize()
	if err := validateInitRequest(req); err != nil {
		return common.NewBusinessError(common.ErrCodeInvalidParam, err.Error())
	}

	db, err := sql.Open("mysql", buildMySQLDSN(req, ""))
	if err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "创建数据库连接失败", err)
	}
	defer db.Close()

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "连接MySQL失败", err)
	}
	return nil
}

// Initialize 创建数据库和数据表、保存配置并初始化全局数据库连接
func (s *InitService) Initialize(ctx context.Context, req *InitDatabaseRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	req.normalize()
	if err := validateInitRequest(req); err != nil {
		return common.NewBusinessError(common.ErrCodeInvalidParam, err.Error())
	}

	if err := s.createDatabaseAndTables(ctx, req); err != nil {
		return err
	}

	dbCfg := config.DatabaseConfig{}
	if existing, err := config.GetDatabaseConfig("default"); err == nil && existing != nil {
		dbCfg = *existing
	}
	dbCfg.Host = req.Host
	dbCfg.Port = req.Port
	dbCfg.User = req.User
	dbCfg.Password = req.Password
	dbCfg.Name = req.Name
	if dbCfg.MaxIdle <= 0 {
		dbCfg.MaxIdle = 10
	}
	if dbCfg.MaxOpen <= 0 {
		dbCfg.MaxOpen = 100
	}

	if err := config.UpdateDatabaseConfig(dbCfg); err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "保存数据库配置失败", err)
	}

	if err := global.InitDatabase(); err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "初始化数据库连接失败", err)
	}

	if s.onInitialized != nil {
		s.onInitialized()
	}
	return nil
}

// createDatabaseAndTables 创建数据库并初始化数据表
func (s *InitService) createDatabaseAndTables(ctx context.Context, req *InitDatabaseRequest) error {
	adminDB, err := sql.Open("mysql", buildMySQLDSN(req, ""))
	if err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "创建数据库连接失败", err)
	}
	defer adminDB.Close()

	opCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := adminDB.PingContext(opCtx); err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "连接MySQL失败", err)
	}

	createDatabaseSQL := fmt.Sprintf(
		"CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
		req.Name,
	)
	if _, err := adminDB.ExecContext(opCtx, createDatabaseSQL); err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "创建数据库失败", err)
	}

	targetDB, err := sql.Open("mysql", buildMySQLDSN(req, req.Name))
	if err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "创建数据库连接失败", err)
	}
	defer targetDB.Close()

	targetCtx, targetCancel := context.WithTimeout(ctx, 30*time.Second)
	defer targetCancel()
	if err := targetDB.PingContext(targetCtx); err != nil {
		return common.WrapError(common.ErrCodeDatabaseError, "连接目标数据库失败", err)
	}

	for _, stmt := range []string{createServiceTableSQL, createServiceLogTableSQL, createConfigTableSQL} {
		if _, err := targetDB.ExecContext(targetCtx, stmt); err != nil {
			return common.WrapError(common.ErrCodeDatabaseError, "初始化数据表失败", err)
		}
	}
	return nil
}

func (r *InitDatabaseRequest) normalize() {
	r.Host = strings.TrimSpace(r.Host)
	r.User = strings.TrimSpace(r.User)
	r.Name = strings.TrimSpace(r.Name)
}

func validateInitRequest(req *InitDatabaseRequest) error {
	if req.Host == "" {
		return fmt.Errorf("数据库主机不能为空")
	}
	if req.Port <= 0 || req.Port > 65535 {
		return fmt.Errorf("数据库端口必须在1-65535之间")
	}
	if req.User == "" {
		return fmt.Errorf("数据库用户名不能为空")
	}
	if req.Name == "" {
		return fmt.Errorf("数据库名不能为空")
	}
	if !databaseNamePattern.MatchString(req.Name) {
		return fmt.Errorf("数据库名只能包含字母、数字和下划线")
	}
	return nil
}

func buildMySQLDSN(req *InitDatabaseRequest, dbName string) string {
	cfg := mysqldriver.NewConfig()
	cfg.User = req.User
	cfg.Passwd = req.Password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(req.Host, strconv.Itoa(req.Port))
	cfg.DBName = dbName
	cfg.ParseTime = true
	cfg.Loc = time.Local
	cfg.Timeout = 5 * time.Second
	cfg.ReadTimeout = 15 * time.Second
	cfg.WriteTimeout = 15 * time.Second
	cfg.Params = map[string]string{"charset": "utf8mb4"}
	return cfg.FormatDSN()
}
