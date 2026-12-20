package middleware

import (
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// CorsMiddleware 跨域中间件（白名单模式）
//
// [FIX-04] 历史实现把任意 Origin 原样回写（Access-Control-Allow-Origin: <请求方 Origin>），
// 同时对非 "null" 来源下发 Access-Control-Allow-Credentials: true。
// 该组合等价于「任意站点均可携带用户凭证跨域读取本系统响应」，
// 可被用于跨站读取已登录用户的敏感数据。
//
// 现改为**显式白名单**：
//   - 白名单来源：环境变量 CORS_ALLOWED_ORIGINS（逗号分隔），默认仅允许本机回环地址；
//   - 非白名单来源：不返回任何 Access-Control-Allow-* 响应头（浏览器自然阻断）；
//   - 仅当白名单显式包含 "*" 时才允许任意来源，且此时**绝不**下发 Allow-Credentials；
//   - 允许携带凭据（Allow-Credentials: true）仅对白名单内的具体来源下发。
func CorsMiddleware() gin.HandlerFunc {
	allowed := parseAllowedOrigins(os.Getenv("CORS_ALLOWED_ORIGINS"))

	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")

		// 允许任意来源的通配模式（需显式配置，且禁用凭据）
		wildcard := allowed["*"]

		if origin != "" && (allowed[origin] || wildcard) {
			if wildcard && !allowed[origin] {
				// 通配模式：回写 "*"，且不携带凭据
				c.Header("Access-Control-Allow-Origin", "*")
			} else {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Access-Control-Allow-Credentials", "true")
				c.Header("Vary", "Origin")
			}
			c.Header("Access-Control-Allow-Methods", "POST, GET, OPTIONS, PUT, DELETE, PATCH")
			c.Header("Access-Control-Allow-Headers", "Origin, Content-Type, Accept, Authorization, X-Device-Id, X-Requested-With")
			c.Header("Access-Control-Expose-Headers", "Content-Length, Content-Type")
			c.Header("Access-Control-Max-Age", "600")
		}

		// 放行 OPTIONS 预检请求
		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// parseAllowedOrigins 解析 CORS_ALLOWED_ORIGINS 白名单。
// 未配置时默认仅放行本机回环来源（开发/演示用），且绝不隐式放开任意来源。
func parseAllowedOrigins(raw string) map[string]bool {
	allowed := map[string]bool{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		// 默认白名单：仅本机回环
		for _, o := range []string{
			"http://127.0.0.1:8080",
			"http://localhost:8080",
			"http://127.0.0.1:5173",
			"http://localhost:5173",
		} {
			allowed[o] = true
		}
		return allowed
	}
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		allowed[item] = true
	}
	return allowed
}
