// readonly_env.go 为免审批执行的只读 git 命令检查仓库配置，核心入口为 InspectReadOnlyRepos。
package gitutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

const maxGuardedSubmodules = 64

// ReadOnlyRepoGuard 是一组目录的检查结果。
type ReadOnlyRepoGuard struct {
	Env      map[string]string // 叠加到命令上的环境变量：关掉仓库自带的监视器、钩子、内嵌裸仓库和隐式联网
	Programs []string          // 仓库自己配置、又没有安全关法的程序（配置键名）；非空时须由人确认
}

var (
	gitVersionRe = regexp.MustCompile(`(\d+)\.(\d+)`)
	// envConfigSupported 缓存本机 git 是否支持 GIT_CONFIG_COUNT；只缓存确认支持的结果，避免一次超时后永久拒绝。
	envConfigSupported atomic.Bool
)

// InspectReadOnlyRepos 检查只读 git 命令可能进入的目录，返回防护环境变量和需要人确认的程序。
//
// 因为 git status、git diff 会按仓库配置启动外部程序，所以命令名只读不等于执行过程只读。监视器和钩子能直接关掉；
// 过滤器、textconv 和外部 diff 关掉会让结果出错，只能交给人判断。用户自己全局配置的程序视为可信，不受影响。
func InspectReadOnlyRepos(ctx context.Context, dirs []string) (ReadOnlyRepoGuard, error) {
	if err := requireEnvConfigSupport(ctx); err != nil {
		return ReadOnlyRepoGuard{}, err
	}
	config := [][2]string{
		{"core.fsmonitor", "false"},
		{"core.hooksPath", os.DevNull},
		{"safe.bareRepository", "explicit"},
		{"log.showSignature", "false"},
		{"diff.submodule", "short"},
		{"status.submoduleSummary", "false"},
		// 没在 .gitmodules 登记的子仓库不会被下面检查到，所以默认不进去看；登记过的逐个放开。
		{"diff.ignoreSubmodules", "dirty"},
	}
	var guard ReadOnlyRepoGuard
	seen := map[string]bool{}
	queue := slices.Clone(dirs)
	for submodules := 0; len(queue) > 0; {
		dir := filepath.Clean(queue[0])
		queue = queue[1:]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue // 目录不存在时命令自己会报错，没有可执行的仓库配置
		}
		raw, err := listEffectiveNullConfig(ctx, dir)
		if err != nil {
			return ReadOnlyRepoGuard{}, fmt.Errorf("read git config: %w", err)
		}
		explicitIgnore := map[string]bool{}
		for _, ent := range parseScopedNullConfig(raw) {
			section, subsec, name := splitGitKey(ent.key)
			if section == "submodule" && name == "ignore" {
				explicitIgnore[subsec] = true
			}
			if isLocalConfigScope(ent.scope) && strings.TrimSpace(ent.val) != "" &&
				launchesProgramOnRead(section, subsec, name) && !slices.Contains(guard.Programs, ent.key) {
				guard.Programs = append(guard.Programs, ent.key)
			}
		}
		for _, sub := range registeredSubmodules(ctx, dir) {
			if submodules++; submodules > maxGuardedSubmodules {
				break
			}
			queue = append(queue, sub.dir)
			if !explicitIgnore[sub.name] && !sub.hasIgnore {
				config = append(config, [2]string{"submodule." + sub.name + ".ignore", "none"})
			}
		}
	}
	guard.Env = map[string]string{
		"GIT_CONFIG_COUNT":   strconv.Itoa(len(config)),
		"GIT_OPTIONAL_LOCKS": "0",
		// 部分克隆缺对象时会隐式联网并启动仓库指定的传输程序，只读命令一律不联网。
		"GIT_NO_LAZY_FETCH":  "1",
		"GIT_ALLOW_PROTOCOL": "none",
	}
	for i, kv := range config {
		guard.Env["GIT_CONFIG_KEY_"+strconv.Itoa(i)] = kv[0]
		guard.Env["GIT_CONFIG_VALUE_"+strconv.Itoa(i)] = kv[1]
	}
	return guard, nil
}

