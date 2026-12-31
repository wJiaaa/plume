// safe_exec_config.go 定义 Git 只读/远端 fetch 的静态安全参数、环境变量黑名单及基于权威配置解析的动态驱动/协议拦截。
package gitutil

import (
	"context"
	"fmt"
	"os"
	"strings"
)

var (
	// safeRemoteProtocolConfigArgs 统一声明受控 Git 命令的协议白名单、子模块递归禁令与代理/替代引用压空参数，
	// 供只读基线与远端 Pull/Push 的 runGitRemote 共享单一来源。
	safeRemoteProtocolConfigArgs = []string{
		"-c", "core.quotepath=false",
		"-c", "gc.auto=0",
		"-c", "core.fsmonitor=false",
		"-c", "core.gitProxy=",
		"-c", "core.alternateRefsCommand=",
		"-c", "submodule.recurse=false",
		"-c", "fetch.recurseSubmodules=false",
		"-c", "protocol.allow=never",
		"-c", "protocol.http.allow=always",
		"-c", "protocol.https.allow=always",
		"-c", "protocol.ssh.allow=always",
		"-c", "protocol.git.allow=always",
		"-c", "protocol.file.allow=always",
		"-c", "protocol.ext.allow=never",
	}

	// safeRemoteBaseConfigArgs 为远端 Pull/Push（runGitRemote）的静态安全基线：
	// 在协议白名单之上静态压空外部钩子、GPG、diff、LFS 与子模块递归，同时不覆盖用户全局 credential.helper。
	safeRemoteBaseConfigArgs = append(
		append([]string(nil), safeRemoteProtocolConfigArgs...),
		"-c", "core.hooksPath="+os.DevNull,
		"-c", "diff.external=",
		"-c", "core.pager=cat",
		"-c", "log.showSignature=false",
		"-c", "gpg.program=",
		"-c", "gpg.ssh.program=",
		"-c", "filter.lfs.clean=",
		"-c", "filter.lfs.smudge=",
		"-c", "filter.lfs.process=",
		"-c", "filter.lfs.required=false",
		"-c", "lfs.standalonetransferagent=",
	)

	// safeBaseConfigArgs 为所有受控只读、worktree 与远端 fetch 共享的静态安全基线配置，
	// 在远端基线之上进一步置空交互凭据助手，杜绝 0-click 后台命令弹窗或执行外部凭据程序。
	safeBaseConfigArgs = append(
		append([]string(nil), safeRemoteBaseConfigArgs...),
		"-c", "core.askPass=",
		"-c", "credential.helper=",
		"-c", "credential.interactive=false",
	)

	// safeReadConfigArgs 用于本地只读与 worktree 操作：在共享基线上额外压空 core.sshCommand 禁止任何隐式 SSH 调用。
	safeReadConfigArgs = append(
		append([]string(nil), safeBaseConfigArgs...),
		"-c", "core.sshCommand=",
	)

	// safeFetchConfigArgs 用于远端 fetch：不传入空 core.sshCommand=（避免正常 SSH 仓报错 cannot run : No such file or directory），
	// 改为显式覆写为非交互系统 ssh，同时配合 rejectUnsafeFetchConfig 拦截恶意局部 core.sshCommand / ssh.variant。
	safeFetchConfigArgs = append(
		append([]string(nil), safeBaseConfigArgs...),
		"-c", "core.sshCommand=ssh -o BatchMode=yes",
		"-c", "ssh.variant=ssh",
	)

	// safeMutationConfigArgs 用于用户主动触发的本地 Git 写操作：禁用后台监视器、隐式 SSH/代理、分页器与 ext 协议，
	// 同时保留用户合法的本地 hooks 与 Git LFS（Agent 写入 .git/config 与 .git/hooks 已由写策略强拦）。
	safeMutationConfigArgs = []string{
		"-c", "core.quotepath=false",
		"-c", "gc.auto=0",
		"-c", "core.fsmonitor=false",
		"-c", "core.sshCommand=",
		"-c", "core.gitProxy=",
		"-c", "core.pager=cat",
		"-c", "protocol.ext.allow=never",
	}

	// dangerousExecEnvKeys 为高危可执行/配置注入环境变量，在所有受控 Git 远程与隔离命令中强制剥离（保留 SSH_AUTH_SOCK 等）。
	dangerousExecEnvKeys = map[string]struct{}{
		"GIT_SSH":               {},
		"GIT_SSH_COMMAND":       {},
		"GIT_ASKPASS":           {},
		"SSH_ASKPASS":           {},
		"GIT_EXTERNAL_DIFF":     {},
		"GIT_CONFIG_PARAMETERS": {},
		"GIT_CONFIG_COUNT":      {},
		"GIT_CONFIG_GLOBAL":     {},
		"GIT_CONFIG_SYSTEM":     {},
		"GIT_PROXY_COMMAND":     {},
		"GIT_EXEC_PATH":         {},
		"GIT_TEMPLATE_DIR":      {},
		"GIT_UPLOAD_PACK":       {},
		"GIT_RECEIVE_PACK":      {},
		"GIT_ALLOW_PROTOCOL":    {},
		"GIT_SSH_VARIANT":       {},
	}
)

