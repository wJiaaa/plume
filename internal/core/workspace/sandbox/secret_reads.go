// secret_reads.go 让沙箱里的命令读不到本机密钥：汇总要藏的位置、生成 macOS 规则、保留 npm 的公开设置，并识别因此失败的命令。
package sandbox

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/infra/storage/atomicfile"
)

// hiddenReads 是一条命令读不到的密钥位置；approved 是其中用户批准读取的，路径都已规范化。
type hiddenReads struct {
	workspace.SecretReads
	approved []string
}

// hiddenSecrets 汇总这条命令读不到的密钥位置。用户看过命令后批准读取的、以及用户就把它当项目打开的，不藏。
func hiddenSecrets(policy Policy) hiddenReads {
	if policy.AllowSecretReads || policy.Mode == ModeFullAccess {
		return hiddenReads{}
	}
	out := hiddenReads{SecretReads: workspace.SandboxSecretReads(policy.DataDir)}
	root := ""
	if policy.WorkspaceRoot != "" {
		root = workspace.Canonical(policy.WorkspaceRoot)
	}
	for _, path := range policy.ReadableSecrets {
		out.approved = append(out.approved, workspace.Canonical(path))
	}
	allowed := func(path string) bool {
		return slices.ContainsFunc(out.approved, func(ok string) bool { return pathWithin(ok, path) }) ||
			(root != "" && pathWithin(path, root))
	}
	out.Dirs = slices.DeleteFunc(out.Dirs, allowed)
	out.Files = slices.DeleteFunc(out.Files, allowed)
	return out
}

// pathWithin 只比较字面路径，两边都要求已经规范化；每条命令要比很多次，不能逐个再解软链。
func pathWithin(base, target string) bool {
	return base == target || strings.HasPrefix(target, strings.TrimSuffix(base, string(filepath.Separator))+string(filepath.Separator))
}

// seatbeltSecretForms 返回禁止读取密钥的规则，要放在全部写入规则之后。只拦内容不拦元数据，所以 ls -l 主目录、
// 遍历目录这些操作照常。
func seatbeltSecretForms(policy Policy) []string {
	secrets := hiddenSecrets(policy)
	hidden := append(slices.Clone(secrets.Dirs), secrets.Files...)
	if len(hidden) == 0 {
		return nil
	}
	forms := []string{fmt.Sprintf("(deny file-read-data %s)", sbplPaths("subpath", hidden))}
	var readable []string
	for _, item := range secrets.Readable {
		readable = append(readable, item.Path, item.Real)
		if dir := filepath.Dir(item.Path); !slices.Contains(secrets.Dirs, dir) {
			// ~/.ssh/config 里写 Include config.d/* 时，要能列出这个子目录。
			readable = append(readable, dir, workspace.Canonical(dir))
		}
	}
	for _, path := range secrets.approved {
		if dir := filepath.Dir(path); slices.ContainsFunc(secrets.Dirs, func(hidden string) bool { return pathWithin(hidden, dir) }) {
			// 批准的命令里可以写通配，Shell 要先列出这一层目录才展得开；只露文件名，不露内容。
			readable = append(readable, dir)
		}
	}
	if len(readable) > 0 {
		forms = append(forms, fmt.Sprintf("(allow file-read-data %s)", sbplPaths("literal", readable)))
	}
	if len(secrets.approved) > 0 {
		forms = append(forms, fmt.Sprintf("(allow file-read-data %s)", sbplPaths("subpath", secrets.approved)))
	}
	locked, parents := writableSecrets(policy, hidden)
	if len(locked) > 0 {
		forms = append(forms, fmt.Sprintf("(deny file-write* %s)", sbplPaths("subpath", locked)))
	}
	if len(parents) > 0 {
		forms = append(forms, fmt.Sprintf("(deny file-write-unlink %s)", sbplPaths("literal", parents)))
	}
	return forms
}

// writableSecrets 找出落在可写范围里的密钥位置 locked，以及它们在可写范围内的上级目录 parents。
//
// 密钥是按路径藏的。工作区大到包含密钥时（比如就是主目录），命令能把它们改名挪到别处再读，所以两样都不许移走。
func writableSecrets(policy Policy, hidden []string) (locked, parents []string) {
	for _, root := range WritableRoots(policy) {
		for _, path := range hidden {
			if path == root || !pathWithin(root, path) {
				continue
			}
			locked = append(locked, path)
			for dir := filepath.Dir(path); dir != root && pathWithin(root, dir); dir = filepath.Dir(dir) {
				if !slices.Contains(parents, dir) {
					parents = append(parents, dir)
				}
			}
		}
	}
	return locked, parents
}

func sbplPaths(filter string, paths []string) string {
	parts := make([]string, 0, len(paths))
	for _, path := range slices.Compact(slices.Sorted(slices.Values(paths))) {
		parts = append(parts, fmt.Sprintf("(%s %s)", filter, sbplString(path)))
	}
	return strings.Join(parts, " ")
}

// publicNpmrcFile 在 ~/.npmrc 因为写着令牌而被藏起来时，生成一份只留公开设置的副本并返回路径；用不着或写不了时返回空。
// 副本放在数据目录里，沙箱里的命令改不了它，不会借它换掉别的项目的下载源。
func publicNpmrcFile(policy Policy) string {
	home, err := os.UserHomeDir()
	if err != nil || policy.DataDir == "" || !slices.Contains(hiddenSecrets(policy).Files, filepath.Join(filepath.Clean(home), ".npmrc")) {
		return ""
	}
	content, err := workspace.PublicNpmrc()
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("plume: sandbox read npm settings failed: %v", err)
		}
		return ""
	}
	path := filepath.Join(workspace.Canonical(policy.DataDir), "sandbox", "npmrc")
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, content) {
		return path
	}
	err = os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = atomicfile.WritePrivate(path, content)
	}
	if err != nil {
		log.Printf("plume: sandbox write npm settings failed: %v", err)
		return ""
	}
	return path
}

// withPublicNpmrc 让 npm、pnpm、yarn 改读只留公开设置的副本；用户自己指定过别的配置文件时不动。
func withPublicNpmrc(env []string, path string) []string {
	const key = "npm_config_userconfig"
	if path == "" || slices.ContainsFunc(env, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.EqualFold(name, key)
	}) {
		return env
	}
	return append(env, key+"="+path)
}

// secretFailureSigns 是命令因为读不到密钥或登录凭据而失败时常见的说法，全部小写。
var secretFailureSigns = []string{
	"permission denied (publickey", `load key "`, "could not read username for", "could not read password for",
	"terminal prompts disabled", "unable to locate credentials", "eneedauth", "not logged into any github hosts",
	"does not have an active account", "do not currently have an active account", "server localhost:8080 was refused",
}

// LooksSecretDenied 判断命令失败是否像是因为沙箱里读不到密钥或登录凭据。
func LooksSecretDenied(output string) bool {
	lower := strings.ToLower(output)
	for _, sign := range secretFailureSigns {
		if strings.Contains(lower, sign) {
			return true
		}
	}
	if !strings.Contains(lower, "operation not permitted") && !strings.Contains(lower, "permission denied") && !strings.Contains(lower, "eperm") {
		return false
	}
	protected := workspace.HostProtectedPaths()
	for _, group := range [][]string{protected.SecretHomeDirs, protected.SecretHomeFiles, protected.HomeCredFiles, {"vault.key"}} {
		for _, rel := range group {
			if strings.Contains(lower, "/"+strings.ToLower(filepath.ToSlash(rel))) {
				return true
			}
		}
	}
	return false
}
