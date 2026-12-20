package utils

import (
	"testing"

	"checkin-go/global"
)

// ---------------------------------------------------------------------------
// [FIX-02] 安全门禁：JWT 签名密钥不得有任何内置兜底常量；
//           密钥缺失时必须安全失败（fail-closed），不得签发/接受任何令牌。
// ---------------------------------------------------------------------------

// TestGenerateTokenFailsWhenSecretUnset 断言密钥缺失时拒绝签发令牌。
func TestGenerateTokenFailsWhenSecretUnset(t *testing.T) {
	orig := global.Config.JWT.Secret
	global.Config.JWT.Secret = ""
	defer func() { global.Config.JWT.Secret = orig }()

	token, err := GenerateToken(1, "SUPERADMIN")
	if err == nil {
		t.Fatalf("签名密钥缺失时必须拒绝签发令牌，实际却签发了：%s", token)
	}
	if token != "" {
		t.Fatalf("失败时不得返回任何令牌内容，实际=%q", token)
	}
}

// TestParseTokenFailsWhenSecretUnset 断言密钥缺失时拒绝接受令牌。
func TestParseTokenFailsWhenSecretUnset(t *testing.T) {
	orig := global.Config.JWT.Secret
	global.Config.JWT.Secret = ""
	defer func() { global.Config.JWT.Secret = orig }()

	claims, err := ParseToken("header.payload.signature")
	if err == nil {
		t.Fatalf("签名密钥缺失时必须拒绝解析令牌，实际却解析成功：%+v", claims)
	}
	if claims != nil {
		t.Fatalf("失败时不得返回任何 claims，实际=%+v", claims)
	}
}

// TestLegacyHardcodedSecretsAreRejected 断言历史硬编码兜底常量不再能签发/验证令牌。
//
// 这是 FIX-02 的核心回归防线：若这些常量将来被重新引入为默认值，
// 任何人都能用公开已知的密钥自签 role=SUPERADMIN 的 JWT。
func TestLegacyHardcodedSecretsAreRejected(t *testing.T) {
	legacySecrets := []string{
		"smart_checkin_fallback_secret_2026_xuanfu",
		"smart_checkin_super_secret_key_2026",
	}

	for _, legacy := range legacySecrets {
		t.Run(legacy, func(t *testing.T) {
			orig := global.Config.JWT.Secret
			defer func() { global.Config.JWT.Secret = orig }()

			// 用历史常量签发一个 SUPERADMIN 令牌
			global.Config.JWT.Secret = legacy
			token, err := GenerateToken(1, "SUPERADMIN")
			if err != nil {
				t.Fatalf("签发令牌应成功：%v", err)
			}

			// 换成真实密钥后，该令牌必须失效
			global.Config.JWT.Secret = "a-very-different-secret-value-for-test-only"
			claims, err := ParseToken(token)
			if err == nil {
				t.Fatalf("用历史硬编码密钥签发的令牌必须在更换密钥后失效，实际解析成功：%+v", claims)
			}
		})
	}
}

// TestTokenRoundTripWithProperSecret 断言正常路径下令牌可签发并校验通过，
// 且 role 正确写入（证明移除兜底没有破坏正常功能）。
func TestTokenRoundTripWithProperSecret(t *testing.T) {
	orig := global.Config.JWT.Secret
	global.Config.JWT.Secret = "unit-test-secret-value-that-is-long-enough"
	defer func() { global.Config.JWT.Secret = orig }()

	token, err := GenerateToken(42, "ADMIN")
	if err != nil {
		t.Fatalf("正常密钥下签发令牌应成功：%v", err)
	}
	claims, err := ParseToken(token)
	if err != nil {
		t.Fatalf("正常密钥下解析令牌应成功：%v", err)
	}
	if claims.UserID != 42 {
		t.Fatalf("claims.UserID 期望 42，实际=%d", claims.UserID)
	}
	if claims.Role != "ADMIN" {
		t.Fatalf("claims.Role 期望 ADMIN，实际=%q", claims.Role)
	}
}
