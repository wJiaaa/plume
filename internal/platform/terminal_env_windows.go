//go:build windows

// terminal_env_windows.go 在 Windows 下每次新建终端前从注册表重读最新系统与用户 PATH/环境变量。
package platform

import (
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// FreshTerminalEnv 在 Windows 下从系统与用户注册表重读最新环境变量（含 PATH），保留现有 TERM/COLORTERM。
func FreshTerminalEnv() []string {
	merged := map[string]string{}
	pathKey := "Path"
	origPath := ""
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			upper := strings.ToUpper(k)
			// 不覆写 MyGo terminal 注入的 TERM / COLORTERM，保留完整真彩能力。
			if upper == "TERM" || upper == "COLORTERM" {
				continue
			}
			merged[upper] = k + "=" + v
			if upper == "PATH" {
				pathKey = k
				origPath = v
			}
		}
	}
	sysPath := readRegistryEnv(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, merged)
	userPath := readRegistryEnv(registry.CURRENT_USER, `Environment`, merged)
	if combined := joinWindowsPaths(sysPath, userPath, origPath); combined != "" {
		merged["PATH"] = pathKey + "=" + combined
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

func joinWindowsPaths(parts ...string) string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range parts {
		for _, seg := range strings.Split(raw, ";") {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			key := strings.ToLower(strings.TrimRight(seg, `\/`))
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, seg)
		}
	}
	return strings.Join(out, ";")
}
