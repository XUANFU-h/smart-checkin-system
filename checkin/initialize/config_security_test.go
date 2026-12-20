package initialize

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// execCommand 构造子进程命令（单独抽出以便统一处理）。
func execCommand(exe string, args ...string) *exec.Cmd {
	return exec.Command(exe, args...)
}

// ---------------------------------------------------------------------------
// [FIX-02] 安全门禁：缺少关键配置时必须**安全失败**（拒绝启动），
// 而不是用默认值继续跑。
//
// 历史实现：JWT_SECRET 缺失时回退到内置常量
// "smart_checkin_super_secret_key_2026"，进程照常启动，
// 且任何人都能用该公开已知的密钥自签 SUPERADMIN 令牌。
//
// 由于 InitConfig 内部使用 log.Fatal（会 os.Exit），
// 直接在测试进程中调用会导致测试进程退出，因此这里采用**子进程**方式：
// 让子进程真正执行 InitConfig 并观察其退出码与输出。
// ---------------------------------------------------------------------------

// TestInitConfigRefusesToStartWithoutJWTSecret 断言缺少 JWT_SECRET 时进程拒绝启动。
func TestInitConfigRefusesToStartWithoutJWTSecret(t *testing.T) {
	if os.Getenv("CHECKIN_TEST_CHILD") == "1" {
		// 子进程：真正走一遍 InitConfig
		InitConfig()
		// 若 InitConfig 没有终止进程，则说明未按预期拒绝启动
		os.Exit(0)
	}

	exe := os.Args[0]
	// 清空 JWT_SECRET，确保进入「缺失」分支
	cmd := execCommand(exe, "-test.run=TestInitConfigRefusesToStartWithoutJWTSecret")
	cmd.Env = append(os.Environ(),
		"CHECKIN_TEST_CHILD=1",
		"JWT_SECRET=",
	)
	out, err := cmd.CombinedOutput()

	// 子进程必须以非 0 退出（log.Fatal → os.Exit(1)）
	if err == nil {
		t.Fatalf("缺少 JWT_SECRET 时进程必须拒绝启动，但子进程正常退出。输出：%s", string(out))
	}
	if !strings.Contains(string(out), "JWT_SECRET") {
		t.Fatalf("子进程输出应明确指出缺失的是 JWT_SECRET，实际输出：%s", string(out))
	}
}

// TestInitConfigRefusesShortJWTSecret 断言过弱的 JWT_SECRET 同样被拒绝。
func TestInitConfigRefusesShortJWTSecret(t *testing.T) {
	if os.Getenv("CHECKIN_TEST_CHILD") == "1" {
		InitConfig()
		os.Exit(0)
	}

	exe := os.Args[0]
	cmd := execCommand(exe, "-test.run=TestInitConfigRefusesShortJWTSecret")
	cmd.Env = append(os.Environ(),
		"CHECKIN_TEST_CHILD=1",
		"JWT_SECRET=too-short",
	)
	out, err := cmd.CombinedOutput()

	if err == nil {
		t.Fatalf("过短的 JWT_SECRET 必须导致进程拒绝启动，但子进程正常退出。输出：%s", string(out))
	}
}

// TestNoHardcodedJWTSecretDefault 断言配置层不再内置任何 JWT 密钥默认值。
//
// 这是防止默认密钥回流的兜底断言：一旦有人重新写回 getEnv("JWT_SECRET", "<常量>")，
// 本测试立即失败。
func TestNoHardcodedJWTSecretDefault(t *testing.T) {
	// 仅扫描**可执行代码**，排除注释（注释中会引用历史常量以说明其已被移除）
	src := stripGoComments(readInitSource(t, "config.go"))

	for _, legacy := range []string{
		"smart_checkin_super_secret_key_2026",
		"smart_checkin_fallback_secret_2026_xuanfu",
	} {
		if strings.Contains(src, legacy) {
			t.Fatalf("config.go 中仍残留历史硬编码 JWT 密钥 %q", legacy)
		}
	}
	// 断言 JWT_SECRET 只以「无默认值」方式读取
	if !strings.Contains(src, `os.Getenv("JWT_SECRET")`) {
		t.Fatal("JWT_SECRET 必须以 os.Getenv 直接读取（无默认值）")
	}
	if strings.Contains(src, `getEnv("JWT_SECRET",`) {
		t.Fatal("JWT_SECRET 不得通过带默认值的 getEnv 读取")
	}
}

// readInitSource 读取 initialize 包内指定源文件的文本内容。
func readInitSource(t *testing.T, name string) string {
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

// stripGoComments 去掉 Go 源码中的行注释与块注释，
// 使源码扫描断言只针对**可执行代码**。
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
