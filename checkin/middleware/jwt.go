package middleware

import (
	"checkin-go/global"
	"checkin-go/security"
	"checkin-go/utils"
	"context"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// JWTAuthMiddleware 基础认证拦截器
//
// [FIX-01] 已彻底移除「带外物理免检钥匙」认证绕过。
// 历史实现允许请求方通过 ?secure_key= / X-Secure-Key 头携带硬编码测试密钥，
// 直接跳过 Token 校验与黑名单检查并被授予 SUPERADMIN 身份。现已删除该路径。
// [FIX-02] 不再使用任何硬编码签名密钥兜底；密钥缺失时一律拒绝请求（fail-closed）。
func JWTAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		var tokenStr string

		authHeader := c.GetHeader("Authorization")
		if authHeader != "" && strings.HasPrefix(authHeader, "Bearer ") {
			tokenStr = authHeader[7:]
		} else {
			tokenStr = c.Query("token")
		}

		// 将 common.Error 替换为明确的 401 状态码下发，以激活前端的统一退出逻辑
		if tokenStr == "" {
			c.JSON(401, gin.H{"code": 401, "msg": "未检测到安全凭证，请重新登录"})
			c.Abort()
			return
		}

		secret := global.Config.JWT.Secret
		// [FIX-02] 安全失败（fail-closed）：签名密钥缺失时不得回退到任何内置常量，
		// 否则攻击者可用已知密钥自签任意角色（含 SUPERADMIN）的 JWT。
		if secret == "" {
			c.JSON(500, gin.H{"code": 500, "msg": "服务端签名密钥未配置，已拒绝一切鉴权请求"})
			c.Abort()
			return
		}

		// 使用经典的 HS256 方式解析 Token
		token, err := jwt.ParseWithClaims(tokenStr, &utils.CustomClaims{}, func(token *jwt.Token) (interface{}, error) {
			return []byte(secret), nil
		})

		if err != nil || !token.Valid {
			c.JSON(401, gin.H{"code": 401, "msg": "登录凭证已失效，请重新登录"})
			c.Abort()
			return
		}

		claims, ok := token.Claims.(*utils.CustomClaims)
		if !ok {
			c.JSON(401, gin.H{"code": 401, "msg": "凭证载荷解析异常"})
			c.Abort()
			return
		}

		ctx := context.Background()

		// 黑名单风控逻辑 (保留)
		banUserKey := fmt.Sprintf("ban_user:%d", claims.UserID)
		banStatusKey := fmt.Sprintf("ban_status:%d", claims.UserID)

		reason, err1 := global.Redis.Get(ctx, banUserKey).Result()
		_, err2 := global.Redis.Get(ctx, banStatusKey).Result()

		if err1 == nil || err2 == nil {
			if reason == "" {
				reason = "严重违规，已封号处理"
			}
			c.AbortWithStatusJSON(403, gin.H{
				"code": 403,
				"msg":  fmt.Sprintf("您的账号已被管理员封禁，拒绝访问。原因：%s", reason),
			})
			return
		}

		// 强踢下线检测（SuperAdmin 踢下线子管理员时写入此键）
		kickKey := fmt.Sprintf("kick_user:%d", claims.UserID)
		if _, err := global.Redis.Get(ctx, kickKey).Result(); err == nil {
			c.AbortWithStatusJSON(401, gin.H{"code": 401, "msg": "您已被强制下线，请重新登录"})
			return
		}

		// 设备指纹与挤号校验
		deviceID := c.GetHeader("X-Device-Id")
		if deviceID != "" {
			banDeviceKey := fmt.Sprintf("ban_device:%s", deviceID)
			if _, err := global.Redis.Get(ctx, banDeviceKey).Result(); err == nil {
				c.AbortWithStatusJSON(403, gin.H{"code": 403, "msg": "安全审计拦截：当前终端设备已被列入黑名单！"})
				return
			}

			// SUPERADMIN 和 ADMIN 角色均发放免检金牌
			if claims.Role != "ADMIN" && claims.Role != "SUPERADMIN" {
				if !security.IsDeviceTokenValid(claims.UserID, deviceID, tokenStr) {
					c.AbortWithStatusJSON(401, gin.H{"code": 401, "msg": "您的账号已在其他新设备登录，当前设备登录态已被迫下线。"})
					return
				}
			}
		}

		c.Set("userId", claims.UserID)
		c.Set("userRole", claims.Role)
		c.Set("deviceId", deviceID)

		c.Next()
	}
}

// RequireSuperAdmin 仅允许大管理员（SUPERADMIN）访问的中间件
//
// [FIX-01] 已移除硬编码带外密钥绕过分支：角色判定只依据 JWT 中经签名验证的 claims。
func RequireSuperAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		role, exists := c.Get("userRole")
		if !exists || role != "SUPERADMIN" {
			c.AbortWithStatusJSON(403, gin.H{
				"code": 403,
				"msg":  "权限不足：此接口仅限大管理员访问",
			})
			return
		}
		c.Next()
	}
}

// RequireAdmin 至少需要子管理员（ADMIN 或 SUPERADMIN）权限
//
// [FIX-01] 已移除硬编码带外密钥绕过分支。
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		role, exists := c.Get("userRole")
		if !exists {
			c.AbortWithStatusJSON(403, gin.H{"code": 403, "msg": "权限不足"})
			return
		}
		r, _ := role.(string)
		if r != "ADMIN" && r != "SUPERADMIN" {
			c.AbortWithStatusJSON(403, gin.H{"code": 403, "msg": "权限不足：此接口仅限管理员访问"})
			return
		}
		c.Next()
	}
}

// RequireAction 功能级细粒度权限守卫：大管理员免检，子管理员反查 sys_admin_action_perm
//
// [FIX-01] 已移除硬编码带外密钥绕过分支。
func RequireAction(actionKey string) gin.HandlerFunc {
	return func(c *gin.Context) {
		role, _ := c.Get("userRole")
		r, _ := role.(string)

		// 大管理员无条件放行
		if r == "SUPERADMIN" {
			c.Next()
			return
		}

		// 子管理员：反查 sys_admin_action_perm 表
		userID, _ := c.Get("userId")
		uid, _ := userID.(int64)

		var count int64
		global.DB.Table("sys_admin_action_perm").
			Where("admin_id = ? AND action_key = ?", uid, actionKey).
			Count(&count)

		if count == 0 {
			c.AbortWithStatusJSON(403, gin.H{
				"code": 403,
				"msg":  fmt.Sprintf("权限不足：操作 [%s] 未被大管理员授权，访问已被拒绝", actionKey),
			})
			return
		}

		c.Next()
	}
}
