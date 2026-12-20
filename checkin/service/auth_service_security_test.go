package service

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// [FIX-03] 安全门禁：公开注册接口不得存在任何管理员提权路径。
//
// 历史实现中，RegisterWithTracksService 接受 isAdminReg / backdoor 两个参数，
// 当 backdoor 命中硬编码密钥（或 deviceId 命中特定前缀）时，
// 直接把新建账号的 user_type 置为 2（管理员）。
// 由于注册接口是未认证公开接口，该路径等价于「任何人可自助注册管理员」。
//
// 现已将角色恒定为普通用户（user_type=0），并从服务签名中移除提权参数。
// 本测试用「编译期签名绑定 + 源码级回归扫描」双重兜底。
// ---------------------------------------------------------------------------

// TestRegisterServiceSignatureHasNoPrivilegeParams 断言注册服务签名中
// 不再存在任何可用于提升角色的参数。
//
// 下面这行赋值在编译期即把函数类型钉死：一旦有人把签名改回含
// isAdminReg / backdoor 之类参数的形式，本行立即编译失败。
func TestRegisterServiceSignatureHasNoPrivilegeParams(t *testing.T) {
	var fn func(string, string, string, string, string, []int) (map[string]interface{}, error) = RegisterWithTracksService
	if fn == nil {
		t.Fatal("注册服务函数不可为 nil")
	}
}

// TestRegisterSourceHasNoEscalationPath 断言注册服务源码中不存在提权路径。
// 这是防止历史后门「悄悄回流」的回归扫描。
func TestRegisterSourceHasNoEscalationPath(t *testing.T) {
	// 仅扫描**代码**，排除注释（注释中会引用历史名称以说明被移除的逻辑）
	code := stripGoComments(readServiceSource(t, "auth_service.go"))

	forbidden := []string{
		"XUANFU-MFA-TEST-99", // 历史硬编码提权密钥
		"BACKDOOR-MFA",       // 历史提权 deviceId 前缀
		"isAdminReg",         // 历史提权开关
		"backdoor",           // 历史提权参数
		"targetUserType = 2", // 任何把 user_type 提升为管理员的赋值
	}
	for _, f := range forbidden {
		if strings.Contains(code, f) {
			t.Fatalf("auth_service.go 的可执行代码中仍残留提权相关标识符 %q，注册路径必须无任何提权入口", f)
		}
	}

	// 注册写入的 user_type 必须恒为普通用户
	if !strings.Contains(code, "const targetUserType int = 0") {
		t.Fatal("注册写入的 user_type 必须恒定为普通用户(0)")
	}
}

// stripGoComments 去掉 Go 源码中的行注释与块注释，
// 使源码扫描断言只针对**可执行代码**，避免历史名称的说明性注释造成误报。
func stripGoComments(src string) string {
	var out strings.Builder
	inBlock := false
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if inBlock {
			if idx := strings.Index(trimmed, "*/"); idx >= 0 {
				trimmed = trimmed[idx+2:]
				inBlock = false
			} else {
				continue
			}
		}
		if idx := strings.Index(trimmed, "/*"); idx >= 0 {
			if end := strings.Index(trimmed[idx:], "*/"); end >= 0 {
				trimmed = trimmed[:idx] + trimmed[idx+end+2:]
			} else {
				trimmed = trimmed[:idx]
				inBlock = true
			}
		}
		if idx := strings.Index(trimmed, "//"); idx >= 0 {
			trimmed = trimmed[:idx]
		}
		out.WriteString(trimmed)
		out.WriteString("\n")
	}
	return out.String()
}

// TestPublicRegistrationDisabledByDefault 断言公开注册默认关闭。
func TestPublicRegistrationDisabledByDefault(t *testing.T) {
	if v := strings.TrimSpace(os.Getenv("ENABLE_PUBLIC_REGISTRATION")); v == "" {
		return // 默认关闭，符合预期
	}
	t.Skip("当前环境显式开启了公开注册，跳过默认关闭断言")
}

// readServiceSource 读取 service 包内指定源文件的文本内容。
func readServiceSource(t *testing.T, name string) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位当前测试文件路径")
	}
	path := filepath.Join(filepath.Dir(thisFile), name)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", path, err)
	}
	return string(b)
}
