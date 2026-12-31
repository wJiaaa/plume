// bwrap.go 拼装 Linux bubblewrap 的挂载参数，语义对齐 macOS Seatbelt：全盘只读，只放开工作区与临时目录。
package sandbox

import (
	"path"
	"strings"

	"plume/internal/core/workspace"
)

// BwrapSpec 描述一次 bubblewrap 隔离；路径一律用 POSIX 绝对路径，便于在任意平台上核对参数。
type BwrapSpec struct {
	WorkspaceWrite bool     // false 时全盘只读
	WorkspaceRoot  string   // 可写的工作区根目录
	TempDir        string   // 宿主临时目录，与 /tmp 一并可写
	DataDir        string   // Plume 数据目录，除 ScratchDirs 外保持只读
	ScratchDirs    []string // 额外可写目录
	ReadOnlyPaths  []string // 落在可写范围内时重新锁为只读的路径（凭据、Shell 启动文件、git 控制文件）
	PinnedDirs     []string // 可写但不许被移走替换的目录
	SecretParents  []string // 可写范围里装着密钥的上级目录，由浅到深；改名挪走会让下一条命令认不出密钥在哪
	HiddenDirs     []string // 用空目录盖住的密钥目录，须是已存在的真实路径
	HiddenFiles    []string // 用 /dev/null 盖住的密钥文件，须是已存在的真实路径
	Overlays       []BwrapOverlay
}

// BwrapOverlay 把 Source 以只读方式放到 Target：在盖住的目录里放回不是密钥的文件，或用公开设置的副本替换原文件。
type BwrapOverlay struct{ Source, Target string }

// BwrapArgs 返回 `--` 之前的 bubblewrap 参数；后出现的挂载覆盖先出现的，所以先放开、再回锁。
func BwrapArgs(spec BwrapSpec) []string {
	args := []string{
		"--unshare-all", "--share-net", "--die-with-parent", "--new-session",
		"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc",
	}
	if !spec.WorkspaceWrite {
		return append(args, spec.hideArgs()...)
	}
	var writable []string
	allow := func(flag, raw string) {
		p := cleanPOSIXAbs(raw)
		if p == "" || p == "/" {
			return
		}
		for _, done := range writable {
			if done == p {
				return
			}
		}
		writable = append(writable, p)
		args = append(args, flag, p, p)
	}
	allow("--bind", "/tmp")
	if tmp := cleanPOSIXAbs(spec.TempDir); !withinPOSIX("/tmp", tmp) {
		allow("--bind-try", tmp)
	}
	allow("--bind", spec.WorkspaceRoot)
	for _, dir := range spec.ScratchDirs {
		allow("--bind-try", dir)
	}

	for _, dir := range spec.SecretParents {
		// 挂到自己身上就不能改名。要赶在后面各种回锁之前，因为重新挂一次会把里面已经锁住的部分放开。
		args = append(args, "--bind", dir, dir)
	}

	dataDir := cleanPOSIXAbs(spec.DataDir)
	if dataDir == "/" {
		dataDir = ""
	}
	if dataDir != "" {
		args = append(args, "--ro-bind-try", dataDir, dataDir)
	}
	// 默认工作树放在数据目录里，里面是用户的项目代码，要在锁住数据目录之后重新放开。
	root := cleanPOSIXAbs(spec.WorkspaceRoot)
	inWorktree := isDefaultWorktreePOSIX(dataDir, root)
	if inWorktree {
		args = append(args, "--bind-try", root, root)
	}
	for _, dir := range spec.PinnedDirs {
		// 把目录挂到自己身上，它就成了挂载点，沙箱里不能改名或删除后换一个新的。数据目录里锁住的部分不能借此放开。
		if p := cleanPOSIXAbs(dir); p != "" && (inWorktree || !withinPOSIX(dataDir, p)) {
			args = append(args, "--bind", p, p)
		}
	}
	for _, raw := range spec.ReadOnlyPaths {
		p := cleanPOSIXAbs(raw)
		for _, root := range writable {
			if p != "" && (withinPOSIX(root, p) || withinPOSIX(p, root)) {
				args = append(args, "--ro-bind-try", p, p)
				break
			}
		}
	}
	for _, dir := range spec.ScratchDirs {
		if p := cleanPOSIXAbs(dir); p != dataDir && withinPOSIX(dataDir, p) {
			args = append(args, "--bind-try", p, p)
		}
	}
	return append(args, spec.hideArgs()...)
}

// hideArgs 盖住密钥，要放在全部挂载之后，否则工作区就是主目录时会被重新放开。
// 盖上的空目录设成只读：写进去的东西命令一结束就没了，不如当场报错。
func (spec BwrapSpec) hideArgs() []string {
	var args []string
	for _, dir := range spec.HiddenDirs {
		args = append(args, "--tmpfs", dir)
	}
	for _, file := range spec.HiddenFiles {
		args = append(args, "--ro-bind", "/dev/null", file)
	}
	for _, item := range spec.Overlays {
		args = append(args, "--ro-bind-try", item.Source, item.Target)
	}
	for _, dir := range spec.HiddenDirs {
		args = append(args, "--remount-ro", dir)
	}
	return args
}

// isDefaultWorktreePOSIX 判断工作区是否是 <dataDir>/worktrees/ 下的某个工作树；根目录本身和元数据文件不算。
func isDefaultWorktreePOSIX(dataDir, root string) bool {
	rest, ok := strings.CutPrefix(root, dataDir+"/worktrees/")
	if dataDir == "" || !ok {
		return false
	}
	entry, _, _ := strings.Cut(rest, "/")
	return !workspace.IsWorktreeRootMetadataEntry(entry)
}

func cleanPOSIXAbs(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if !strings.HasPrefix(s, "/") {
		return ""
	}
	return path.Clean(s)
}

func withinPOSIX(base, target string) bool {
	if base == "" || target == "" {
		return false
	}
	return base == target || base == "/" || strings.HasPrefix(target, base+"/")
}
