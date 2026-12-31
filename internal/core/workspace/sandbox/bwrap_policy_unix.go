//go:build !windows

// bwrap_policy_unix.go 把命令沙箱策略翻译成 bubblewrap 挂载，并保护工作区里的 git 控制文件。
package sandbox

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"

	"plume/internal/core/workspace"
)

// maxGitControlDirs 限制在 .git/modules、.git/worktrees 下查找控制文件的目录数，防止超大仓库拖慢每条命令。
const maxGitControlDirs = 2000

// bwrapSpecFor 生成策略对应的隔离描述；cleanup 在命令结束后执行，可能为 nil。
func bwrapSpecFor(policy Policy) (spec BwrapSpec, cleanup func()) {
	spec = BwrapSpec{
		WorkspaceWrite: policy.Mode == ModeWorkspaceWrite,
		TempDir:        workspace.Canonical(os.TempDir()),
	}
	hideSecrets(&spec, policy)
	if !spec.WorkspaceWrite {
		return spec, nil
	}
	if policy.WorkspaceRoot != "" {
		spec.WorkspaceRoot = workspace.Canonical(policy.WorkspaceRoot)
	}
	if policy.DataDir != "" {
		spec.DataDir = workspace.Canonical(policy.DataDir)
	}
	for _, dir := range policy.ScratchDirs {
		if dir != "" {
			spec.ScratchDirs = append(spec.ScratchDirs, workspace.Canonical(dir))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		protected := workspace.HostProtectedPaths()
		for _, rel := range append(protected.SandboxDenyHomeDirs(), protected.SandboxDenyHomeFiles()...) {
			// 挂载不能落在软链上，用软链管理的配置文件锁住它指向的真实文件。
			spec.ReadOnlyPaths = append(spec.ReadOnlyPaths, workspace.Canonical(filepath.Join(home, rel)))
		}
	}
	if spec.WorkspaceRoot != "" {
		// 挂载只能针对已有的路径，所以本条命令里新建的仓库保护不到；已有的嵌套仓库和根仓库同样锁住。
		var cleanups []func()
		for _, gitDir := range append([]string{filepath.Join(spec.WorkspaceRoot, ".git")}, nestedGitDirs(spec.WorkspaceRoot)...) {
			if fn := protectGitControl(&spec, gitDir); fn != nil {
				cleanups = append(cleanups, fn)
			}
		}
		if len(cleanups) > 0 {
			cleanup = func() {
				for _, fn := range cleanups {
					fn()
				}
			}
		}
	}
	return spec, cleanup
}

// hideSecrets 把读不到的密钥位置换算成挂载。只能盖住已有的真实路径，命令运行期间新出现的密钥文件盖不到。
func hideSecrets(spec *BwrapSpec, policy Policy) {
	secrets := hiddenSecrets(policy)
	for _, path := range append(secrets.Dirs, secrets.Files...) {
		info, err := os.Lstat(path)
		if err != nil || workspace.Canonical(path) != path || slices.ContainsFunc(spec.HiddenDirs, func(dir string) bool { return pathWithin(dir, path) }) {
			continue
		}
		switch {
		case info.IsDir():
			spec.HiddenDirs = append(spec.HiddenDirs, path)
		case info.Mode().IsRegular():
			spec.HiddenFiles = append(spec.HiddenFiles, path)
		}
	}
	_, parents := writableSecrets(policy, append(slices.Clone(spec.HiddenDirs), spec.HiddenFiles...))
	spec.SecretParents = slices.Sorted(slices.Values(parents)) // 上级目录先挂，否则会把下级盖掉。
	restore := func(source, target string) {
		if slices.ContainsFunc(spec.HiddenDirs, func(dir string) bool { return pathWithin(dir, target) }) {
			spec.Overlays = append(spec.Overlays, BwrapOverlay{Source: source, Target: target})
		}
	}
	for _, item := range secrets.Readable {
		// 目录自身是软链时，盖住的是真实位置，所以按真实位置放回去。
		restore(item.Real, filepath.Join(workspace.Canonical(filepath.Dir(item.Path)), filepath.Base(item.Path)))
	}
	for _, path := range secrets.approved {
		restore(path, path)
	}
	if public := publicNpmrcFile(policy); public != "" {
		if home, err := os.UserHomeDir(); err == nil {
			npmrc := workspace.Canonical(filepath.Join(home, ".npmrc"))
			spec.HiddenFiles = slices.DeleteFunc(spec.HiddenFiles, func(file string) bool { return file == npmrc })
			spec.Overlays = append(spec.Overlays, BwrapOverlay{Source: public, Target: npmrc})
		}
	}
}

// protectGitControl 锁住 git 的钩子、配置和指针文件：沙箱里的命令一旦能改它们，用户之后自己运行 git 时就会执行到。
func protectGitControl(spec *BwrapSpec, gitDir string) (cleanup func()) {
	info, err := os.Lstat(gitDir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("plume: sandbox lstat %q failed: %v", gitDir, err)
			spec.ReadOnlyPaths = append(spec.ReadOnlyPaths, gitDir)
		}
		return nil
	}
	if !info.IsDir() {
		// 工作树和子模块的 .git 是指针文件；软链则连同目标整个锁住，常规仓库不会这样放。
		spec.ReadOnlyPaths = append(spec.ReadOnlyPaths, gitDir, workspace.Canonical(gitDir))
		return nil
	}
	spec.PinnedDirs = append(spec.PinnedDirs, gitDir)
	// 不存在的路径没法挂成只读，所以先建一个空的钩子目录；git init 默认也会建它。
	if err := os.MkdirAll(filepath.Join(gitDir, "hooks"), 0o755); err != nil {
		log.Printf("plume: sandbox prepare git hooks dir failed: %v", err)
	}
	spec.ReadOnlyPaths = append(spec.ReadOnlyPaths, existingGitControls(gitDir)...)
	for _, nested := range []string{"modules", "worktrees"} {
		visited := 0
		walkErr := filepath.WalkDir(filepath.Join(gitDir, nested), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if !d.IsDir() {
				return nil
			}
			if d.Name() == "objects" || d.Name() == "refs" || d.Name() == "logs" || d.Name() == "hooks" {
				return fs.SkipDir
			}
			if visited++; visited > maxGitControlDirs {
				return errors.New("too many nested git directories")
			}
			spec.ReadOnlyPaths = append(spec.ReadOnlyPaths, existingGitControls(p)...)
			return nil
		})
		if walkErr != nil {
			log.Printf("plume: sandbox scan %s failed, locking it: %v", nested, walkErr)
			spec.ReadOnlyPaths = append(spec.ReadOnlyPaths, filepath.Join(gitDir, nested))
		}
	}

	// 普通仓库没有 commondir；沙箱里凭空出现的一份会把整个仓库指到别处，而它无法预先锁住，所以命令结束后移除。
	commonDir := filepath.Join(gitDir, "commondir")
	if _, err := os.Lstat(commonDir); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return func() {
		if err := os.Remove(commonDir); err == nil {
			log.Printf("plume: removed git commondir created inside sandbox: %q", commonDir)
		} else if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("plume: remove git commondir %q failed: %v", commonDir, err)
		}
	}
}

func existingGitControls(dir string) []string {
	var out []string
	for _, rel := range []string{"config", "config.worktree", "commondir", "hooks", "objects/info/alternates", "objects/info/http-alternates"} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	return out
}
