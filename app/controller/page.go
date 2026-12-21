package controller

import (
	"later_ctl/app/config"
	"strings"

	"github.com/gin-gonic/gin"
)

// pageData 页面模板公共数据：应用名称用于浏览器标题与首页标识
func pageData() gin.H {
	return gin.H{"appName": appDisplayName()}
}

// appDisplayName 返回配置的应用名称（app.name），未配置时为空
func appDisplayName() string {
	if config.GlobalConfig == nil {
		return ""
	}
	return strings.TrimSpace(config.GlobalConfig.App.Name)
}
