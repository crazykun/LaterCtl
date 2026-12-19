package global

import (
	"flag"
	"os"

	"later_ctl/app/config"
)

var ConfigFile string
var AppPath string

// 从config目录中读取yaml环境配置
func InitConfig() {
	AppPath, _ = os.Getwd()

	// 从启动命令里面读取-c参数指定的配置文件
	// go run main.go -c config.yml
	flag.StringVar(&ConfigFile, "c", "config.yml", "specify config file")
	flag.Parse()

	// 未显式指定 -c 时，优先使用服务器本地配置 dev.yml（该文件不纳入 Git）
	explicitConfig := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "c" {
			explicitConfig = true
		}
	})
	if !explicitConfig {
		if _, err := os.Stat("dev.yml"); err == nil {
			ConfigFile = "dev.yml"
		}
	}

	config.InitConfig(ConfigFile)
}
