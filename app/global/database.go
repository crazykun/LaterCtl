package global

import (
	"fmt"
	"go_service/app/config"
	"time"

	"gorm.io/gorm"
)

var DatabaseClient map[string]*gorm.DB

// InitDatabase 初始化所有数据库连接，失败时返回错误而不是中断进程
func InitDatabase() error {
	databaseConfig := config.GlobalConfig.Database
	if len(databaseConfig) == 0 {
		return fmt.Errorf("未配置数据库")
	}

	clients := make(map[string]*gorm.DB, len(databaseConfig))
	closeClients := func() {
		for _, db := range clients {
			if sqlDB, err := db.DB(); err == nil {
				sqlDB.Close()
			}
		}
	}

	for k, v := range databaseConfig {
		// 初始化数据库客户端
		db, err := InitMysqlClient(v.Host, v.Port, v.User, v.Password, v.Name)
		if err != nil {
			closeClients()
			return fmt.Errorf("init mysql %s client failed: %v", k, err)
		}

		sqlDB, err := db.DB()
		if err != nil {
			closeClients()
			return fmt.Errorf("get mysql %s sqlDB failed: %v", k, err)
		}

		// 优化连接池配置
		if v.MaxIdle > 0 {
			sqlDB.SetMaxIdleConns(v.MaxIdle)
		} else {
			sqlDB.SetMaxIdleConns(10) // 默认最大空闲连接数
		}

		if v.MaxOpen > 0 {
			sqlDB.SetMaxOpenConns(v.MaxOpen)
		} else {
			sqlDB.SetMaxOpenConns(100) // 默认最大连接数
		}

		// 设置连接生存时间，避免长时间空闲连接被服务器关闭
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
		sqlDB.SetConnMaxIdleTime(10 * time.Minute)

		// 测试连接
		if err := sqlDB.Ping(); err != nil {
			sqlDB.Close()
			closeClients()
			return fmt.Errorf("database %s ping failed: %v", k, err)
		}

		clients[k] = db
		fmt.Printf("数据库 %s 连接成功\n", k)
	}

	DatabaseClient = clients
	return nil
}

// CheckDatabaseTables 检查默认数据库必需的数据表是否存在
func CheckDatabaseTables() error {
	db := GetDefaultDb()
	if db == nil {
		return fmt.Errorf("默认数据库未初始化")
	}
	for _, table := range []string{"ctl_service", "ctl_service_log"} {
		if !db.Migrator().HasTable(table) {
			return fmt.Errorf("数据表 %s 不存在，请先完成数据库初始化", table)
		}
	}
	return nil
}
