// secret_reads.go 列出命令沙箱里不许读取的密钥位置，供 macOS Seatbelt 与 Linux bubblewrap 共用；清单来自 protected_paths.go。
package workspace

import (
	"bytes"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
)

// SecretReads 是本机此刻要对沙箱命令藏起来的位置。路径同时给出原样和解过软链的两种，因为系统沙箱按真实路径匹配。
type SecretReads struct {
	Dirs     []string         // 整个目录不许读，Readable 除外
	Files    []string         // 单个文件不许读
	Readable []ReadableSecret // Dirs 里日常要用、本身不是密钥的文件
}

// ReadableSecret 是密钥目录里仍然可读的文件：Path 是命令使用的路径，Real 是解过软链的真实位置。
type ReadableSecret struct{ Path, Real string }

// maxMixedConfigBytes 限制判断配置文件里有没有密钥时读取的大小，正常的配置远小于它；更大的一律按有密钥处理。
const maxMixedConfigBytes = 1 << 20

// mixedConfigSecrets 是日常命令也要读的配置文件：里面真的写着密钥时才藏，只有镜像地址、上下文这类设置时照常可读。
// .npmrc 里写成 ${NPM_TOKEN} 的不算，密钥不在文件里。
var mixedConfigSecrets = map[string]*regexp.Regexp{
	".npmrc":               regexp.MustCompile(`(?im)^[^#;\n]*_(?:authToken|auth|password)[ \t]*=[ \t]*["']?[^\s"'$]`),
	".docker/config.json":  regexp.MustCompile(`(?i)"(?:auth|password|identitytoken|registrytoken)"\s*:\s*"[^"]`),
	".config/gh/hosts.yml": regexp.MustCompile(`(?im)^\s*oauth_token:\s*\S`),
}

// SandboxSecretReads 汇总主目录与 Plume 数据目录里的密钥位置。每条命令执行前都会调用，只查固定的几十个路径。
func SandboxSecretReads(dataDir string) SecretReads {
	var out SecretReads
	protected := HostProtectedPaths()
	bases := []string{dataDir}
	for _, home := range secretHomes() {
		for _, rel := range protected.SecretHomeDirs {
			out.addDir(filepath.Join(home, rel))
		}
		for _, rel := range append(protected.HomeCredFiles, protected.SecretHomeFiles...) {
			path := filepath.Join(home, rel)
			if pattern := mixedConfigSecrets[filepath.ToSlash(rel)]; pattern == nil || fileHoldsSecret(path, pattern) {
				out.addFile(path)
			}
		}
		// 当前数据目录可能被改到别处，默认位置里的旧数据同样要藏。
		bases = append(bases, filepath.Join(home, ".plume-mygo"), filepath.Join(home, ".plume"))
	}
	for _, base := range bases {
		if base == "" {
			continue
		}
		for _, rel := range dataDirSecretFiles {
			path := filepath.Join(base, filepath.FromSlash(rel))
			if matches, err := filepath.Glob(path); err == nil && len(matches) > 0 {
				for _, match := range matches {
					out.addFile(match)
				}
				continue
			}
			out.addFile(path)
		}
	}
	return out
}

// secretHomes 返回要保护的主目录。ssh 按系统账号找主目录、不看 HOME，两者不同时都要藏。
func secretHomes() []string {
	var homes []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		homes = append(homes, home)
	}
	if account, err := user.Current(); err == nil && account.HomeDir != "" && !slices.Contains(homes, account.HomeDir) {
		homes = append(homes, account.HomeDir)
	}
	return homes
}

func (s *SecretReads) addDir(dir string) {
	s.Dirs = appendPathAndReal(s.Dirs, dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		// 不存在或读不了的目录，沙箱里的命令同样拿不到内容；规则本身已经加上。
		return
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() && entry.Name() == "config.d" {
			nested, _ := os.ReadDir(path) // 读不了就当里面没有可放开的文件，照样整个藏着。
			for _, item := range nested {
				s.addEntry(filepath.Join(path, item.Name()), item.Type()&os.ModeSymlink != 0)
			}
			continue
		}
		s.addEntry(path, entry.Type()&os.ModeSymlink != 0)
	}
}

// addEntry 处理密钥目录里的一项：SSH 的配置、known_hosts 和公钥放开；指向目录外的软链连同目标一起藏。
func (s *SecretReads) addEntry(path string, symlink bool) {
	readable := isSSHMetaView(path)
	if !symlink {
		if readable {
			s.Readable = append(s.Readable, ReadableSecret{Path: path, Real: Canonical(path)})
		}
		return
	}
	real := Canonical(path)
	// 名字像配置、实际指向私钥的软链不放开。
	if readable && (isSSHMetaView(real) || !IsSecretPathLexical(real)) {
		s.Readable = append(s.Readable, ReadableSecret{Path: path, Real: real})
		return
	}
	s.addFile(real)
}

func (s *SecretReads) addFile(path string) { s.Files = appendPathAndReal(s.Files, path) }

func appendPathAndReal(list []string, path string) []string {
	for _, p := range []string{filepath.Clean(path), Canonical(path)} {
		if p != "" && !slices.Contains(list, p) {
			list = append(list, p)
		}
	}
	return list
}

// fileHoldsSecret 判断配置文件里有没有写着密钥；不存在时没有可藏的，读不了或太大时按有处理。
func fileHoldsSecret(path string, pattern *regexp.Regexp) bool {
	info, err := os.Stat(path)
	if err != nil {
		return !os.IsNotExist(err)
	}
	if info.Size() > maxMixedConfigBytes {
		return true
	}
	raw, err := os.ReadFile(path)
	return err != nil || pattern.Match(raw)
}

// npmrcSecretLineRe 匹配 .npmrc 里带账号或密钥的行。
var npmrcSecretLineRe = regexp.MustCompile(`(?i)^[^#;]*(?:_authToken|_auth|_password|:username|:email)[ \t]*=`)

// PublicNpmrc 返回 ~/.npmrc 去掉账号和密钥后的内容；镜像地址、代理这类设置都保留，装公开的包才不会换了源。
func PublicNpmrc() ([]byte, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(home, ".npmrc"))
	if err != nil {
		return nil, err
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	kept := slices.DeleteFunc(lines, func(line []byte) bool { return npmrcSecretLineRe.Match(line) })
	return bytes.Join(kept, nil), nil
}
