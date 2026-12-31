//go:build windows

// terminal_env_windows.go 在 Windows 下每次新建终端前从注册表重读最新系统与用户 PATH/环境变量，
// 规范化键大小写匹配 os.Environ() 既有键名并在全量读入后统一展开 EXPAND_SZ。
package platform

import (
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/windows/registry"
)

type regEnvEntry struct {
	name   string
	value  string
	expand bool
}

const maxWindowsEnvExpandDepth = 8

// FreshTerminalEnv 在 Windows 下从系统与用户注册表重读最新环境变量（含 PATH），保留现有 TERM/COLORTERM。
func FreshTerminalEnv() []string {
	sysEntries := readRegistryEnvEntries(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`)
	userEntries := readRegistryEnvEntries(registry.CURRENT_USER, `Environment`)
	return mergeFreshWindowsEnv(os.Environ(), sysEntries, userEntries)
}

func readRegistryEnvEntries(root registry.Key, subkey string) []regEnvEntry {
	k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return nil
	}
	entries := make([]regEnvEntry, 0, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			continue
		}
		val, valType, err := k.GetStringValue(name)
		if err != nil {
			continue
		}
		entries = append(entries, regEnvEntry{
			name:   name,
			value:  val,
			expand: valType == registry.EXPAND_SZ,
		})
	}
	return entries
}

// mergeFreshWindowsEnv 合并进程基线与系统/用户注册表环境变量：
//  1. 键大小写优先对齐 baseEnviron 既有键名（防止 MyGo 区分大小写替换时出现 Path/PATH 双键冲突）；
//  2. 先完整读取系统与用户原始值，再基于全量合并表统一展开 EXPAND_SZ 占位符（让新安装的 SDK 变量能立即在 PATH 中展开）。
func mergeFreshWindowsEnv(baseEnviron []string, sysEntries, userEntries []regEnvEntry) []string {
	keyNames := map[string]string{}
	values := map[string]string{}
	expandKeys := map[string]bool{}
	origPath := ""

	for _, kv := range baseEnviron {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		upper := strings.ToUpper(k)
		// 不覆写 MyGo terminal 注入的 TERM / COLORTERM，保留完整真彩能力。
		if upper == "TERM" || upper == "COLORTERM" {
			continue
		}
		keyNames[upper] = k
		values[upper] = v
		if upper == "PATH" {
			origPath = v
		}
	}

	var sysPath, userPath string
	var sysPathExpand, userPathExpand bool
	applyEntries := func(entries []regEnvEntry, pathDst *string, pathExpandDst *bool) {
		for _, entry := range entries {
			if entry.name == "" {
				continue
			}
			upper := strings.ToUpper(entry.name)
			if upper == "TERM" || upper == "COLORTERM" {
				continue
			}
			if _, exists := keyNames[upper]; !exists {
				keyNames[upper] = entry.name
			}
			if upper == "PATH" {
				*pathDst = entry.value
				*pathExpandDst = entry.expand
				continue
			}
			values[upper] = entry.value
			expandKeys[upper] = entry.expand
		}
	}
	applyEntries(sysEntries, &sysPath, &sysPathExpand)
	applyEntries(userEntries, &userPath, &userPathExpand)

	// 读完系统与用户全量原始键值后统一展开 EXPAND_SZ，使跨层级/同批新增变量可互相引用。
	for upper, shouldExpand := range expandKeys {
		if !shouldExpand {
			continue
		}
		values[upper] = expandWindowsEnvValue(values[upper], values, 0)
	}
	if sysPathExpand && sysPath != "" {
		sysPath = expandWindowsEnvValue(sysPath, values, 0)
	}
	if userPathExpand && userPath != "" {
		userPath = expandWindowsEnvValue(userPath, values, 0)
	}
	if combined := joinWindowsPaths(sysPath, userPath, origPath); combined != "" {
		if _, exists := keyNames["PATH"]; !exists {
			keyNames["PATH"] = "Path"
		}
		values["PATH"] = combined
	}

	uppers := make([]string, 0, len(values))
	for upper := range values {
		uppers = append(uppers, upper)
	}
	sort.Strings(uppers)

	out := make([]string, 0, len(uppers))
	for _, upper := range uppers {
		out = append(out, keyNames[upper]+"="+values[upper])
	}
	return out
}

func expandWindowsEnvValue(raw string, values map[string]string, depth int) string {
	if raw == "" || depth >= maxWindowsEnvExpandDepth || !strings.ContainsRune(raw, '%') {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		if raw[i] != '%' {
			b.WriteByte(raw[i])
			i++
			continue
		}
		end := strings.IndexByte(raw[i+1:], '%')
		if end < 0 {
			b.WriteString(raw[i:])
			break
		}
		name := raw[i+1 : i+1+end]
		if name == "" {
			b.WriteString("%%")
			i += 2
			continue
		}
		if repl, ok := values[strings.ToUpper(name)]; ok {
			b.WriteString(expandWindowsEnvValue(repl, values, depth+1))
		} else {
			b.WriteString(raw[i : i+2+end])
		}
		i += end + 2
	}
	return b.String()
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
