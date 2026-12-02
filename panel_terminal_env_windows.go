//go:build windows

// panel_terminal_env_windows.go 在 Windows 下每次新建终端前从注册表重读最新系统与用户 PATH/环境变量。
package main

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func freshTerminalEnv() []string {
	merged := map[string]string{}
	origPath := ""
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			upper := strings.ToUpper(k)
			merged[upper] = k + "=" + v
			if upper == "PATH" {
				origPath = v
			}
		}
	}
	sysPath := readRegistryEnv(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, merged)
	userPath := readRegistryEnv(registry.CURRENT_USER, `Environment`, merged)
	if sysPath == "" {
		sysPath = origPath
	}
	if combined := joinWindowsPaths(sysPath, userPath); combined != "" {
		merged["PATH"] = "Path=" + combined
	}
	out := make([]string, 0, len(merged))
	for _, kv := range merged {
		out = append(out, kv)
	}
	return out
}

func readRegistryEnv(root registry.Key, subkey string, dst map[string]string) string {
	k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return ""
	}
	var pathVal string
	for _, name := range names {
		val, valType, err := k.GetStringValue(name)
		if err != nil {
			continue
		}
		if valType == registry.EXPAND_SZ {
			if expanded, eerr := registry.ExpandString(val); eerr == nil {
				val = expanded
			}
		}
		if strings.EqualFold(name, "Path") {
			pathVal = val
			continue
		}
		dst[strings.ToUpper(name)] = name + "=" + val
	}
	return pathVal
}

func joinWindowsPaths(a, b string) string {
	a = strings.Trim(strings.TrimSpace(a), ";")
	b = strings.Trim(strings.TrimSpace(b), ";")
	switch {
	case a != "" && b != "":
		return a + ";" + b
	case a != "":
		return a
	default:
		return b
	}
}