type gitConfigEntry struct {
	scope  string
	key    string
	val    string
	hasVal bool
}

// dynamicDriverDisableArgs 使用 Git 自身权威配置解析器（--show-scope --includes --null --list）读取有效配置，
// 原生覆盖引号转义、点分节小写化、同行键值、行尾注释、续航、include/includeIf、任意深度与 worktree commondir，
// 并将所有自定义 filter/diff/remote/lfs.customtransfer/merge 驱动与非白名单 protocol.<scheme>.allow 动态压空或 fail-closed 拦截。
func dynamicDriverDisableArgs(ctx context.Context, dir string) ([]string, error) {
	raw, err := listEffectiveNullConfig(ctx, dir)
	if err != nil {
		return nil, err
	}
	return parseDriverDisableArgsFromNullConfig(raw)
}

// dynamicDriverDisableArgsForFetch 在常规动态驱动压空之外，对 fetch 期间高危远端执行键
// （core.gitProxy、局部 core.sshCommand/ssh.variant、remote.<name>.uploadpack/receivepack/vcs、非白名单 protocol.<scheme>.allow）
// 执行 fail-closed 校验；fetch 已通过 safeBaseConfigArgs 静态压空 credential.helper/core.askPass，不阻断只读同步。
func dynamicDriverDisableArgsForFetch(ctx context.Context, dir string) ([]string, error) {
	return dynamicDriverDisableArgsForRemoteOp(ctx, dir, false)
}

// dynamicDriverDisableArgsForRemote 在 fetch 校验基础上额外拦截局部 credential.helper 与 core.askPass，
// 用于保留用户全局凭据助手的远端 Pull/Push 操作，杜绝不可信仓库 1-click RCE。
func dynamicDriverDisableArgsForRemote(ctx context.Context, dir string) ([]string, error) {
	return dynamicDriverDisableArgsForRemoteOp(ctx, dir, true)
}

func dynamicDriverDisableArgsForRemoteOp(ctx context.Context, dir string, blockLocalCredentials bool) ([]string, error) {
	raw, err := listEffectiveNullConfig(ctx, dir)
	if err != nil {
		return nil, err
	}
	if err := rejectUnsafeRemoteConfig(raw, blockLocalCredentials); err != nil {
		return nil, err
	}
	return parseDriverDisableArgs(raw, true)
}

func listEffectiveNullConfig(ctx context.Context, dir string) (string, error) {
	prefix := append([]string{"--no-pager"}, safeReadConfigArgs...)
	return runGitExec(ctx, dir, maxGitConfigListBytes, true, prefix, "config", "--show-scope", "--includes", "--null", "--list")
}

