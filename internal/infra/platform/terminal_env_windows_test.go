//go:build windows

// terminal_env_windows_test.go 验证 Windows 终端环境变量合并时的键大小写对齐与全量读入后 EXPAND_SZ 统一展开。
package platform

import (
	"strings"
	"testing"
)

func TestMergeFreshWindowsEnvNormalizesCaseAndExpandsAfterFullRead(t *testing.T) {
	base := []string{
		`Path=C:\Existing\bin`,
		`SystemRoot=C:\Windows`,
		`TEMP=C:\OldTemp`,
		`TERM=dumb`,
		`COLORTERM=0`,
	}
	sysEntries := []regEnvEntry{
		{name: "PATH", value: `%SystemRoot%\system32;%JAVA_HOME%\bin`, expand: true},
		{name: "JAVA_HOME", value: `C:\Tools\jdk21`, expand: false},
		{name: "SDK_BIN", value: `%TOOL_ROOT%\bin`, expand: true},
	}
	userEntries := []regEnvEntry{
		{name: "Path", value: `%USER_SDK%\bin`, expand: true},
		{name: "USER_SDK", value: `%JAVA_HOME%\user`, expand: true},
		{name: "TOOL_ROOT", value: `D:\DevTools`, expand: false},
		{name: "Temp", value: `C:\NewTemp`, expand: false},
	}

	got := mergeFreshWindowsEnv(base, sysEntries, userEntries)
	envMap := map[string]string{}
	upperCounts := map[string]int{}
	for _, kv := range got {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			t.Fatalf("非法环境变量条目：%q", kv)
		}
		envMap[k] = v
		upperCounts[strings.ToUpper(k)]++
	}

	for upper, count := range upperCounts {
		if count != 1 {
			t.Fatalf("键 %s 出现重复大小写变体（count=%d）：%v", upper, count, got)
		}
	}
	if _, hasTerm := envMap["TERM"]; hasTerm {
		t.Fatal("不应返回 TERM 覆盖 MyGo 注入")
	}
	if _, hasColor := envMap["COLORTERM"]; hasColor {
		t.Fatal("不应返回 COLORTERM 覆盖 MyGo 注入")
	}
	if v, ok := envMap["TEMP"]; !ok || v != `C:\NewTemp` {
		t.Fatalf("注册表 Temp 应规范化为基线键名 TEMP 并更新值，got=(%q, %v)", v, ok)
	}
	if v, ok := envMap["SDK_BIN"]; !ok || v != `D:\DevTools\bin` {
		t.Fatalf("系统 EXPAND_SZ 应在全量读完后引用用户新增变量 TOOL_ROOT，got=(%q, %v)", v, ok)
	}
	if v, ok := envMap["USER_SDK"]; !ok || v != `C:\Tools\jdk21\user` {
		t.Fatalf("用户 EXPAND_SZ 应展开同批系统变量 JAVA_HOME，got=(%q, %v)", v, ok)
	}
	wantPath := `C:\Windows\system32;C:\Tools\jdk21\bin;C:\Tools\jdk21\user\bin;C:\Existing\bin`
	if v, ok := envMap["Path"]; !ok || v != wantPath {
		t.Fatalf("Path 键名应保持与 baseEnviron 一致且完成全量展开与拼接：got=(%q, %v) want=%q", v, ok, wantPath)
	}
}