// launchesProgramOnRead 判断配置键是否会让 status/diff/log/show/blame 启动它指定的程序，且没有不影响结果的关法。
func launchesProgramOnRead(section, subsec, name string) bool {
	switch section {
	case "diff":
		return (subsec == "" && name == "external") || (subsec != "" && (name == "textconv" || name == "command"))
	case "filter":
		return name == "clean" || name == "smudge" || name == "process"
	case "gpg":
		return name == "program"
	case "lfs":
		// 用户全局装了 LFS 时，仓库还能用 lfs.extension 再挂一层自己的程序。
		return strings.HasPrefix(strings.ToLower(subsec), "extension.") && (name == "clean" || name == "smudge")
	default:
		return false
	}
}

// splitGitKey 拆出小写的节名、保留原样的子节名和小写的变量名；两段式键的子节名为空。
func splitGitKey(key string) (section, subsec, name string) {
	first, last := strings.IndexByte(key, '.'), strings.LastIndexByte(key, '.')
	if first <= 0 || last+1 >= len(key) {
		return "", "", ""
	}
	if last > first {
		subsec = key[first+1 : last]
	}
	return strings.ToLower(key[:first]), subsec, strings.ToLower(key[last+1:])
}

type registeredSubmodule struct {
	name, dir string
	hasIgnore bool
}

// registeredSubmodules 返回 .gitmodules 登记且已检出的子模块；读不到时按没有处理，这些子模块随后默认不会被进入。
func registeredSubmodules(ctx context.Context, dir string) []registeredSubmodule {
	top, err := runGitExec(ctx, dir, 0, true, []string{"-c", "core.fsmonitor=false"}, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil
	}
	root := filepath.FromSlash(strings.TrimSpace(top))
	file := filepath.Join(root, ".gitmodules")
	if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	raw, err := runGitExec(ctx, root, maxGitConfigListBytes, true, nil, "config", "--file", file, "--null", "--list")
	if err != nil {
		return nil
	}
	byName := map[string]*registeredSubmodule{}
	var order []string
	for _, item := range strings.Split(raw, "\x00") {
		key, val, _ := strings.Cut(item, "\n")
		section, name, field := splitGitKey(key)
		if section != "submodule" || name == "" {
			continue
		}
		sub := byName[name]
		if sub == nil {
			sub = &registeredSubmodule{name: name}
			byName[name] = sub
			order = append(order, name)
		}
		switch field {
		case "ignore":
			sub.hasIgnore = true
		case "path":
			if rel := filepath.FromSlash(val); filepath.IsLocal(rel) {
				sub.dir = filepath.Join(root, rel)
			}
		}
	}
	var out []registeredSubmodule
	for _, name := range order {
		sub := *byName[name]
		if sub.dir == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(sub.dir, ".git")); err == nil {
			out = append(out, sub)
		}
	}
	return out
}

// requireEnvConfigSupport 确认 git 不低于 2.31；更老的版本会忽略 GIT_CONFIG_COUNT，防护等于没有。
func requireEnvConfigSupport(ctx context.Context) error {
	if envConfigSupported.Load() {
		return nil
	}
	out, err := runGitExec(ctx, os.TempDir(), 0, true, nil, "version")
	if err != nil {
		return err
	}
	m := gitVersionRe.FindStringSubmatch(out)
	if m == nil {
		return fmt.Errorf("unrecognized git version %q", strings.TrimSpace(out))
	}
	major, _ := strconv.Atoi(m[1]) // 正则只匹配数字，不会失败
	minor, _ := strconv.Atoi(m[2])
	if major < 2 || (major == 2 && minor < 31) {
		return errors.New("git 2.31 or newer is required to guard read-only commands")
	}
	envConfigSupported.Store(true)
	return nil
}
