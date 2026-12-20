package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// [FIX-01] 安全门禁：历史硬编码超级管理员绕过密钥必须彻底失效。
//
// 历史实现中，携带 ?secure_key=XUANFU-MFA-TEST-99 或 X-Secure-Key 头的请求
// 可直接跳过 Token 校验，被注入 userId=1 / userRole=SUPERADMIN。
// 本测试断言该密钥在**所有**鉴权中间件上都不再产生任何特权效果。
// ---------------------------------------------------------------------------

const legacyBypassKey = "XUANFU-MFA-TEST-99"

func newTestEngine(handlers ...gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	for _, h := range handlers {
		r.GET("/probe", h, func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"userId":   c.GetString("userId"),
				"userRole": c.GetString("userRole"),
			})
		})
	}
	return r
}

// TestLegacyBypassKeyRejectedByJWTAuth 断言旧密钥无法通过 JWT 鉴权中间件。
func TestLegacyBypassKeyRejectedByJWTAuth(t *testing.T) {
	r := newTestEngine(JWTAuthMiddleware())

	cases := []struct {
		name   string
		target string
		header map[string]string
	}{
		{"query 参数", "/probe?secure_key=" + legacyBypassKey, nil},
		{"请求头 X-Secure-Key", "/probe", map[string]string{"X-Secure-Key": legacyBypassKey}},
		{"请求头 Authorization 携带密钥", "/probe", map[string]string{"Authorization": legacyBypassKey}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			for k, v := range tc.header {
				req.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusUnauthorized {
				t.Fatalf("旧绕过密钥必须被拒绝：期望 401，实际 %d，body=%s", w.Code, w.Body.String())
			}
			body := w.Body.String()
			if strings.Contains(body, "SUPERADMIN") {
				t.Fatalf("响应中不应出现 SUPERADMIN 角色：%s", body)
			}
		})
	}
}

// TestLegacyBypassKeyRejectedByRoleGuards 断言旧密钥无法绕过角色守卫。
func TestLegacyBypassKeyRejectedByRoleGuards(t *testing.T) {
	guards := map[string]gin.HandlerFunc{
		"RequireSuperAdmin": RequireSuperAdmin(),
		"RequireAdmin":      RequireAdmin(),
	}

	for name, guard := range guards {
		t.Run(name, func(t *testing.T) {
			r := newTestEngine(guard)

			req := httptest.NewRequest(http.MethodGet, "/probe?secure_key="+legacyBypassKey, nil)
			req.Header.Set("X-Secure-Key", legacyBypassKey)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusForbidden {
				t.Fatalf("旧绕过密钥不得获得管理员权限：期望 403，实际 %d，body=%s", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "SUPERADMIN") {
				t.Fatalf("响应中不应出现 SUPERADMIN 角色：%s", w.Body.String())
			}
		})
	}
}

// ---------------------------------------------------------------------------
// [FIX-02] 安全门禁：JWT 签名密钥缺失时必须安全失败（fail-closed），
// 绝不允许回退到任何内置常量。
// ---------------------------------------------------------------------------

// TestJWTAuthFailsClosedWhenSecretUnset 断言密钥未配置时鉴权中间件拒绝请求。
func TestJWTAuthFailsClosedWhenSecretUnset(t *testing.T) {
	r := newTestEngine(JWTAuthMiddleware())

	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	req.Header.Set("Authorization", "Bearer some.token.value")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code == http.StatusOK {
		t.Fatalf("签名密钥未配置时必须拒绝鉴权请求，实际返回 %d，body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// [FIX-04] 安全门禁：CORS 必须使用白名单，不得反射任意 Origin 并附带凭据。
// ---------------------------------------------------------------------------

func corsRequest(t *testing.T, origin string, envOrigins string) *httptest.ResponseRecorder {
	t.Helper()
	t.Setenv("CORS_ALLOWED_ORIGINS", envOrigins)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(CorsMiddleware())
	r.GET("/probe", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// TestCORSRejectsUnlistedOrigin 断言白名单之外的 Origin 得不到任何放行头。
func TestCORSRejectsUnlistedOrigin(t *testing.T) {
	w := corsRequest(t, "https://evil.example.com", "https://good.example.com")

	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("非白名单 Origin 不得被回写，实际=%q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("非白名单 Origin 不得下发 Allow-Credentials，实际=%q", got)
	}
}

// TestCORSAllowsWhitelistedOriginWithCredentials 断言白名单 Origin 正常放行。
func TestCORSAllowsWhitelistedOriginWithCredentials(t *testing.T) {
	w := corsRequest(t, "https://good.example.com", "https://good.example.com")

	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://good.example.com" {
		t.Fatalf("白名单 Origin 应被放行，实际=%q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("白名单 Origin 应允许携带凭据，实际=%q", got)
	}
}

// TestCORSWildcardNeverCarriesCredentials 断言通配模式不携带凭据。
func TestCORSWildcardNeverCarriesCredentials(t *testing.T) {
	w := corsRequest(t, "https://any.example.com", "*")

	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("通配模式应回写 *，实际=%q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("通配模式绝不允许携带凭据，实际=%q", got)
	}
}

// TestCORSDefaultDeniesArbitraryOrigin 断言未配置白名单时不隐式放开任意来源。
func TestCORSDefaultDeniesArbitraryOrigin(t *testing.T) {
	w := corsRequest(t, "https://evil.example.com", "")

	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("未配置白名单时不得回写任意 Origin，实际=%q", got)
	}
}