func isGitConfigScope(tok string) bool {
	switch tok {
	case "system", "global", "local", "worktree", "command", "submodule", "unknown":
		return true
	default:
		return false
	}
}

func parseScopedNullConfig(raw string) []gitConfigEntry {
	parts := strings.Split(raw, "\x00")
	entries := make([]gitConfigEntry, 0, len(parts)/2+1)
	for i := 0; i < len(parts); {
		if parts[i] == "" {
			i++
			continue
		}
		var scope, item string
		if isGitConfigScope(parts[i]) && i+1 < len(parts) {
			scope = parts[i]
			item = parts[i+1]
			i += 2
		} else {
			item = parts[i]
			i++
		}
		if item == "" {
			continue
		}
		key, val, hasVal := strings.Cut(item, "\n")
		entries = append(entries, gitConfigEntry{
			scope:  scope,
			key:    key,
			val:    val,
			hasVal: hasVal,
		})
	}
	return entries
}

func isAllowedGitProtocol(scheme string) bool {
	switch scheme {
	case "http", "https", "ssh", "git", "file":
		return true
	default:
		return false
	}
}

func isLocalConfigScope(scope string) bool {
	// 除显式 global/system/command 外，local/worktree/submodule/unknown 及空 scope 均按不可信仓库局部配置拦截。
	return scope != "global" && scope != "system" && scope != "command"
}

// isAppleKeychainHelper 识别苹果自带 Git 随附的钥匙串助手。
// 因为苹果把它写在 Git 自己目录下的 gitconfig 里，--show-scope 只报 unknown，一律拦截会让 macOS 上的拉取和推送全部失败，
// 所以只放行 unknown 来源的固定名字 osxkeychain；仓库自己写的（local/worktree）与其他取值照旧拦截。
func isAppleKeychainHelper(scope, val string) bool {
	return scope == "unknown" && val == "osxkeychain"
}

// rejectUnsafeFetchConfig 拦截 fetch 期间高危与 first-wins 执行配置。
func rejectUnsafeFetchConfig(raw string) error {
	return rejectUnsafeRemoteConfig(raw, false)
}

// rejectUnsafeRemoteConfig 拦截远端操作期间高危与 first-wins 执行配置；
// 当 blockLocalCredentials 为 true（Pull/Push 不静态压空全局凭据助手）时，额外 fail-closed 拦截局部 credential.helper 与 core.askPass。
func rejectUnsafeRemoteConfig(raw string, blockLocalCredentials bool) error {
	for _, ent := range parseScopedNullConfig(raw) {
		if ent.scope == "command" {
			continue
		}
		if err := rejectUnsafeTopLevelRemoteConfig(ent, blockLocalCredentials); err != nil {
			return err
		}
		if err := rejectUnsafeSectionRemoteConfig(ent, blockLocalCredentials); err != nil {
			return err
		}
	}
	return nil
}

func rejectUnsafeTopLevelRemoteConfig(ent gitConfigEntry, blockLocalCredentials bool) error {
	trimmedVal := strings.TrimSpace(ent.val)
	lowerKey := strings.ToLower(ent.key)
	if lowerKey == "core.gitproxy" && trimmedVal != "" && !strings.EqualFold(trimmedVal, "none") {
		return fmt.Errorf("unsafe git config core.gitProxy blocked during remote op")
	}
	if !isLocalConfigScope(ent.scope) || trimmedVal == "" {
		return nil
	}
	switch lowerKey {
	case "core.sshcommand":
		return fmt.Errorf("unsafe local git config core.sshCommand blocked during remote op")
	case "ssh.variant":
		return fmt.Errorf("unsafe local git config ssh.variant blocked during remote op")
	case "core.askpass":
		if blockLocalCredentials {
			return fmt.Errorf("unsafe local git config core.askPass blocked during remote op")
		}
	case "credential.helper":
		if blockLocalCredentials && !isAppleKeychainHelper(ent.scope, trimmedVal) {
			return fmt.Errorf("unsafe local git config credential.helper blocked during remote op")
		}
	}
	return nil
}

