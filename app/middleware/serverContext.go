package middleware

import (
	"later_ctl/app/global"

	"github.com/gin-gonic/gin"
)

func ServerContextHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		global.ServerContext = c
		c.Next()
	}
}