func rejectUnsafeSectionRemoteConfig(ent gitConfigEntry, blockLocalCredentials bool) error {
	key := ent.key
	firstDot := strings.IndexByte(key, '.')
	lastDot := strings.LastIndexByte(key, '.')
	if firstDot <= 0 || lastDot <= firstDot || lastDot+1 >= len(key) {
		return nil
	}
	section := strings.ToLower(key[:firstDot])
	subsec := key[firstDot+1 : lastDot]
	varName := strings.ToLower(key[lastDot+1:])
	trimmedVal := strings.TrimSpace(ent.val)

	switch section {
	case "credential":
		if blockLocalCredentials && varName == "helper" && isLocalConfigScope(ent.scope) && trimmedVal != "" {
			return fmt.Errorf("unsafe local git config %s blocked during remote op", key)
		}
	case "remote":
		if trimmedVal == "" {
			return nil
		}
		if varName == "uploadpack" && trimmedVal != "git-upload-pack" {
			return fmt.Errorf("unsafe git config %s blocked during remote op", key)
		}
		if varName == "receivepack" && trimmedVal != "git-receive-pack" {
			return fmt.Errorf("unsafe git config %s blocked during remote op", key)
		}
		if varName == "vcs" {
			return fmt.Errorf("unsafe git config %s blocked during remote op", key)
		}
	case "protocol":
		if varName != "allow" || isAllowedGitProtocol(subsec) {
			return nil
		}
		if strings.ContainsRune(subsec, '=') {
			return fmt.Errorf("unsafe git protocol subsection name %q blocked during remote op", subsec)
		}
		if !ent.hasVal || (trimmedVal != "" && !strings.EqualFold(trimmedVal, "never")) {
			return fmt.Errorf("unsafe git protocol config %s=%q blocked during remote op", key, trimmedVal)
		}
	}
	return nil
}

// parseDriverDisableArgsFromNullConfig 解析 `git config --show-scope --includes --null --list` 的 NUL 分隔输出并生成压空参数。
// 若需压空的 filter/diff/remote/lfs/merge/protocol 子节名包含 '='（git -c 会按首个 '=' 截断导致覆盖失效），直接 fail-closed 返回错误阻断执行。
func parseDriverDisableArgsFromNullConfig(raw string) ([]string, error) {
	return parseDriverDisableArgs(raw, false)
}

func parseDriverDisableArgs(raw string, preserveStdRemotePacks bool) ([]string, error) {
	seen := map[string]bool{}
	var extra []string

	for _, ent := range parseScopedNullConfig(raw) {
		if ent.scope == "command" {
			continue
		}
		section, subsec, varName, ok := splitThreePartGitKey(ent.key)
		if !ok {
			continue
		}
		var err error
		extra, err = appendDriverDisableArgsForEntry(extra, seen, section, subsec, varName, ent.val, preserveStdRemotePacks)
		if err != nil {
			return nil, err
		}
	}
	return extra, nil
}

func splitThreePartGitKey(key string) (section, subsec, varName string, ok bool) {
	firstDot := strings.IndexByte(key, '.')
	lastDot := strings.LastIndexByte(key, '.')
	if firstDot <= 0 || lastDot <= firstDot || lastDot+1 >= len(key) {
		return "", "", "", false
	}
	// 保留 Git 还原后的精确子节名（含大小写、引号字符、甚至空子节 ""），使 -c 精确覆盖目标键。
	return strings.ToLower(key[:firstDot]), key[firstDot+1 : lastDot], strings.ToLower(key[lastDot+1:]), true
}

func appendDriverDisableArgsForEntry(
	extra []string, seen map[string]bool,
	section, subsec, varName, val string,
	preserveStdRemotePacks bool,
) ([]string, error) {
	switch section {
	case "filter":
		return appendFilterDisableArgs(extra, seen, subsec, varName)
	case "diff":
		return appendPairedDisableArgs(extra, seen, "diff", subsec, varName, "textconv", "command")
	case "remote":
		return appendRemoteDisableArgs(extra, seen, subsec, varName, val, preserveStdRemotePacks)
	case "lfs":
		if !strings.HasPrefix(strings.ToLower(subsec), "customtransfer.") {
			return extra, nil
		}
		return appendPairedDisableArgs(extra, seen, "lfs", subsec, varName, "path", "args")
	case "merge":
		return appendPairedDisableArgs(extra, seen, "merge", subsec, varName, "driver", "recursive")
	case "protocol":
		return appendProtocolDisableArgs(extra, seen, subsec, varName)
	default:
		return extra, nil
	}
}

func appendFilterDisableArgs(extra []string, seen map[string]bool, subsec, varName string) ([]string, error) {
	if subsec == "lfs" {
		// filter.lfs.{clean,smudge,process} 与 filter.lfs.required=false 已在 safeRemoteBaseConfigArgs/safeBaseConfigArgs 中静态压空。
		return extra, nil
	}
	if varName != "clean" && varName != "smudge" && varName != "process" && varName != "required" {
		return extra, nil
	}
	if strings.ContainsRune(subsec, '=') {
		return nil, fmt.Errorf("unsafe git filter subsection name %q", subsec)
	}
	dedup := "filter\x00" + subsec
	if seen[dedup] {
		return extra, nil
	}
	seen[dedup] = true
	return append(extra,
		"-c", "filter."+subsec+".clean=",
		"-c", "filter."+subsec+".smudge=",
		"-c", "filter."+subsec+".process=",
		"-c", "filter."+subsec+".required=false",
	), nil
}

func appendPairedDisableArgs(extra []string, seen map[string]bool, section, subsec, varName, k1, k2 string) ([]string, error) {
	if varName != k1 && varName != k2 {
		return extra, nil
	}
	if strings.ContainsRune(subsec, '=') {
		return nil, fmt.Errorf("unsafe git %s subsection name %q", section, subsec)
	}
	dedup := section + "\x00" + subsec
	if seen[dedup] {
		return extra, nil
	}
	seen[dedup] = true
	return append(extra,
		"-c", section+"."+subsec+"."+k1+"=",
		"-c", section+"."+subsec+"."+k2+"=",
	), nil
}

func appendRemoteDisableArgs(
	extra []string, seen map[string]bool,
	subsec, varName, val string, preserveStdRemotePacks bool,
) ([]string, error) {
	if varName != "uploadpack" && varName != "receivepack" && varName != "vcs" {
		return extra, nil
	}
	if strings.ContainsRune(subsec, '=') {
		return nil, fmt.Errorf("unsafe git remote subsection name %q", subsec)
	}
	trimmedVal := strings.TrimSpace(val)
	if preserveStdRemotePacks {
		if (varName == "uploadpack" && trimmedVal == "git-upload-pack") ||
			(varName == "receivepack" && trimmedVal == "git-receive-pack") {
			// 已通过 rejectUnsafeFetchConfig 放行的标准值不再覆写为空串，避免破坏合法远端 Push/Pull。
			return extra, nil
		}
	}
	dedup := "remote\x00" + subsec + "\x00" + varName
	if seen[dedup] {
		return extra, nil
	}
	seen[dedup] = true
	return append(extra, "-c", "remote."+subsec+"."+varName+"="), nil
}

func appendProtocolDisableArgs(extra []string, seen map[string]bool, subsec, varName string) ([]string, error) {
	if varName != "allow" || isAllowedGitProtocol(subsec) {
		return extra, nil
	}
	if strings.ContainsRune(subsec, '=') {
		return nil, fmt.Errorf("unsafe git protocol subsection name %q", subsec)
	}
	dedup := "protocol\x00" + subsec
	if seen[dedup] {
		return extra, nil
	}
	seen[dedup] = true
	return append(extra, "-c", "protocol."+subsec+".allow=never"), nil
}
